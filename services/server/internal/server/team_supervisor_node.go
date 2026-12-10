package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

const (
	errTeamNodeForbidden managementError = "forbidden"
	errTeamNodeStale     managementError = "stale_connection"
)

// TEAM-1 uses the existing singleton node credential. Its only team capability
// is probing a supervisor's model.
func ParseTeamManagerSupport(ctx context.Context, raw, envelope json.RawMessage, admin *NodeCapabilities, secure bool) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var payload ManagerHello
	var hello struct {
		Version    int      `json:"version"`
		Operations []string `json:"operations"`
	}
	if decodeManagementJSON(envelope, &payload) != nil || decodeManagementJSON(raw, &hello) != nil || hello.Version != 1 ||
		!validManagementEnumList(hello.Operations, []string{"supervisor_probe", "launch", "stop"}) {
		return nil, ErrInvalid
	}
	launch := slices.Contains(hello.Operations, "launch")
	stop := slices.Contains(hello.Operations, "stop")
	if !secure || admin == nil || stop && !launch || nodeFromContext(ctx).Legacy && launch {
		return nil, errTeamNodeForbidden
	}
	return hello.Operations, nil
}

func TeamManagerCloseReason(err error) string {
	switch {
	case errors.Is(err, errTeamNodeForbidden):
		return string(errTeamNodeForbidden)
	case errors.Is(err, errTeamNodeStale):
		return string(errTeamNodeStale)
	default:
		return "invalid_request"
	}
}

type teamWorkerInventory struct {
	WorkerID string `json:"workerId"`
	LaunchID string `json:"launchId"`
	State    string `json:"state"`
}

type teamNodeInventory struct {
	Workers        []teamWorkerInventory `json:"workers"`
	ActiveProbeIDs []string              `json:"activeProbeIds"`
}

func parseTeamManagerHeartbeat(raw json.RawMessage, capacity int) (teamNodeInventory, error) {
	var heartbeat teamNodeInventory
	if decodeManagementJSON(raw, &heartbeat) != nil || heartbeat.Workers == nil || len(heartbeat.Workers) > capacity ||
		heartbeat.ActiveProbeIDs == nil || len(heartbeat.ActiveProbeIDs) > capacity {
		return heartbeat, ErrInvalid
	}
	seen := make(map[string]bool, len(heartbeat.ActiveProbeIDs))
	for i, id := range heartbeat.ActiveProbeIDs {
		id = strings.ToLower(id)
		if !ValidID(id) || seen[id] {
			return heartbeat, ErrInvalid
		}
		seen[id] = true
		heartbeat.ActiveProbeIDs[i] = id
	}
	return heartbeat, nil
}

func (p *Postgres) checkTeamProbeInventory(ctx context.Context, conn nodeConnectionView, active []string) (int, bool, error) {
	for _, id := range active {
		var known bool
		if err := p.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM team_supervisor_probes WHERE id=$1 AND node_id=$2)`,
			id, conn.ManagerID).Scan(&known); err != nil {
			return 0, false, err
		}
		if !known {
			return 0, false, errTeamNodeForbidden
		}
	}
	var reconciled bool
	err := p.DB.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT FROM team_supervisor_probes
 WHERE node_id=$1 AND node_epoch<>$2 AND NOT reclaimed)`, conn.ManagerID, conn.Epoch).Scan(&reconciled)
	return len(active), reconciled, err
}

func (p *Postgres) reserveTeamProbeNode(ctx context.Context, tx *sql.Tx, workspace string, requested *string, engine string) (nodeConnectionView, error) {
	blocker := errTeamNode
	for _, conn := range p.activeNodeConnections() {
		if !conn.acceptsTeamProbe(engine, time.Now()) || requested != nil && *requested != conn.ManagerID {
			continue
		}
		manager, err := readNodeDispatchState(ctx, tx, conn.ManagerID, true)
		if errors.Is(err, ErrNotFound) || err == nil && !manager.allows(workspace) {
			continue
		}
		if err != nil {
			return nodeConnectionView{}, err
		}
		current := p.nodeConnection(conn.ManagerID)
		if current.Epoch != conn.Epoch || !current.acceptsTeamProbe(engine, time.Now()) {
			continue
		}
		occupied, err := nodeOccupancy(ctx, tx, manager.ID)
		if err != nil {
			return nodeConnectionView{}, err
		}
		if current.available(manager.Capacity, occupied) > 0 {
			return current, nil
		}
		blocker = errTeamCapacity
	}
	return nodeConnectionView{}, blocker
}

