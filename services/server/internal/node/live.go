package node

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
)

func (e *Engine) SetLiveHub(hub LiveEvents) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.liveHub = hub
}

func (e *Engine) LiveManagerEpoch(managerID string) (string, bool) {
	s := e.nodeSession(managerID)
	if s == nil || !s.ready.Load() || s.managerID != managerID {
		return "", false
	}
	return s.node.Epoch, true
}

func (command LiveCommand) managerID() string {
	if command.SessionTarget != nil {
		return command.SessionTarget.ManagerID
	}
	return command.Target.ManagerID
}

func (e *Engine) QueueLiveCommand(command LiveCommand) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.sessions[command.managerID()]
	if s == nil || !s.ready.Load() || s.node.Epoch != command.ManagerEpoch {
		return fmt.Errorf("live Manager session unavailable")
	}
	select {
	case s.liveCommands <- command:
		return nil
	default:
		return fmt.Errorf("live control queue full")
	}
}

func (e *Engine) SendLiveCommand(ctx context.Context, command LiveCommand) error {
	node := command.managerID()
	unlock := e.lockNode(node)
	defer unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	s := e.nodeSession(node)
	if s == nil || !s.ready.Load() || s.managerID != node || s.node.Epoch != command.ManagerEpoch || !core.ValidID(command.ViewerID) {
		return fmt.Errorf("live Manager session unavailable")
	}
	if command.SessionTarget != nil {
		return e.sendSessionLiveCommand(ctx, s, command)
	}
	if command.Type != "live.start" && command.Type != "live.stop" {
		return fmt.Errorf("live Manager session unavailable")
	}
	target, err := e.hooks.LiveTarget(ctx, command.Target.RunID)
	if err != nil || target.ManagerID != s.managerID || target.AttemptID != command.Target.AttemptID ||
		(command.Type == "live.start" && !target.Active()) {
		return fmt.Errorf("live attempt binding unavailable")
	}
	payload := struct {
		ViewerID   string       `json:"viewerId"`
		ICEServers *[]ICEServer `json:"iceServers,omitempty"`
	}{ViewerID: command.ViewerID}
	if command.Type == "live.start" {
		payload.ICEServers = &command.ICEServers
	}
	// Only short control messages use this writer. Media bytes never enter Engine.
	// A live failure does not change Run status or independently reset control state.
	return s.peer.Send(core.NewEnvelope(command.Type, s.managerID, target.RunID, target.AttemptID, payload))
}

func (e *Engine) sendSessionLiveCommand(ctx context.Context, s *Session, command LiveCommand) error {
	target := command.SessionTarget
	if command.Type != "session.live.start" && command.Type != "session.live.stop" {
		return fmt.Errorf("live Manager session unavailable")
	}
	if e.hooks.BrowserBinding == nil {
		return fmt.Errorf("browser session unavailable")
	}
	if command.Type == "session.live.start" {
		current, err := e.hooks.BrowserBinding(ctx, target.SessionID, target.LeaseID, true)
		if err != nil || current.ManagerID != s.managerID || current.ManagerEpoch != s.node.Epoch {
			return fmt.Errorf("browser session live binding unavailable")
		}
	} else {
		current, err := e.hooks.BrowserBinding(ctx, target.SessionID, target.LeaseID, false)
		if err != nil || current.LeaseID != target.LeaseID || current.ManagerID != s.managerID || current.ManagerEpoch != s.node.Epoch {
			return fmt.Errorf("browser session live binding unavailable")
		}
	}
	payload := struct {
		SessionID string       `json:"sessionId"`
		LeaseID   string       `json:"leaseId"`
		ViewerID  string       `json:"viewerId"`
		ICE       *[]ICEServer `json:"iceServers,omitempty"`
	}{SessionID: target.SessionID, LeaseID: target.LeaseID, ViewerID: command.ViewerID}
	if command.Type == "session.live.start" {
		payload.ICE = &command.ICEServers
	}
	return s.peer.Send(core.NewEnvelope(command.Type, s.managerID, "", "", payload))
}

func (e *Engine) getLiveHub() LiveEvents {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.liveHub
}

func (e *Engine) managerLost(s *Session) {
	if hub := e.getLiveHub(); hub != nil {
		hub.ManagerLost(s.managerID, s.node.Epoch)
	}
}

func (e *Engine) EndLiveBrowserSession(sessionID string) {
	if hub := e.getLiveHub(); hub != nil {
		hub.EndBrowserSession(sessionID)
	}
}

func (e *Engine) RefreshLive(ctx context.Context) {
	if hub := e.getLiveHub(); hub != nil {
		hub.Sweep(ctx, time.Now())
	}
}

func (e *Engine) EndLiveRun(runID string) {
	if hub := e.getLiveHub(); hub != nil {
		hub.EndRun(runID)
	}
}

type ICEServer struct {
	URLs           json.RawMessage `json:"urls"`
	Username       string          `json:"username,omitempty"`
	Credential     string          `json:"credential,omitempty"`
	CredentialType string          `json:"credentialType,omitempty"`
}

type LiveTarget struct {
	RunID, TestID, WorkspaceID, ManagerID, AttemptID, Status string
}

func (t LiveTarget) Active() bool {
	return !core.Terminal(t.Status) && t.ManagerID != "" && core.ValidID(t.AttemptID)
}

type LiveCommand struct {
	Type, ManagerEpoch, ViewerID string
	Target                       LiveTarget
	SessionTarget                *BrowserSessionTarget
	ICEServers                   []ICEServer
	OnError                      func(error)
}

type BrowserSessionTarget struct {
	SessionID, LeaseID, WorkspaceID, ManagerID, ManagerEpoch string
}

type LiveEvents interface {
	ManagerLost(string, string)
	EndBrowserSession(string)
	Sweep(context.Context, time.Time)
	EndRun(string)
}
