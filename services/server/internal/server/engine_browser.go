package server

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

type browserCallFlight struct {
	name      string
	nodeID    string
	done      chan struct{}
	result    json.RawMessage
	code      string
	complete  bool
	createdAt time.Time
}

func browserCallKey(sessionID, callID string) string { return sessionID + ":" + callID }

func (e *Engine) BrowserEndpoint() (string, string, bool) {
	return e.credentialManager("")
}

func (e *Engine) workspaceBrowserEndpoint(ctx context.Context, workspace string) (string, string, bool) {
	p, ok := e.store.(*Postgres)
	if !ok {
		return e.BrowserEndpoint()
	}
	var fallback siteAIConnectionView
	for _, conn := range p.activeNodeConnections() {
		manager, err := readSiteAIManager(ctx, p.DB, conn.ManagerID, false)
		if err != nil || !manager.allows(workspace) || !conn.online(time.Now()) {
			continue
		}
		if fallback.ManagerID == "" {
			fallback = conn
		}
		used, err := siteAIManagerOccupancy(ctx, p.DB, conn.ManagerID)
		if err == nil && conn.available(manager.Capacity, used) > 0 {
			return conn.ManagerID, conn.Epoch, true
		}
	}
	return fallback.ManagerID, fallback.Epoch, fallback.ManagerID != ""
}

