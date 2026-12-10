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
	errTeamWorker     managementError = "worker_unavailable"
	errTeamQuota      managementError = "quota_exhausted"
	errTeamAssignment managementError = "stale_assignment"
)

var teamRunKinds = []string{"run", "validation", "author"}

type teamWorkerCapabilities struct {
	Engine   string   `json:"engine"`
	RunKinds []string `json:"runKinds"`
	SkillIDs []string `json:"skillIds"`
}

type teamWorkerOrigin struct {
	Kind      string  `json:"kind"`
	NodeID    *string `json:"nodeId,omitempty"`
	LaunchID  *string `json:"launchId,omitempty"`
	CreatedBy *string `json:"createdBySupervisorId,omitempty"`
}

type teamWorkerProcess struct {
	State     string  `json:"state"`
	Reason    *string `json:"reason"`
	Reclaimed bool    `json:"reclaimed"`
}

type teamWorker struct {
	ID                string                  `json:"id"`
	WorkspaceID       string                  `json:"workspaceId"`
	Name              string                  `json:"name"`
	SupervisorID      *string                 `json:"supervisorId"`
	AssignmentVersion int                     `json:"assignmentVersion"`
	Accepting         bool                    `json:"accepting"`
	AccessTokenID     *string                 `json:"accessTokenId"`
	Origin            teamWorkerOrigin        `json:"origin"`
	Process           *teamWorkerProcess      `json:"process"`
	Connection        string                  `json:"connection"`
	LastActivityAt    *time.Time              `json:"lastActivityAt"`
	Capabilities      *teamWorkerCapabilities `json:"capabilities"`
	Capacity          teamNodeCapacity        `json:"capacity"`
	Reasons           []string                `json:"reasons"`
	AllowedActions    []string                `json:"allowedActions"`
	tokenID           *string
	engine            *string
	launchDeadline    *time.Time
	launchSent        bool
	controlOperations []string
}

func readTeamWorker(ctx context.Context, q queryDB, id string, lock bool) (teamWorker, error) {
	var w teamWorker
	var state, reason *string
	var reclaimed bool
	query := `SELECT id,workspace_id,name,supervisor_id,assignment_version,accepting,token_id,node_id,launch_id,created_by_supervisor_id,
 launch_engine,launch_deadline,launch_sent,process_state,process_reason,process_reclaimed,last_activity_at FROM team_workers WHERE id=$1`
	if lock {
		query += ` FOR UPDATE`
	}
	err := q.QueryRowContext(ctx, query, id).Scan(&w.ID, &w.WorkspaceID, &w.Name, &w.SupervisorID, &w.AssignmentVersion, &w.Accepting,
		&w.tokenID, &w.Origin.NodeID, &w.Origin.LaunchID, &w.Origin.CreatedBy, &w.engine, &w.launchDeadline, &w.launchSent, &state, &reason, &reclaimed, &w.LastActivityAt)
	if err != nil {
		return w, dbError(err)
	}
	w.Origin.Kind, w.LastActivityAt = "external", teamUTCTime(w.LastActivityAt)
	if state != nil {
		w.Origin.Kind = "managed"
		w.Process = &teamWorkerProcess{*state, reason, reclaimed}
	}
	return w, nil
}

type teamWorkerRegistration struct {
	id, tokenID   string
	capabilities  teamWorkerCapabilities
	expiresAt     time.Time
	sequence      int
	reconciled    bool
	fingerprint   []byte
	receipt       []byte
	cancelAttempt *string
}

func readTeamWorkerRegistration(ctx context.Context, q queryDB, id string) (teamWorkerRegistration, error) {
	var r teamWorkerRegistration
	var raw []byte
	err := q.QueryRowContext(ctx, `SELECT registration_id,token_id,capabilities,expires_at,sequence,reconciled,heartbeat_fingerprint,heartbeat_receipt,cancel_attempt_id
 FROM team_worker_registrations WHERE worker_id=$1`, id).Scan(&r.id, &r.tokenID, &raw, &r.expiresAt, &r.sequence, &r.reconciled, &r.fingerprint, &r.receipt, &r.cancelAttempt)
	if err == nil {
		err = json.Unmarshal(raw, &r.capabilities)
	}
	return r, dbError(err)
}

func teamWorkerActivity(ctx context.Context, q queryDB, worker string) (busy, cancellable bool, err error) {
	err = q.QueryRowContext(ctx, `SELECT count(*)>0,COALESCE(bool_or(d.state='active' AND r.status IN ('dispatched','running','collecting','cancelling')),false)
 FROM team_dispatches d JOIN runs r ON r.id=d.run_id WHERE d.worker_id=$1
 AND (d.state='active' OR d.state='offered' AND d.offer_expires_at>clock_timestamp())`, worker).Scan(&busy, &cancellable)
	return busy, cancellable, err
}

