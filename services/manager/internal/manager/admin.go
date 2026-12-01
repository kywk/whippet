package manager

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"

	"golang.org/x/net/websocket"
)

type workerCapabilities struct {
	Version int      `json:"version"`
	Engines []string `json:"engines"`
	Skills  []string `json:"skills"`
}

type adminCapabilities struct {
	workerCapabilities
	WorkerRevision string `json:"workerRevision"`
}

var workerContentID = regexp.MustCompile(`^[a-f0-9]{64}$`)
var managerNonce = regexp.MustCompile(`^[a-f0-9]{32}$`)

func validWorkerCapabilities(c workerCapabilities) bool {
	return c.Version == 1 && validCapabilityList(c.Engines, []string{"builtin", "vercel", "pi"}) &&
		validCapabilityList(c.Skills, []string{"test-author", "workspace-author", "acceptance-summary", "module-authoring", "usecase-planner"})
}

func validCapabilityList(values, allowed []string) bool {
	if len(values) == 0 || len(values) > len(allowed) {
		return false
	}
	for i, value := range values {
		if !slices.Contains(allowed, value) || slices.Contains(values[:i], value) {
			return false
		}
	}
	return true
}

func exactAdminFields(raw json.RawMessage, keys ...string) bool {
	fields, ok := uniqueBudgetFields(raw)
	if !ok || len(fields) != len(keys) {
		return false
	}
	for _, key := range keys {
		if _, ok := fields[key]; !ok {
			return false
		}
	}
	return true
}

func parseAdminCapabilities(label, revision string) *adminCapabilities {
	var caps workerCapabilities
	if len(label) > 2048 || !exactAdminFields(json.RawMessage(label), "version", "engines", "skills") ||
		json.Unmarshal([]byte(label), &caps) != nil || !validWorkerCapabilities(caps) {
		return nil
	}
	return &adminCapabilities{workerCapabilities: caps, WorkerRevision: revision}
}

type modelKeySession struct {
	ctx   context.Context
	nonce string
}

func (m *Manager) acceptAdminAck(ctx context.Context, conn *websocket.Conn, raw json.RawMessage) error {
	if m.admin == nil {
		return nil
	}
	var ack struct {
		Admin json.RawMessage `json:"admin"`
		Team  json.RawMessage `json:"team"`
	}
	if exactAdminFields(raw) && m.currentKeySession() == nil {
		return nil // An older Server can continue serving legacy work.
	}
	var payload struct {
		ConnectionNonce string `json:"connectionNonce"`
	}
	if !(exactAdminFields(raw, "admin") || exactAdminFields(raw, "admin", "team")) || json.Unmarshal(raw, &ack) != nil || !exactAdminFields(ack.Admin, "connectionNonce") ||
		json.Unmarshal(ack.Admin, &payload) != nil || !managerNonce.MatchString(payload.ConnectionNonce) {
		return errors.New("invalid manager heartbeat acknowledgement")
	}
	var team teamConnection
	if ack.Team != nil {
		var valid bool
		team, valid = decodeTeamConnection(ack.Team)
		if !m.supportsSupervisorProbes() || !valid {
			return errors.New("invalid team heartbeat acknowledgement")
		}
	}
	m.connMu.Lock()
	defer m.connMu.Unlock()
	if m.conn != conn || m.keySession != nil && m.keySession.nonce != payload.ConnectionNonce {
		return errors.New("invalid manager connection nonce")
	}
	if m.team.id != "" && m.team.id != team.id {
		return errors.New("invalid team connection id")
	}
	if m.keySession == nil {
		m.keySession = &modelKeySession{ctx: ctx, nonce: payload.ConnectionNonce}
	}
	m.team = team
	return nil
}

func (m *Manager) currentKeySession() *modelKeySession {
	m.connMu.Lock()
	defer m.connMu.Unlock()
	if m.keySession == nil || m.keySession.ctx.Err() != nil {
		return nil
	}
	return m.keySession
}

func (m *Manager) supportsManagedDispatch(d Dispatch) bool {
	if m.admin == nil || d.Author == nil || d.Author.SkillID == nil || m.currentKeySession() == nil {
		return false
	}
	var runtime runtimeSnapshot
	return json.Unmarshal(d.Author.Runtime, &runtime) == nil && slices.Contains(m.admin.Engines, runtime.Engine) && slices.Contains(m.admin.Skills, *d.Author.SkillID)
}
