package manager

import (
	"context"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	supervisorProbeFrame   = "team.supervisor_probe"
	supervisorCancelFrame  = "team.supervisor_probe_cancel"
	supervisorResultFrame  = "team.supervisor_probe_result"
	teamProtocolVersion    = 1
	supervisorProbeKeyPath = "/api/manager/supervisor-keys/resolve"
)

type teamConnection struct {
	id         string
	reconciled bool
}

type teamNodeCapabilities struct {
	Version    int      `json:"version"`
	Operations []string `json:"operations"`
}

func (m *Manager) supportsSupervisorProbes() bool {
	return m.admin != nil && strings.HasPrefix(m.cfg.ServerURL, "https://")
}

func decodeTeamConnection(raw json.RawMessage) (teamConnection, bool) {
	var ack struct {
		Version      int    `json:"version"`
		ConnectionID string `json:"connectionId"`
		Reconciled   *bool  `json:"reconciled"`
	}
	if !exactAdminFields(raw, "version", "connectionId", "reconciled") || json.Unmarshal(raw, &ack) != nil ||
		ack.Version != teamProtocolVersion || !uuidPattern.MatchString(ack.ConnectionID) || ack.Reconciled == nil {
		return teamConnection{}, false
	}
	return teamConnection{id: strings.ToLower(ack.ConnectionID), reconciled: *ack.Reconciled}, true
}

func (m *Manager) teamKeySession() (*modelKeySession, bool) {
	m.connMu.Lock()
	defer m.connMu.Unlock()
	if m.team.id == "" || m.keySession == nil || m.keySession.ctx.Err() != nil {
		return nil, false
	}
	return m.keySession, m.team.reconciled
}

type supervisorKeyRequest struct {
	ProbeID       string `json:"probeId"`
	SupervisorID  string `json:"supervisorId"`
	ConfigVersion int64  `json:"configVersion"`
	SecretVersion int64  `json:"secretVersion"`
}

func validTeamVersion(version int64) bool { return version >= 1 && version <= 2147483647 }

func (r supervisorKeyRequest) valid() bool {
	return uuidPattern.MatchString(r.ProbeID) && uuidPattern.MatchString(r.SupervisorID) &&
		validTeamVersion(r.ConfigVersion) && validTeamVersion(r.SecretVersion)
}

type supervisorProbeResult struct {
	ProbeID string `json:"probeId"`
	probeOutcome
	Reclaimed bool `json:"reclaimed"`
}

func (m *Manager) acceptSupervisorProbe(ctx, connectionCtx context.Context, env Envelope) error {
	session, reconciled := m.teamKeySession()
	if session == nil || m.validateSessionEnvelope(env) != nil || len(env.Payload) > 16<<10 || !utf8.Valid(env.Payload) ||
		!exactAdminFields(env.Payload, "probeId", "supervisorId", "workspaceId", "configVersion", "secretVersion", "runtime", "deadlineAt") {
		return errProvision
	}
	var wire struct {
		supervisorKeyRequest
		WorkspaceID string          `json:"workspaceId"`
		Runtime     json.RawMessage `json:"runtime"`
		DeadlineAt  time.Time       `json:"deadlineAt"`
	}
	var runtime runtimeSnapshot
	if json.Unmarshal(env.Payload, &wire) != nil || !wire.supervisorKeyRequest.valid() || !uuidPattern.MatchString(wire.WorkspaceID) ||
		wire.DeadlineAt.IsZero() || !validRuntimeSnapshot(wire.Runtime) || json.Unmarshal(wire.Runtime, &runtime) != nil {
		return errProvision
	}
	if _, offset := wire.DeadlineAt.Zone(); offset != 0 {
		return errProvision
	}
	wire.ProbeID = strings.ToLower(wire.ProbeID)
	wire.SupervisorID = strings.ToLower(wire.SupervisorID)
	workspaceID := strings.ToLower(wire.WorkspaceID)
	request := provisionRequest{
		OperationID: wire.ProbeID, AgentID: wire.SupervisorID, WorkspaceID: workspaceID,
		SecretVersion: wire.SecretVersion, Runtime: runtime, DeadlineAt: wire.DeadlineAt.UTC(),
	}
	r := provisionRecord{OperationID: wire.ProbeID, Request: &request, Supervisor: true, ConfigVersion: wire.ConfigVersion}
	return m.acceptProbe(ctx, connectionCtx, r, reconciled, func(ctx context.Context) (string, error) {
		return m.resolveSupervisorProbeKey(ctx, session, wire.supervisorKeyRequest, workspaceID)
	})
}

func (m *Manager) cancelSupervisorProbe(ctx context.Context, env Envelope) error {
	session, _ := m.teamKeySession()
	var request struct {
		ProbeID string `json:"probeId"`
	}
	if session == nil || m.validateSessionEnvelope(env) != nil || len(env.Payload) > 16<<10 || !utf8.Valid(env.Payload) ||
		!exactAdminFields(env.Payload, "probeId") || json.Unmarshal(env.Payload, &request) != nil || !uuidPattern.MatchString(request.ProbeID) {
		return errProvision
	}
	return m.cancelProbe(ctx, provisionRecord{OperationID: strings.ToLower(request.ProbeID), Supervisor: true})
}

func (m *Manager) resolveSupervisorProbeKey(ctx context.Context, session *modelKeySession, request supervisorKeyRequest, workspaceID string) (string, error) {
	if !request.valid() || !uuidPattern.MatchString(workspaceID) {
		return "", errModelKey
	}
	raw, err := m.fetchModelKey(ctx, session, supervisorProbeKeyPath, request)
	var reply struct {
		supervisorKeyRequest
		WorkspaceID string `json:"workspaceId"`
		APIKey      string `json:"apiKey"`
	}
	if err != nil || !utf8.Valid(raw) || !exactAdminFields(raw, "probeId", "supervisorId", "configVersion", "secretVersion", "workspaceId", "apiKey") ||
		json.Unmarshal(raw, &reply) != nil || request != reply.supervisorKeyRequest || workspaceID != reply.WorkspaceID || !validModelKey(reply.APIKey) ||
		ctx.Err() != nil || m.currentKeySession() != session {
		return "", errModelKey
	}
	return reply.APIKey, nil
}