// Lock in Workspace, supervisor, registration, node, probe order. Eligibility
// gates model execution; a now-ineligible probe can still supply reclamation.
func (p *Postgres) lockManagedTeamProbe(ctx context.Context, tx *sql.Tx, conn nodeConnectionView, id string) (teamSupervisorProbeRow, bool, error) {
	var workspace, supervisor string
	err := tx.QueryRowContext(ctx, `SELECT workspace_id,supervisor_id FROM team_supervisor_probes WHERE id=$1 AND node_id=$2`,
		id, conn.ManagerID).Scan(&workspace, &supervisor)
	if err != nil {
		return teamSupervisorProbeRow{}, false, dbError(err)
	}
	status, err := lockWorkspaceWorkStatus(ctx, tx, workspace)
	if err != nil {
		return teamSupervisorProbeRow{}, false, err
	}
	var locked string
	if err = tx.QueryRowContext(ctx, `SELECT id FROM team_supervisors WHERE id=$1 FOR SHARE`, supervisor).Scan(&locked); err != nil {
		return teamSupervisorProbeRow{}, false, dbError(err)
	}
	s, err := readTeamSupervisor(ctx, tx, supervisor, false)
	if err != nil {
		return teamSupervisorProbeRow{}, false, err
	}
	var activeToken *string
	if err = tx.QueryRowContext(ctx, `SELECT CASE WHEN granted AND credential_hash IS NOT NULL THEN credential_id END
 FROM team_supervisor_workspaces WHERE supervisor_id=$1 AND workspace_id=$2`, supervisor, workspace).Scan(&activeToken); err != nil {
		return teamSupervisorProbeRow{}, false, dbError(err)
	}
	registration, err := readTeamRegistration(ctx, tx, supervisor, workspace, true)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return teamSupervisorProbeRow{}, false, err
	}
	manager, err := readNodeDispatchState(ctx, tx, conn.ManagerID, true)
	if err != nil {
		return teamSupervisorProbeRow{}, false, err
	}
	probe, err := readTeamProbe(ctx, tx, id, true)
	if err != nil {
		return teamSupervisorProbeRow{}, false, err
	}
	activeWorkspace := status == workspaceActive
	if status == workspaceArchiving {
		var mode string
		if err = tx.QueryRowContext(ctx, `SELECT archive_mode FROM workspaces WHERE id=$1`, workspace).Scan(&mode); err != nil {
			return teamSupervisorProbeRow{}, false, err
		}
		activeWorkspace = mode == "drain" && probe.State == "running"
	}
	now := time.Now()
	current := p.nodeConnection(conn.ManagerID)
	eligible := probe.live() && now.Before(probe.DeadlineAt) && activeWorkspace && s.Enabled &&
		s.Model.Mode == managementManaged && s.Model.ConfigVersion == probe.ConfigVersion && s.Model.keyConfigured &&
		probe.SecretVersion != nil && s.Model.keyVersion == *probe.SecretVersion && activeToken != nil &&
		registration.credentialID == *activeToken && registration.id == probe.RegistrationID && now.Before(registration.expiresAt) &&
		manager.allows(workspace) && current.Epoch == conn.Epoch && stringValue(probe.NodeEpoch) == conn.Epoch &&
		conn.acceptsTeamProbe(stringValue(s.Model.Engine), now) && conn.Capabilities.WorkerRevision == stringValue(probe.WorkerRevision)
	return probe, eligible, nil
}

