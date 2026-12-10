package server

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/lib/pq"
)

type teamDispatchRequest struct {
	RegistrationID    string `json:"registrationId"`
	RequestID         string `json:"requestId"`
	RunID             string `json:"runId"`
	WorkerID          string `json:"workerId"`
	AssignmentVersion int    `json:"expectedAssignmentVersion"`
}

type teamRunReply struct {
	RunID  string  `json:"runId"`
	Status string  `json:"status"`
	Team   runTeam `json:"team"`
}

func readTeamDispatchReply(ctx context.Context, q queryDB, id string) (teamRunReply, error) {
	var reply teamRunReply
	var raw []byte
	err := q.QueryRowContext(ctx, `SELECT d.run_id,CASE WHEN d.attempt_id IS NULL THEN 'queued' ELSE r.status END,
 whippet_team_dispatch_view(d,d.mode) FROM team_dispatches d JOIN runs r ON r.id=d.run_id WHERE d.id=$1`, id).
		Scan(&reply.RunID, &reply.Status, &raw)
	if err != nil {
		return reply, dbError(err)
	}
	err = json.Unmarshal(raw, &reply.Team)
	return reply, err
}

func (p *Postgres) dispatchTeamRun(ctx context.Context, principal teamSupervisorPrincipal, request teamDispatchRequest) (teamRunReply, error) {
	request.RequestID, request.WorkerID, request.RunID = strings.ToLower(request.RequestID), strings.ToLower(request.WorkerID), strings.ToLower(request.RunID)
	if !ValidID(request.RequestID) || !ValidID(request.RunID) || !ValidID(request.WorkerID) || !validTeamVersion(request.AssignmentVersion) {
		return teamRunReply{}, ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return teamRunReply{}, err
	}
	defer tx.Rollback()
	s, r, err := lockTeamCommand(ctx, tx, principal, request.RegistrationID, "dispatch")
	if err != nil {
		return teamRunReply{}, err
	}
	w, err := readTeamWorker(ctx, tx, request.WorkerID, false)
	if err != nil {
		return teamRunReply{}, err
	}
	if w.WorkspaceID != principal.WorkspaceID || stringValue(w.SupervisorID) != s.ID {
		return teamRunReply{}, ErrNotFound
	}
	var node nodeDispatchState
	var conn nodeConnectionView
	if w.Origin.NodeID != nil {
		node, err = readNodeDispatchState(ctx, tx, *w.Origin.NodeID, true)
		if err != nil {
			return teamRunReply{}, err
		}
		conn = p.nodeConnection(node.ID)
	}
	w, err = readTeamWorker(ctx, tx, w.ID, true)
	if err != nil {
		return teamRunReply{}, err
	}
	if w.WorkspaceID != principal.WorkspaceID || stringValue(w.SupervisorID) != s.ID {
		return teamRunReply{}, ErrNotFound
	}
	var runKind, status string
	var customReportEnabled bool
	var teamMode, skill, engine *string
	err = tx.QueryRowContext(ctx, `SELECT kind,status,team_mode,author_payload->>'skillId',author_payload->'runtime'->>'engine',custom_report IS NOT NULL
	 FROM runs WHERE id=$1 AND workspace_id=$2 AND NOT EXISTS(SELECT FROM gateway_author_dispatches g WHERE g.run_id=runs.id)
	 FOR UPDATE`, request.RunID, w.WorkspaceID).Scan(&runKind, &status, &teamMode, &skill, &engine, &customReportEnabled)
	if err != nil {
		return teamRunReply{}, dbError(err)
	}
	rec := teamRequest{"supervisor", s.ID, w.WorkspaceID, "team_dispatch", request.RequestID}
	id, digest, err := rec.lookup(ctx, tx, struct {
		Run, Worker string
		Version     int
	}{request.RunID, w.ID, request.AssignmentVersion})
	if err != nil {
		return teamRunReply{}, err
	}
	if id != "" {
		reply, err := readTeamDispatchReply(ctx, tx, id)
		if err != nil {
			return reply, err
		}
		return reply, tx.Commit()
	}
	if w.AssignmentVersion != request.AssignmentVersion {
		return teamRunReply{}, errTeamAssignment
	}
	if teamMode == nil || status != "queued" {
		return teamRunReply{}, ErrConflict
	}
	if *teamMode != w.Origin.Kind {
		return teamRunReply{}, errManagementUnsupported
	}
	if customReportEnabled && (node.ID == "" || !conn.supportsCustomReport()) {
		return teamRunReply{}, errManagementUnsupported
	}
	if runKind == "author" {
		view, err := p.readTeamSupervisorContext(ctx, tx, s, w.WorkspaceID)
		if err != nil {
			return teamRunReply{}, err
		}
		if view.Workspace.Readiness != "ready" {
			return teamRunReply{}, errTeamModel
		}
	}
	if err = withdrawTeamOffers(ctx, tx, `(worker_id=$1 OR run_id=$2) AND offer_expires_at<=clock_timestamp()`, w.ID, request.RunID); err != nil {
		return teamRunReply{}, err
	}
	var reserved bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM team_dispatches WHERE run_id=$1 AND state IN ('offered','active'))`, request.RunID).Scan(&reserved); err != nil {
		return teamRunReply{}, err
	}
	if reserved {
		return teamRunReply{}, ErrConflict
	}
	w, err = p.teamWorkerView(ctx, tx, w, false)
	if err != nil {
		return teamRunReply{}, err
	}
	if !w.Accepting {
		return teamRunReply{}, errManagementClaimPaused
	}
	if w.Connection != "online" || w.Capabilities == nil {
		return teamRunReply{}, errTeamWorker
	}
	if w.Capacity.Occupied != 0 {
		return teamRunReply{}, errTeamCapacity
	}
	if !teamSupportsWork(r.capabilities, *w.Capabilities, runKind, skill, engine, *teamMode) {
		return teamRunReply{}, errManagementUnsupported
	}
	var used int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM team_dispatches WHERE registration_id=$1 AND heartbeat_sequence=$2`, r.id, r.sequence).Scan(&used); err != nil {
		return teamRunReply{}, err
	}
	if r.freeDispatch == nil || used >= *r.freeDispatch {
		return teamRunReply{}, errTeamCapacity
	}
	id = NewID()
	state := "offered"
	var attempt *string
	var expires *time.Time
	if node.ID != "" {
		if !node.allows(w.WorkspaceID) || !conn.acceptsTeamLaunch(w.Capabilities.Engine) {
			return teamRunReply{}, errTeamNode
		}
		dispatched, _, err := p.claimManagedRun(ctx, tx, node.ID, pq.StringArray{w.WorkspaceID}, conn, &request.RunID)
		if err != nil {
			return teamRunReply{}, err
		}
		if dispatched == nil {
			return teamRunReply{}, ErrConflict
		}
		state, attempt = "active", &dispatched.AttemptID
	} else {
		deadline := time.Now().UTC().Add(90 * time.Second)
		expires = &deadline
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO team_dispatches(id,run_id,workspace_id,supervisor_id,worker_id,assignment_version,
 registration_id,heartbeat_sequence,supervisor_config_version,mode,state,offer_expires_at,attempt_id,node_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`, id, request.RunID, w.WorkspaceID, s.ID, w.ID,
		w.AssignmentVersion, r.id, r.sequence, s.Model.ConfigVersion, *teamMode, state, expires, attempt, w.Origin.NodeID)
	if err == nil {
		err = rec.save(ctx, tx, digest, id)
	}
	if err == nil {
		entry := (teamWorkerActor{supervisor: &principal}).audit("dispatch", w, &request.RequestID)
		entry.team.run, entry.team.attempt = &request.RunID, attempt
		err = entry.record(ctx, tx, "accepted", nil)
	}
	if err != nil {
		return teamRunReply{}, err
	}
	reply, err := readTeamDispatchReply(ctx, tx, id)
	if err != nil {
		return reply, err
	}
	return reply, tx.Commit()
}

func teamSupportsWork(s teamSupervisorCapabilities, w teamWorkerCapabilities, kind string, skill, engine *string, mode string) bool {
	if !slices.Contains(s.RunKinds, kind) || !slices.Contains(w.RunKinds, kind) || !slices.Contains(s.Engines, w.Engine) {
		return false
	}
	if kind != "author" {
		return true
	}
	return slices.Contains(s.SkillIDs, stringValue(skill)) && slices.Contains(w.SkillIDs, stringValue(skill)) &&
		(mode != "managed" || w.Engine == stringValue(engine))
}

type teamListRequest struct {
	RegistrationID string  `json:"registrationId"`
	Limit          *int    `json:"limit"`
	After          *string `json:"after"`
}

type teamQueuedRun struct {
	RunID     string    `json:"runId"`
	Kind      string    `json:"kind"`
	SkillID   *string   `json:"skillId"`
	Mode      string    `json:"mode"`
	CreatedAt time.Time `json:"createdAt"`
}

func (p *Postgres) listTeamForSupervisor(ctx context.Context, principal teamSupervisorPrincipal, request teamListRequest, tasks bool) (any, error) {
	limit := 20
	if request.Limit != nil {
		limit = *request.Limit
	}
	after := strings.ToLower(stringValue(request.After))
	if limit < 1 || limit > 50 || (request.After != nil && !ValidID(after)) {
		return nil, ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	supervisor, registration, err := lockTeamCommand(ctx, tx, principal, request.RegistrationID, "")
	if err != nil {
		return nil, err
	}
	if !tasks {
		operations := teamEffectiveOperations(supervisor.Operations, registration.capabilities.Operations)
		workers, err := p.listTeamWorkers(ctx, tx, principal.WorkspaceID, principal.SupervisorID, after, limit, false, operations...)
		if err != nil {
			return nil, err
		}
		if err = auditTeamSupervisor(ctx, tx, principal, "team_list_workers", "succeeded", nil, nil); err != nil {
			return nil, err
		}
		return workers, tx.Commit()
	}
	rows, err := tx.QueryContext(ctx, `SELECT r.id,r.kind,r.author_payload->>'skillId',r.team_mode,r.created_at
 FROM runs r WHERE r.workspace_id=$1 AND r.team_mode IS NOT NULL AND r.status='queued'
 AND NOT EXISTS(SELECT FROM gateway_author_dispatches g WHERE g.run_id=r.id)
 AND ($2='' OR r.id>NULLIF($2,'')::uuid)
 AND NOT EXISTS(SELECT FROM team_dispatches d WHERE d.run_id=r.id AND d.state='offered' AND d.offer_expires_at>clock_timestamp())
 ORDER BY r.id LIMIT $3`, principal.WorkspaceID, after, limit+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []teamQueuedRun{}
	for rows.Next() {
		var item teamQueuedRun
		if err = rows.Scan(&item.RunID, &item.Kind, &item.SkillID, &item.Mode, &item.CreatedAt); err != nil {
			return nil, err
		}
		item.CreatedAt = item.CreatedAt.UTC()
		items = append(items, item)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if err = auditTeamSupervisor(ctx, tx, principal, "team_list_tasks", "succeeded", nil, nil); err != nil {
		return nil, err
	}
	return paginateManagement(items, limit, func(r teamQueuedRun) string { return r.RunID }), tx.Commit()
}

func (p *Postgres) sweepTeamDispatch(ctx context.Context) error {
	statements := []string{
		`UPDATE team_dispatches d SET state='withdrawn',offer_expires_at=NULL WHERE state='offered' AND
 (offer_expires_at<=clock_timestamp() OR NOT EXISTS(SELECT FROM runs r,team_workers w,team_supervisors s,
 team_supervisor_workspaces g,team_supervisor_registrations reg,workspaces a
 WHERE r.id=d.run_id AND r.status='queued' AND a.id=d.workspace_id AND a.archive_status='active'
 AND w.id=d.worker_id AND w.assignment_version=d.assignment_version AND w.supervisor_id=d.supervisor_id AND w.accepting
 AND s.id=d.supervisor_id AND s.enabled AND s.config_version=d.supervisor_config_version AND 'dispatch'=ANY(s.operations)
 AND g.supervisor_id=s.id AND g.workspace_id=a.id AND g.granted AND g.credential_hash IS NOT NULL
 AND reg.supervisor_id=s.id AND reg.workspace_id=a.id AND reg.credential_id=g.credential_id
 AND reg.connection_id=d.registration_id AND reg.expires_at>clock_timestamp()))`,
		`WITH reclaimed AS (
 UPDATE team_dispatches d SET state='done' FROM runs r WHERE d.state='active' AND r.id=d.run_id AND r.attempt_id=d.attempt_id
 AND r.status IN ('succeeded','failed','cancelled','timed_out','interrupted') AND
 ((d.mode='managed' AND r.slot_released) OR (d.mode='external' AND EXISTS(
 SELECT FROM external_author_claims c WHERE c.attempt_id=d.attempt_id AND c.state<>'active'
 AND NOT EXISTS(SELECT FROM agent_browser_leases l WHERE l.session_id=c.browser_session_id AND NOT l.reclaimed))))
 RETURNING d.worker_id,d.workspace_id,d.supervisor_id,d.run_id,d.attempt_id,d.assignment_version,d.cancel_request_id,d.reason
 ) INSERT INTO site_management_audit(actor_kind,actor_id,action,target_type,target_id,workspace_id,outcome,code,request_id,
 team_supervisor_id,team_worker_id,team_run_id,team_attempt_id,team_assignment_version)
 SELECT 'system','server','reclaim_attempt','worker',worker_id::text,workspace_id,'succeeded',reason,cancel_request_id,
 supervisor_id,worker_id,run_id,attempt_id,assignment_version FROM reclaimed`,
		`UPDATE team_workers SET process_state='failed',process_reason='launch_timed_out',process_reclaimed=NOT launch_sent
 WHERE process_state='starting' AND launch_deadline<=clock_timestamp()`,
		`UPDATE team_workers w SET accepting=false,process_state=CASE WHEN launch_sent THEN 'stopping' ELSE 'stopped' END,
 process_reclaimed=NOT launch_sent FROM managers n,workspaces a WHERE w.node_id=n.id AND w.workspace_id=a.id
 AND w.process_state IN ('starting','ready') AND NOT w.process_reclaimed
 AND (n.dispatch_state IN ('draining','removed') OR (n.dispatch_workspace_ids IS NOT NULL AND NOT a.id=ANY(n.dispatch_workspace_ids))
 OR a.archive_status<>'active')
 AND NOT EXISTS(SELECT FROM team_dispatches d WHERE d.worker_id=w.id AND d.state IN ('offered','active'))`,
	}
	for _, query := range statements {
		if _, err := p.DB.ExecContext(ctx, query); err != nil {
			return err
		}
	}
	return nil
}