func (p *Postgres) teamWorkerView(ctx context.Context, q queryDB, w teamWorker, admin bool) (teamWorker, error) {
	w.Connection, w.Reasons, w.AllowedActions = managementWaiting, []string{}, []string{}
	total, zero := 1, 0
	w.Capacity.Total = &total
	if w.SupervisorID == nil {
		w.Reasons = append(w.Reasons, "not_assigned")
	}
	nodeBlocked := false
	switch w.Origin.Kind {
	case "managed":
		conn := p.nodeConnection(*w.Origin.NodeID)
		seen := conn.TeamWorkers[w.ID]
		if conn.Capabilities != nil {
			kinds := []string{"run", "validation"}
			if len(conn.Capabilities.Skills) > 0 {
				kinds = append(kinds, "author")
			}
			w.Capabilities = &teamWorkerCapabilities{stringValue(w.engine), kinds, conn.Capabilities.Skills}
		}
		switch {
		case !conn.online(time.Now()):
			if w.LastActivityAt != nil || w.launchSent {
				w.Connection = "offline"
			}
		case conn.TeamReconciled && !w.Process.Reclaimed && w.Process.State == "ready" && seen.State == "ready" && seen.LaunchID == *w.Origin.LaunchID:
			w.Connection = "online"
			node, err := readNodeDispatchState(ctx, q, *w.Origin.NodeID, false)
			if err != nil {
				return w, err
			}
			nodeBlocked = !node.allows(w.WorkspaceID)
			if nodeBlocked {
				w.Reasons = append(w.Reasons, "node_unavailable")
			}
		default:
			w.Connection = "reconciling"
		}
		if w.Process.Reason != nil {
			w.Reasons = append(w.Reasons, *w.Process.Reason)
		}
	case "external":
		var active *string
		var paused bool
		if w.tokenID != nil {
			err := q.QueryRowContext(ctx, `SELECT CASE WHEN revoked_at IS NULL THEN id END,claim_paused FROM agent_tokens WHERE id=$1`, *w.tokenID).Scan(&active, &paused)
			if err != nil {
				return w, dbError(err)
			}
		}
		w.AccessTokenID = active
		w.Accepting = w.Accepting && !paused
		reg, err := readTeamWorkerRegistration(ctx, q, w.ID)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return w, err
		}
		if active == nil {
			w.Connection = "offline"
			w.Reasons = append(w.Reasons, "token_revoked")
		} else if err == nil {
			w.Capabilities = &reg.capabilities
			switch {
			case reg.tokenID != *active || !time.Now().Before(reg.expiresAt):
				w.Connection = "offline"
			case reg.sequence > 0 && reg.reconciled:
				w.Connection = "online"
			default:
				w.Connection = "reconciling"
			}
		}
	}
	if w.Connection != "online" {
		reason := w.Connection
		if reason == "offline" {
			reason = "heartbeat_timeout"
		}
		w.Reasons = append(w.Reasons, reason)
	}
	if !w.Accepting {
		w.Reasons = append(w.Reasons, "claim_paused")
	}
	busy, cancellable, err := teamWorkerActivity(ctx, q, w.ID)
	if err != nil {
		return w, err
	}
	if busy {
		w.Capacity.Occupied = 1
	}
	if busy || !w.Accepting || nodeBlocked || w.SupervisorID == nil || w.Process != nil && (w.Process.State == "failed" || w.Process.State == "stopped" || w.Process.State == "stopping") {
		w.Capacity.Available = &zero
	} else if w.Connection == "online" {
		w.Capacity.Available = &total
	}
	if admin || len(w.controlOperations) != 0 {
		var state workspaceArchiveStatus
		if err = q.QueryRowContext(ctx, `SELECT archive_status FROM workspaces WHERE id=$1`, w.WorkspaceID).Scan(&state); err != nil {
			return w, dbError(err)
		}
		if state == workspaceActive {
			w.AllowedActions = p.teamWorkerActions(w, admin, busy, cancellable)
		}
	}
	return w, nil
}

func (p *Postgres) teamWorkerActions(w teamWorker, admin, busy, cancellable bool) []string {
	ops := []string{}
	if w.Process != nil && w.Process.Reclaimed {
		return ops
	}
	allowed := func(op string) bool { return admin || slices.Contains(w.controlOperations, op) }
	if admin {
		ops = append(ops, "assign")
	}
	if allowed("set_accepting") && (w.Accepting || w.Connection == "online") &&
		(w.Process == nil && w.AccessTokenID != nil || w.Process != nil && w.Process.State != "stopping") {
		ops = append(ops, "set_accepting")
	}
	if cancellable && allowed("cancel") {
		ops = append(ops, "cancel")
	}
	if w.Process != nil && !busy && w.Process.State == "ready" && allowed("stop") {
		node := p.nodeConnection(*w.Origin.NodeID)
		if node.online(time.Now()) && slices.Contains(node.TeamOperations, "stop") {
			ops = append(ops, "stop")
		}
	}
	return ops
}