func retireManagedTeamProbe(ctx context.Context, tx *sql.Tx, probe teamSupervisorProbeRow) error {
	reason := "verification_required"
	if !time.Now().Before(probe.DeadlineAt) {
		reason = "probe_timed_out"
	}
	return cancelTeamProbes(ctx, tx, reason, `id=$2`, probe.ID)
}

func (p *Postgres) teamProbeCommandForSend(ctx context.Context, conn nodeConnectionView, id string) (*teamManagedProbeCommand, error) {
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	probe, eligible, err := p.lockManagedTeamProbe(ctx, tx, conn, id)
	if err != nil {
		return nil, err
	}
	if !eligible {
		if err = retireManagedTeamProbe(ctx, tx, probe); err != nil {
			return nil, err
		}
		return nil, tx.Commit()
	}
	if probe.ResultStatus != nil {
		return nil, nil
	}
	command, err := probe.command()
	if err != nil {
		return nil, err
	}
	if probe.State == "pending" {
		if _, err = tx.ExecContext(ctx, `UPDATE team_supervisor_probes SET state='running' WHERE id=$1`, id); err != nil {
			return nil, err
		}
	}
	return &command, tx.Commit()
}

func (p *Postgres) sendTeamProbes(ctx context.Context, s *Session, live map[string]bool) error {
	if !s.node.TeamProbe {
		return nil
	}
	rows, err := p.DB.QueryContext(ctx, `SELECT id,state FROM team_supervisor_probes WHERE node_id=$1 AND NOT reclaimed
 AND (state IN ('cancelled','timed_out') OR result_status IS NULL) ORDER BY created_at,id`, s.managerID)
	if err != nil {
		return err
	}
	defer rows.Close()
	var commands []struct{ id, state string }
	for rows.Next() {
		var command struct{ id, state string }
		if err = rows.Scan(&command.id, &command.state); err != nil {
			return err
		}
		commands = append(commands, command)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for _, command := range commands {
		kind := "team.supervisor_probe"
		if command.state == "cancelled" || command.state == "timed_out" {
			kind = "team.supervisor_probe_cancel"
		} else if !s.node.TeamReconciled {
			continue
		}
		key := kind + ":" + command.id
		live[key] = true
		if time.Since(s.sent[key]) < 5*time.Second {
			continue
		}
		var payload any = map[string]string{"probeId": command.id}
		if kind == "team.supervisor_probe" {
			data, err := p.teamProbeCommandForSend(ctx, s.node, command.id)
			if err != nil {
				return err
			}
			if data == nil {
				continue
			}
			payload = data
		}
		if err = s.peer.Send(NewEnvelope(kind, s.managerID, "", "", payload)); err != nil {
			return err
		}
		s.sent[key] = time.Now()
	}
	return nil
}

type teamManagedProbeResult struct {
	ProbeID   string  `json:"probeId"`
	Status    string  `json:"status"`
	Code      *string `json:"code"`
	Reclaimed *bool   `json:"reclaimed"`
}

func (p *Postgres) finishManagedTeamProbe(ctx context.Context, conn nodeConnectionView, report teamManagedProbeResult) error {
	if !report.valid() {
		return ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	probe, eligible, err := p.lockManagedTeamProbe(ctx, tx, conn, report.ProbeID)
	if errors.Is(err, ErrNotFound) {
		return errTeamNodeForbidden
	}
	if err != nil {
		return err
	}
	if probe.State == "pending" {
		return ErrInvalid
	}
	if probe.Reclaimed {
		return tx.Commit()
	}
	if !eligible {
		if err = retireManagedTeamProbe(ctx, tx, probe); err != nil {
			return err
		}
		if *report.Reclaimed {
			_, err = tx.ExecContext(ctx, `UPDATE team_supervisor_probes SET reclaimed=true WHERE id=$1`, probe.ID)
			if err != nil {
				return err
			}
		}
		return tx.Commit()
	}
	if probe.ResultStatus != nil && (*probe.ResultStatus != report.Status || stringValue(probe.ResultCode) != stringValue(report.Code)) {
		return ErrInvalid
	}
	if !*report.Reclaimed {
		_, err = tx.ExecContext(ctx, `UPDATE team_supervisor_probes SET reason='cleanup_pending',result_status=$2,result_code=$3 WHERE id=$1`,
			probe.ID, report.Status, report.Code)
		if err != nil {
			return err
		}
		return tx.Commit()
	}
	state, outcome, reason := "failed", "failed", report.Code
	var verified *time.Time
	switch report.Status {
	case "succeeded":
		if probe.KeyResolved {
			state, outcome = "passed", "succeeded"
			now := time.Now().UTC()
			verified = &now
		} else {
			reason = stringPointer("key_missing")
		}
	case "cancelled":
		state, reason = "cancelled", stringPointer("verification_required")
	case "timed_out":
		state = "timed_out"
	}
	_, err = tx.ExecContext(ctx, `UPDATE team_supervisor_probes SET state=$2,reason=$3,verified_at=$4,reclaimed=true,
 result_status=$5,result_code=$6 WHERE id=$1`, probe.ID, state, reason, verified, report.Status, report.Code)
	if err != nil {
		return err
	}
	if err = recordManagementAudit(ctx, tx, "node", conn.ManagerID, "team.supervisor_probe_result", "supervisor",
		probe.SupervisorID, &probe.WorkspaceID, &probe.ID, outcome, reason); err != nil {
		return err
	}
	return tx.Commit()
}

type teamSupervisorKeyRequest struct {
	ProbeID       string `json:"probeId"`
	SupervisorID  string `json:"supervisorId"`
	ConfigVersion int    `json:"configVersion"`
	SecretVersion int    `json:"secretVersion"`
}

type teamSupervisorKeyResponse struct {
	teamSupervisorKeyRequest
	WorkspaceID string `json:"workspaceId"`
	APIKey      string `json:"apiKey"`
}

func (p *Postgres) resolveManagedTeamSupervisorProbeKey(ctx context.Context, conn nodeConnectionView, request teamSupervisorKeyRequest) (teamSupervisorKeyResponse, error) {
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return teamSupervisorKeyResponse{}, err
	}
	defer tx.Rollback()
	probe, eligible, err := p.lockManagedTeamProbe(ctx, tx, conn, request.ProbeID)
	if errors.Is(err, ErrNotFound) {
		return teamSupervisorKeyResponse{}, ErrCredentialUnavailable
	}
	if err != nil {
		return teamSupervisorKeyResponse{}, err
	}
	if !eligible || probe.State != "running" || probe.ResultStatus != nil || request.SupervisorID != probe.SupervisorID ||
		request.ConfigVersion != probe.ConfigVersion || request.SecretVersion != *probe.SecretVersion {
		return teamSupervisorKeyResponse{}, ErrCredentialUnavailable
	}
	var nonce, sealed []byte
	err = tx.QueryRowContext(ctx, `SELECT key_nonce,key_ciphertext FROM team_supervisors WHERE id=$1`, probe.SupervisorID).Scan(&nonce, &sealed)
	if err != nil {
		return teamSupervisorKeyResponse{}, dbError(err)
	}
	key, err := p.Secrets.openModelKey(teamSupervisorKeyAAD(probe.SupervisorID, *probe.SecretVersion), nonce, sealed)
	if err != nil {
		return teamSupervisorKeyResponse{}, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE team_supervisor_probes SET key_resolved=true WHERE id=$1`, probe.ID); err != nil {
		return teamSupervisorKeyResponse{}, err
	}
	if err = tx.Commit(); err != nil {
		return teamSupervisorKeyResponse{}, err
	}
	return teamSupervisorKeyResponse{request, probe.WorkspaceID, key}, nil
}

func (r teamManagedProbeResult) valid() bool {
	if !ValidID(r.ProbeID) || r.Reclaimed == nil {
		return false
	}
	switch r.Status {
	case "succeeded", "cancelled":
		return r.Code == nil
	case "timed_out":
		return stringValue(r.Code) == "probe_timed_out"
	case "failed":
		return slices.Contains([]string{"provider_auth_failed", "provider_unavailable", "probe_failed", "key_missing"}, stringValue(r.Code))
	default:
		return false
	}
}
