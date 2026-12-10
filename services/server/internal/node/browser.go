package node

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
)

type BrowserCall struct {
	name      string
	nodeID    string
	done      chan struct{}
	result    json.RawMessage
	code      string
	complete  bool
	createdAt time.Time
}

func browserCallKey(sessionID, callID string) string { return sessionID + ":" + callID }

func (e *Engine) SendBrowserOpen(ctx context.Context, lease BrowserLease, payload func(context.Context) (any, error)) error {
	return e.withReadyManager(lease.ManagerID, lease.ManagerEpoch, func(send func(core.Envelope) error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		body, err := payload(ctx)
		if err != nil || body == nil {
			return err
		}
		return send(core.NewEnvelope("session.open", lease.ManagerID, "", "", body))
	})
}

func (e *Engine) SendBrowserCall(lease BrowserLease, callID, name string, args json.RawMessage) (*BrowserCall, error) {
	var flight *BrowserCall
	err := e.withReadyManager(lease.ManagerID, lease.ManagerEpoch, func(send func(core.Envelope) error) error {
		flight = e.reserveBrowserCall(browserCallKey(lease.SessionID, callID), lease.ManagerID, name)
		if flight == nil {
			return core.ErrConflict
		}
		payload := struct {
			SessionID string          `json:"sessionId"`
			LeaseID   string          `json:"leaseId"`
			CallID    string          `json:"callId"`
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}{lease.SessionID, lease.LeaseID, callID, name, args}
		if err := send(core.NewEnvelope("session.call", lease.ManagerID, "", "", payload)); err != nil {
			e.mu.Lock()
			flight.code, flight.complete = "unknown_result", true
			close(flight.done)
			e.mu.Unlock()
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return flight, nil
}

func (e *Engine) reserveBrowserCall(key, node, name string) *BrowserCall {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.browserCalls) >= 256 {
		e.evictBrowserCallLocked()
		if len(e.browserCalls) >= 256 {
			return nil
		}
	}
	if _, exists := e.browserCalls[key]; exists {
		return nil
	}
	flight := &BrowserCall{name: name, nodeID: node, done: make(chan struct{}), createdAt: time.Now()}
	e.browserCalls[key] = flight
	return flight
}

func (e *Engine) BrowserCachedCall(sessionID, callID string) (json.RawMessage, string, bool, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	flight := e.browserCalls[browserCallKey(sessionID, callID)]
	if flight == nil {
		return nil, "", false, false
	}
	if !flight.complete {
		return nil, "busy", true, false
	}
	return append(json.RawMessage(nil), flight.result...), flight.code, true, true
}

func (e *Engine) AwaitBrowserCall(ctx context.Context, flight *BrowserCall) (json.RawMessage, string) {
	select {
	case <-ctx.Done():
		return nil, "unknown_result"
	case <-flight.done:
		e.mu.Lock()
		defer e.mu.Unlock()
		return append(json.RawMessage(nil), flight.result...), flight.code
	}
}

func (e *Engine) failBrowserCalls(node, code string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, flight := range e.browserCalls {
		if flight.nodeID == node && !flight.complete {
			flight.complete, flight.code = true, code
			close(flight.done)
		}
	}
}

func (e *Engine) evictBrowserCallLocked() {
	var oldestKey string
	var oldest time.Time
	for key, flight := range e.browserCalls {
		if flight.complete && (oldestKey == "" || flight.createdAt.Before(oldest)) {
			oldestKey, oldest = key, flight.createdAt
		}
	}
	if oldestKey != "" {
		e.browserCacheBytes -= len(e.browserCalls[oldestKey].result)
		delete(e.browserCalls, oldestKey)
	}
}

func (e *Engine) sendBrowserCloses(ctx context.Context, s *Session) error {
	leases, err := e.hooks.Browser.BrowserCloseBindings(ctx, s.managerID)
	if err != nil {
		return err
	}
	for _, lease := range leases {
		if err := s.sendOrDisconnect(core.NewEnvelope("session.close", s.managerID, "", "", map[string]string{"sessionId": lease.SessionID, "leaseId": lease.LeaseID})); err != nil {
			return err
		}
		if err := e.hooks.Browser.MarkBrowserCloseSent(ctx, lease.SessionID); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) reconcileBrowserHeartbeat(ctx context.Context, s *Session, reports []reportedLease) (int, error) {
	var occupied int
	reportedLeases := make(map[string]bool, len(reports))
	for _, reported := range reports {
		if !core.ValidID(reported.SessionID) || !core.ValidID(reported.LeaseID) ||
			(reported.State != "starting" && reported.State != "ready" && reported.State != "closing" && reported.State != "reclaim_pending") {
			return 0, core.ErrInvalid
		}
		lease, err := e.hooks.Browser.BrowserLeaseBinding(ctx, reported.SessionID)
		if err == nil && lease.LeaseID == reported.LeaseID && lease.ManagerID == s.managerID && !lease.Reclaimed && !reportedLeases[reported.SessionID] {
			reportedLeases[reported.SessionID] = true
			occupied++
		}
		if err != nil || lease.LeaseID != reported.LeaseID || lease.ManagerID != s.managerID || lease.Reclaimed || lease.ManagerEpoch != s.node.Epoch || lease.State == "closing" || lease.State == "reclaim_pending" {
			if err := s.sendBrowserHeartbeat(core.NewEnvelope("session.close", s.managerID, "", "", map[string]string{"sessionId": reported.SessionID, "leaseId": reported.LeaseID})); err != nil {
				return 0, err
			}
		}
	}

	return occupied, nil
}

func strictBrowserPayload(raw []byte, fields ...string) (map[string]json.RawMessage, error) {
	if len(raw) > 256<<10 || core.StrictJSONNoDuplicates(raw) != nil {
		return nil, core.ErrInvalid
	}
	var values map[string]json.RawMessage
	if json.Unmarshal(raw, &values) != nil || len(values) != len(fields) {
		return nil, core.ErrInvalid
	}
	for _, field := range fields {
		if _, ok := values[field]; !ok {
			return nil, core.ErrInvalid
		}
	}
	return values, nil
}

func (e *Engine) handleBrowserMessage(ctx context.Context, s *Session, m core.Envelope) error {
	if m.RunID != "" || m.AttemptID != "" {
		return core.ErrInvalid
	}
	p := e.hooks.Browser
	switch m.Type {
	case "session.ready", "session.open_rejected", "session.closed":
		fields := []string{"sessionId", "leaseId"}
		if m.Type == "session.open_rejected" {
			fields = append(fields, "error")
		}
		if m.Type == "session.closed" {
			fields = append(fields, "reason", "reclaimed")
		}
		if _, err := strictBrowserPayload(m.Payload, fields...); err != nil {
			return err
		}
		var event struct {
			SessionID string `json:"sessionId"`
			LeaseID   string `json:"leaseId"`
			Error     string `json:"error"`
			Reason    string `json:"reason"`
			Reclaimed bool   `json:"reclaimed"`
		}
		if json.Unmarshal(m.Payload, &event) != nil || !core.ValidID(event.SessionID) || !core.ValidID(event.LeaseID) {
			return core.ErrInvalid
		}
		switch m.Type {
		case "session.ready":
			return p.BrowserReady(ctx, s.managerID, s.node.Epoch, event.SessionID, event.LeaseID)
		case "session.open_rejected":
			if event.Error != "capacity_full" && event.Error != "invalid_request" && event.Error != "session_unavailable" {
				return core.ErrInvalid
			}
			return p.BrowserOpenRejected(ctx, s.managerID, s.node.Epoch, event.SessionID, event.LeaseID)
		default:
			if event.Reason != "closed" && event.Reason != "idle_timeout" && event.Reason != "lifetime_timeout" && event.Reason != "cancelled" && event.Reason != "worker_failed" && event.Reason != "manager_restart" {
				return core.ErrInvalid
			}
			if err := p.BrowserClosed(ctx, s.managerID, event.SessionID, event.LeaseID, event.Reclaimed); err != nil {
				return err
			}
			e.EndLiveBrowserSession(event.SessionID)
			if event.Reclaimed {
				e.failBrowserLeaseCalls(event.SessionID, s.managerID, "unknown_result")
			}
			return nil
		}
	case "session.reply":
		values, err := strictBrowserPayload(m.Payload, "sessionId", "leaseId", "callId", "result")
		if err != nil {
			values, err = strictBrowserPayload(m.Payload, "sessionId", "leaseId", "callId", "error")
			if err != nil {
				return core.ErrInvalid
			}
		}
		var sessionID, leaseID, callID, code string
		if json.Unmarshal(values["sessionId"], &sessionID) != nil || json.Unmarshal(values["leaseId"], &leaseID) != nil || json.Unmarshal(values["callId"], &callID) != nil || !core.ValidID(sessionID) || !core.ValidID(leaseID) || !core.ValidID(callID) {
			return core.ErrInvalid
		}
		if raw, ok := values["error"]; ok {
			if json.Unmarshal(raw, &code) != nil || !ValidBrowserError(code) {
				return core.ErrInvalid
			}
		}
		lease, err := p.BrowserLeaseBinding(ctx, sessionID)
		if errors.Is(err, core.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if lease.LeaseID != leaseID || lease.ManagerID != s.managerID || lease.ManagerEpoch != s.node.Epoch || lease.State != "ready" {
			return nil
		}
		e.mu.Lock()
		flight := e.browserCalls[browserCallKey(sessionID, callID)]
		if flight == nil || flight.complete || flight.nodeID != s.managerID {
			e.mu.Unlock()
			return nil
		}
		e.mu.Unlock()
		// The node lock keeps this flight pending through persistence. Only
		// completed flights can be evicted from the shared cache.
		result := append(json.RawMessage(nil), values["result"]...)
		if flight.name == core.BrowserLoginAccountTool && code == "" {
			var reply struct {
				Submitted bool `json:"submitted"`
			}
			if !core.RequiredJSONFields(result, "submitted") || json.Unmarshal(result, &reply) != nil || !reply.Submitted {
				result, code = nil, "tool_unavailable"
			}
		}
		if len(result) > 131072 {
			result, code = nil, "unknown_result"
		}
		if err := p.CompleteBrowserCall(ctx, sessionID, callID, code); err != nil {
			return err
		}
		e.mu.Lock()
		defer e.mu.Unlock()
		for e.browserCacheBytes+len(result) > 2<<20 {
			e.evictBrowserCallLocked()
		}
		flight.result, flight.code, flight.complete = result, code, true
		e.browserCacheBytes += len(result)
		close(flight.done)
		return nil
	default:
		return core.ErrInvalid
	}
}

func ValidBrowserError(code string) bool {
	switch code {
	case "session_unavailable", "tool_unavailable", "invalid_request", "busy", "unknown_result", "cancelled", "timeout":
		return true
	}
	return false
}

func (e *Engine) failBrowserLeaseCalls(sessionID, node, code string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for key, flight := range e.browserCalls {
		if flight.nodeID == node && !flight.complete && len(key) > len(sessionID) && key[:len(sessionID)+1] == sessionID+":" {
			flight.complete, flight.code = true, code
			close(flight.done)
		}
	}
}

type BrowserLease struct {
	SessionID, LeaseID, ManagerID, ManagerEpoch, State string
	Reclaimed                                          bool
}

func (e *Engine) ForgetBrowserReply(sessionID, callID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	key := browserCallKey(sessionID, callID)
	if call := e.browserCalls[key]; call != nil && call.complete {
		e.browserCacheBytes -= len(call.result)
		delete(e.browserCalls, key)
	}
}