func revokeTeamWorkerToken(ctx context.Context, tx *sql.Tx, p *Postgres, w teamWorker) error {
	if w.tokenID == nil {
		return nil
	}
	var revoked bool
	if err := tx.QueryRowContext(ctx, `SELECT revoked_at IS NOT NULL FROM agent_tokens WHERE id=$1 FOR UPDATE`, *w.tokenID).Scan(&revoked); err != nil {
		return dbError(err)
	}
	if !revoked {
		if err := p.revokeWorkspaceToken(ctx, tx, *w.tokenID, w.WorkspaceID); err != nil {
			return err
		}
	}
	return withdrawTeamOffers(ctx, tx, `worker_id=$1`, w.ID)
}

func issueTeamWorkerToken(ctx context.Context, tx *sql.Tx, w teamWorker) (teamSupervisorAccess, error) {
	access, digest, err := mintTeamBearer()
	if err != nil {
		return teamSupervisorAccess{}, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO agent_tokens(id,workspace_id,name,token_hash,team_worker_id)
 VALUES($1,$2,$3,$4,$5)`, access.TokenID, w.WorkspaceID, "Team Worker "+w.ID, digest, w.ID); err != nil {
		return teamSupervisorAccess{}, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE team_workers SET token_id=$2 WHERE id=$1`, w.ID, access.TokenID)
	return access, err
}

func withdrawTeamOffers(ctx context.Context, tx managementExecer, scope string, args ...any) error {
	_, err := tx.ExecContext(ctx, `UPDATE team_dispatches SET state='withdrawn',offer_expires_at=NULL WHERE state='offered' AND (`+scope+`)`, args...)
	return err
}

func lockTeamSupervisorIDs(ctx context.Context, tx *sql.Tx, ids ...*string) error {
	values := []string{}
	for _, id := range ids {
		if id != nil {
			values = append(values, *id)
		}
	}
	slices.Sort(values)
	for _, id := range slices.Compact(values) {
		var locked string
		if err := tx.QueryRowContext(ctx, `SELECT id FROM team_supervisors WHERE id=$1 FOR UPDATE`, id).Scan(&locked); err != nil {
			return dbError(err)
		}
	}
	return nil
}

func teamSupervisorManagedCount(ctx context.Context, q queryDB, supervisor string) (int, int, error) {
	var assigned, retained int
	err := q.QueryRowContext(ctx, `SELECT count(*) FILTER(WHERE supervisor_id=$1 AND (node_id IS NULL OR NOT process_reclaimed)),
 count(*) FILTER(WHERE created_by_supervisor_id=$1 AND NOT process_reclaimed) FROM team_workers
 WHERE supervisor_id=$1 OR created_by_supervisor_id=$1`, supervisor).Scan(&assigned, &retained)
	return assigned, retained, err
}

func teamAssignmentLimit(ctx context.Context, q queryDB, s teamSupervisor, workspace string) (int, error) {
	var raw []byte
	err := q.QueryRowContext(ctx, `SELECT r.capabilities FROM team_supervisor_workspaces g
 LEFT JOIN team_supervisor_registrations r ON r.workspace_id=g.workspace_id AND r.supervisor_id=g.supervisor_id
 AND r.credential_id=g.credential_id AND g.credential_hash IS NOT NULL AND r.expires_at>clock_timestamp()
 WHERE g.workspace_id=$1 AND g.supervisor_id=$2 AND g.granted`, workspace, s.ID).Scan(&raw)
	if err != nil {
		return 0, dbError(err)
	}
	if len(raw) == 0 {
		return s.Limits.Workers, nil
	}
	var caps teamSupervisorCapabilities
	if err = json.Unmarshal(raw, &caps); err != nil {
		return 0, err
	}
	return min(s.Limits.Workers, caps.MaxWorkers), nil
}

type teamWorkerEnrollRequest struct {
	WorkspaceID string `json:"workspaceId"`
	Name        string `json:"name"`
	RequestID   string `json:"requestId"`
}