func (e *Engine) externalBrowserEndpoint(ctx context.Context, p *Postgres, claim externalClaim) (string, string, bool) {
	var routed bool
	if err := p.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM gateway_author_dispatches WHERE run_id=$1)`, claim.RunID).Scan(&routed); err != nil {
		return "", "", false
	}
	if !routed {
		return e.workspaceBrowserEndpoint(ctx, claim.WorkspaceID)
	}
	if p.gateway == nil {
		return "", "", false
	}
	manager, err := readSiteAIManager(ctx, p.DB, p.gateway.config.ManagerID, false)
	if err != nil || !manager.allows(claim.WorkspaceID) {
		return "", "", false
	}
	conn := p.nodeConnection(manager.ID)
	return manager.ID, conn.Epoch, conn.GatewayAuthor && conn.online(time.Now())
}

func (e *Engine) SendBrowserOpen(ctx context.Context, lease BrowserLease) error {
	unlock := e.lockNode(lease.ManagerID)
	defer unlock()
	s := e.nodeSession(lease.ManagerID)
	if s == nil || !s.ready.Load() || s.managerID != lease.ManagerID || s.liveEpoch != lease.ManagerEpoch {
		return ErrConflict
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if p, ok := e.store.(*Postgres); ok {
		current, err := p.BrowserLeaseBySession(ctx, lease.SessionID)
		if err != nil {
			return err
		}
		// A close can overtake an admitted lease before its open is sent.
		// The node lock prevents opening it after the close frame is sent.
		if current.Reclaimed || current.State != "opening" {
			return nil
		}
		if ready, err := gatewayBrowserReady(ctx, p.DB, current.SessionID); err != nil || !ready {
			return err // The Gateway reservation is reconciled before opening.
		}
	}
	allowed := browserAllowedTools
	snapshot, err := decodeWorkspaceContext(lease.WorkspaceContext)
	if err != nil {
		return err
	}
	if snapshot != nil && len(snapshot.AccountBindings) != 0 && lease.accountToolPinned() {
		allowed = append(append([]string(nil), allowed...), browserLoginAccountTool)
	}
	payload := struct {
		SessionID           string          `json:"sessionId"`
		LeaseID             string          `json:"leaseId"`
		WorkspaceID         string          `json:"workspaceId"`
		WorkspaceContext    json.RawMessage `json:"workspaceContext"`
		AllowedTools        []string        `json:"allowedTools"`
		ToolRegistryVersion string          `json:"toolRegistryVersion"`
		ToolRegistrySHA256  string          `json:"toolRegistrySha256"`
		IdleTimeoutMS       int             `json:"idleTimeoutMs"`
		MaxLifetimeMS       int             `json:"maxLifetimeMs"`
	}{lease.SessionID, lease.LeaseID, lease.WorkspaceID, lease.WorkspaceContext, allowed,
		lease.RegistryVersion, lease.RegistrySHA256, browserIdleTimeoutMS, browserMaxLifetimeMS}
	if err := s.peer.Send(NewEnvelope("session.open", s.managerID, "", "", payload)); err != nil {
		s.ready.Store(false)
		_ = s.peer.Close()
		return err
	}
	return nil
}

func (e *Engine) SendBrowserCall(lease BrowserLease, callID, name string, args json.RawMessage) (*browserCallFlight, error) {
	unlock := e.lockNode(lease.ManagerID)
	defer unlock()
	s := e.nodeSession(lease.ManagerID)
	if s == nil || !s.ready.Load() || s.managerID != lease.ManagerID || s.liveEpoch != lease.ManagerEpoch {
		return nil, ErrConflict
	}
	flight := e.reserveBrowserCall(browserCallKey(lease.SessionID, callID), s.managerID, name)
	if flight == nil {
		return nil, ErrConflict
	}
	payload := struct {
		SessionID string          `json:"sessionId"`
		LeaseID   string          `json:"leaseId"`
		CallID    string          `json:"callId"`
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}{lease.SessionID, lease.LeaseID, callID, name, args}
	if err := s.peer.Send(NewEnvelope("session.call", s.managerID, "", "", payload)); err != nil {
		s.ready.Store(false)
		_ = s.peer.Close()
		e.mu.Lock()
		flight.code, flight.complete = "unknown_result", true
		close(flight.done)
		e.mu.Unlock()
		return nil, err
	}
	return flight, nil
}

func (e *Engine) reserveBrowserCall(key, node, name string) *browserCallFlight {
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
	flight := &browserCallFlight{name: name, nodeID: node, done: make(chan struct{}), createdAt: time.Now()}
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

func (e *Engine) AwaitBrowserCall(ctx context.Context, flight *browserCallFlight) (json.RawMessage, string) {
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
	p, ok := e.store.(*Postgres)
	if !ok {
		return nil
	}
	leases, err := p.BrowserLeasesToClose(ctx, s.managerID)
	if err != nil {
		return err
	}
	for _, lease := range leases {
		if err := s.peer.Send(NewEnvelope("session.close", s.managerID, "", "", map[string]string{"sessionId": lease.SessionID, "leaseId": lease.LeaseID})); err != nil {
			s.ready.Store(false)
			_ = s.peer.Close()
			return err
		}
		if err := p.MarkBrowserCloseSent(ctx, lease.SessionID); err != nil {
			return err
		}
	}
	return nil
}

func strictBrowserPayload(raw []byte, fields ...string) (map[string]json.RawMessage, error) {
	if len(raw) > 256<<10 || strictJSONNoDuplicates(raw) != nil {
		return nil, ErrInvalid
	}
	var values map[string]json.RawMessage
	if json.Unmarshal(raw, &values) != nil || len(values) != len(fields) {
		return nil, ErrInvalid
	}
	for _, field := range fields {
		if _, ok := values[field]; !ok {
			return nil, ErrInvalid
		}
	}
	return values, nil
}

func (e *Engine) handleBrowserMessage(ctx context.Context, s *Session, m Envelope) error {
	if m.RunID != "" || m.AttemptID != "" {
		return ErrInvalid
	}
	p, ok := e.store.(*Postgres)
	if !ok {
		return ErrInvalid
	}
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
		if json.Unmarshal(m.Payload, &event) != nil || !ValidID(event.SessionID) || !ValidID(event.LeaseID) {
			return ErrInvalid
		}
		switch m.Type {
		case "session.ready":
			return p.BrowserReady(ctx, s.managerID, s.liveEpoch, event.SessionID, event.LeaseID)
		case "session.open_rejected":
			if event.Error != "capacity_full" && event.Error != "invalid_request" && event.Error != "session_unavailable" {
				return ErrInvalid
			}
			return p.BrowserOpenRejected(ctx, s.managerID, s.liveEpoch, event.SessionID, event.LeaseID)
		default:
			if event.Reason != "closed" && event.Reason != "idle_timeout" && event.Reason != "lifetime_timeout" && event.Reason != "cancelled" && event.Reason != "worker_failed" && event.Reason != "manager_restart" {
				return ErrInvalid
			}
			if err := p.BrowserClosed(ctx, s.managerID, event.SessionID, event.LeaseID, event.Reclaimed); err != nil {
				return err
			}
			e.endLiveBrowserSession(event.SessionID)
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
				return ErrInvalid
			}
		}
		var sessionID, leaseID, callID, code string
		if json.Unmarshal(values["sessionId"], &sessionID) != nil || json.Unmarshal(values["leaseId"], &leaseID) != nil || json.Unmarshal(values["callId"], &callID) != nil || !ValidID(sessionID) || !ValidID(leaseID) || !ValidID(callID) {
			return ErrInvalid
		}
		if raw, ok := values["error"]; ok {
			if json.Unmarshal(raw, &code) != nil || !validBrowserError(code) {
				return ErrInvalid
			}
		}
		lease, err := p.BrowserLeaseBySession(ctx, sessionID)
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if lease.LeaseID != leaseID || lease.ManagerID != s.managerID || lease.ManagerEpoch != s.liveEpoch || lease.State != "ready" {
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
		if flight.name == browserLoginAccountTool && code == "" {
			var reply struct {
				Submitted bool `json:"submitted"`
			}
			if !requiredJSONFields(result, "submitted") || json.Unmarshal(result, &reply) != nil || !reply.Submitted {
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
		return ErrInvalid
	}
}

func validBrowserError(code string) bool {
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