func (p *Postgres) enrollTeamWorker(ctx context.Context, actor platformActor, request teamWorkerEnrollRequest) (teamWorker, teamSupervisorAccess, error) {
	request.Name, request.WorkspaceID, request.RequestID = strings.TrimSpace(request.Name), strings.ToLower(request.WorkspaceID), strings.ToLower(request.RequestID)
	if !ValidID(request.WorkspaceID) || !ValidID(request.RequestID) || !configName(request.Name) {
		return teamWorker{}, teamSupervisorAccess{}, ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return teamWorker{}, teamSupervisorAccess{}, err
	}
	defer tx.Rollback()
	if err = lockManagementSuperAdmin(ctx, tx, actor); err != nil {
		return teamWorker{}, teamSupervisorAccess{}, err
	}
	if err = requireActiveWorkspace(ctx, tx, request.WorkspaceID); err != nil {
		return teamWorker{}, teamSupervisorAccess{}, err
	}
	receipt := adminTeamRequest(actor, request.WorkspaceID, "enroll_worker", request.RequestID)
	id, digest, err := receipt.lookup(ctx, tx, request)
	if err != nil {
		return teamWorker{}, teamSupervisorAccess{}, err
	}
	var access teamSupervisorAccess
	if id == "" {
		id = NewID()
		if _, err = tx.ExecContext(ctx, `INSERT INTO team_workers(id,workspace_id,name) VALUES($1,$2,$3)`, id, request.WorkspaceID, request.Name); err != nil {
			return teamWorker{}, access, err
		}
		access, err = issueTeamWorkerToken(ctx, tx, teamWorker{ID: id, WorkspaceID: request.WorkspaceID})
		if err == nil {
			err = receipt.save(ctx, tx, digest, id)
		}
		if err == nil {
			err = recordManagementAction(ctx, tx, actor, "enroll_worker", "worker", id, &request.WorkspaceID, &request.RequestID)
		}
		if err != nil {
			return teamWorker{}, teamSupervisorAccess{}, err
		}
	}
	item, err := readTeamWorker(ctx, tx, id, false)
	if err == nil {
		item, err = p.teamWorkerView(ctx, tx, item, true)
	}
	if err != nil {
		return item, teamSupervisorAccess{}, err
	}
	return item, access, tx.Commit()
}

func (p *Postgres) assignTeamWorker(ctx context.Context, actor platformActor, id string, expected int, supervisor *string) (teamWorker, error) {
	if !ValidID(id) || !validTeamVersion(expected) || (supervisor != nil && !ValidID(*supervisor)) {
		return teamWorker{}, ErrInvalid
	}
	if supervisor != nil {
		supervisor = stringPointer(strings.ToLower(*supervisor))
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return teamWorker{}, err
	}
	defer tx.Rollback()
	if err = lockManagementSuperAdmin(ctx, tx, actor); err != nil {
		return teamWorker{}, err
	}
	w, err := readTeamWorker(ctx, tx, id, false)
	if err != nil {
		return teamWorker{}, err
	}
	if err = requireActiveWorkspace(ctx, tx, w.WorkspaceID); err != nil {
		return teamWorker{}, err
	}
	if err = lockTeamSupervisorIDs(ctx, tx, w.SupervisorID, supervisor); err != nil {
		return teamWorker{}, err
	}
	observedVersion := w.AssignmentVersion
	w, err = readTeamWorker(ctx, tx, id, true)
	if err != nil {
		return teamWorker{}, err
	}
	if w.AssignmentVersion != expected || w.AssignmentVersion != observedVersion {
		return teamWorker{}, errTeamAssignment
	}
	if w.Process != nil && w.Process.Reclaimed {
		return teamWorker{}, errManagementAction
	}
	if stringValue(w.SupervisorID) != stringValue(supervisor) {
		if supervisor != nil {
			s, err := readTeamSupervisor(ctx, tx, *supervisor, false)
			if err != nil {
				return teamWorker{}, err
			}
			if !s.Enabled {
				return teamWorker{}, ErrNotFound
			}
			limit, err := teamAssignmentLimit(ctx, tx, s, w.WorkspaceID)
			if err != nil {
				return teamWorker{}, err
			}
			assigned, _, err := teamSupervisorManagedCount(ctx, tx, s.ID)
			if err != nil {
				return teamWorker{}, err
			}
			if assigned >= limit {
				return teamWorker{}, errTeamQuota
			}
		}
		if _, err = tx.ExecContext(ctx, `UPDATE team_workers SET supervisor_id=$2,assignment_version=assignment_version+1 WHERE id=$1`, w.ID, supervisor); err != nil {
			return teamWorker{}, err
		}
		if err = withdrawTeamOffers(ctx, tx, `worker_id=$1`, w.ID); err != nil {
			return teamWorker{}, err
		}
		w.SupervisorID, w.AssignmentVersion = supervisor, w.AssignmentVersion+1
	}
	entry := platformAudit(actor, "assign", "worker", w.ID, &w.WorkspaceID)
	entry.team = teamAuditRefs{supervisor: supervisor, worker: &w.ID, version: &w.AssignmentVersion}
	if err = entry.record(ctx, tx, "succeeded", nil); err != nil {
		return teamWorker{}, err
	}
	item, err := p.teamWorkerView(ctx, tx, w, true)
	if err != nil {
		return item, err
	}
	return item, tx.Commit()
}
