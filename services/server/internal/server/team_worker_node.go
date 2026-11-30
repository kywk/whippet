package server

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"
)

func lockTeamCommand(ctx context.Context, tx *sql.Tx, principal teamSupervisorPrincipal, registration, operation string) (teamSupervisor, teamSupervisorRegistration, error) {
	if !ValidID(registration) || !ValidID(principal.SupervisorID) || !ValidID(principal.WorkspaceID) {
		return teamSupervisor{}, teamSupervisorRegistration{}, ErrInvalid
	}
	if err := requireActiveWorkspace(ctx, tx, principal.WorkspaceID); err != nil {
		return teamSupervisor{}, teamSupervisorRegistration{}, err
	}
	// A supervisor's worker and retained-launch quotas span workspaces.
	if err := lockTeamSupervisorIDs(ctx, tx, &principal.SupervisorID); err != nil {
		return teamSupervisor{}, teamSupervisorRegistration{}, err
	}
	s, err := lockTeamSupervisorAccess(ctx, tx, principal, true)
	if err != nil {
		return s, teamSupervisorRegistration{}, err
	}
	reg, err := lockTeamRegistration(ctx, tx, principal, strings.ToLower(registration))
	if err != nil {
		return s, reg, err
	}
	needsHeartbeat := operation == "launch" || operation == "dispatch"
	if operation != "" && (needsHeartbeat && reg.sequence == 0 || !slices.Contains(s.Operations, operation) || !slices.Contains(reg.capabilities.Operations, operation)) {
		return s, reg, errForbidden
	}
	return s, reg, nil
}

type teamLaunchRequest struct {
	RegistrationID string `json:"registrationId"`
	RequestID      string `json:"requestId"`
	NodeID         string `json:"nodeId"`
	Name           string `json:"name"`
	Engine         string `json:"engine"`
}

func (p *Postgres) launchTeamWorker(ctx context.Context, principal teamSupervisorPrincipal, request teamLaunchRequest) (teamWorker, error) {
	request.Name, request.RequestID = strings.TrimSpace(request.Name), strings.ToLower(request.RequestID)
	if !ValidID(request.RequestID) || !configName(request.Name) || !teamNodeID.MatchString(request.NodeID) || !validSiteAIEngine(request.Engine) {
		return teamWorker{}, ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return teamWorker{}, err
	}
	defer tx.Rollback()
	s, r, err := lockTeamCommand(ctx, tx, principal, request.RegistrationID, "launch")
	if err != nil {
		return teamWorker{}, err
	}
	rec := teamRequest{"supervisor", s.ID, principal.WorkspaceID, "team_launch", request.RequestID}
	id, digest, err := rec.lookup(ctx, tx, []string{request.NodeID, request.Name, request.Engine})
	if err != nil {
		return teamWorker{}, err
	}
	if id == "" {
		if !slices.Contains(r.capabilities.Engines, request.Engine) {
			return teamWorker{}, errSiteAIUnsupported
		}
		assigned, retained, err := teamSupervisorManagedCount(ctx, tx, s.ID)
		if err != nil {
			return teamWorker{}, err
		}
		if assigned >= min(s.Limits.Workers, r.capabilities.MaxWorkers) || retained >= min(s.Limits.Launches, r.capabilities.MaxLaunches) {
			return teamWorker{}, errTeamQuota
		}
		var used int
		err = tx.QueryRowContext(ctx, `SELECT count(*) FROM team_workers WHERE created_by_supervisor_id=$1
 AND launch_registration_id=$2 AND launch_sequence=$3`, s.ID, r.id, r.sequence).Scan(&used)
		if err != nil {
			return teamWorker{}, err
		}
		if r.freeLaunches == nil || used >= *r.freeLaunches {
			return teamWorker{}, errTeamCapacity
		}
		node, err := readSiteAIManager(ctx, tx, request.NodeID, true)
		if err != nil {
			return teamWorker{}, err
		}
		conn := p.nodeConnection(node.ID)
		if !node.allows(principal.WorkspaceID) || !conn.acceptsTeamLaunch(request.Engine) {
			return teamWorker{}, errTeamNode
		}
		occupied, err := siteAIManagerOccupancy(ctx, tx, node.ID)
		if err != nil {
			return teamWorker{}, err
		}
		if conn.available(node.Capacity, occupied) < 1 {
			return teamWorker{}, errTeamCapacity
		}
		id = NewID()
		_, err = tx.ExecContext(ctx, `INSERT INTO team_workers(id,workspace_id,name,supervisor_id,node_id,launch_id,
 created_by_supervisor_id,launch_engine,launch_deadline,launch_registration_id,launch_sequence,process_state)
 VALUES($1,$2,$3,$4,$5,$6,$4,$7,clock_timestamp()+interval '60 seconds',$8,$9,'starting')`,
			id, principal.WorkspaceID, request.Name, s.ID, node.ID, NewID(), request.Engine, r.id, r.sequence)
		if err == nil {
			err = rec.save(ctx, tx, digest, id)
		}
		if err == nil {
			started := teamWorker{ID: id, WorkspaceID: principal.WorkspaceID, SupervisorID: &s.ID, AssignmentVersion: 1}
			err = (teamWorkerActor{supervisor: &principal}).audit("launch", started, &request.RequestID).record(ctx, tx, "accepted", nil)
		}
		if err != nil {
			return teamWorker{}, err
		}
	}
	w, err := readTeamWorker(ctx, tx, id, false)
	if err != nil {
		return teamWorker{}, err
	}
	if stringValue(w.SupervisorID) != s.ID || w.WorkspaceID != principal.WorkspaceID {
		return teamWorker{}, ErrNotFound
	}
	w.controlOperations = teamEffectiveOperations(s.Operations, r.capabilities.Operations)
	w, err = p.teamWorkerView(ctx, tx, w, false)
	if err != nil {
		return teamWorker{}, err
	}
	return w, tx.Commit()
}

func (c siteAIConnectionView) supportsTeamWorkers() bool {
	return !c.Legacy && slices.Contains(c.TeamOperations, "launch")
}

func (c siteAIConnectionView) acceptsTeamLaunch(engine string) bool {
	return c.supportsTeamWorkers() && c.TeamReconciled && c.FreeSlots != nil && c.online(time.Now()) && c.supports(engine)
}

func (p *Postgres) checkTeamWorkerInventory(ctx context.Context, s *Session, items []teamWorkerInventory) (map[string]teamWorkerInventory, bool, error) {
	if !s.siteAI.supportsTeamWorkers() {
		if len(items) > 0 {
			return nil, false, errTeamNodeForbidden
		}
		return nil, true, nil
	}
	inventory := make(map[string]teamWorkerInventory, len(items))
	seenLaunch := make(map[string]bool, len(items))
	for _, item := range items {
		item.WorkerID, item.LaunchID = strings.ToLower(item.WorkerID), strings.ToLower(item.LaunchID)
		_, seen := inventory[item.WorkerID]
		if !ValidID(item.WorkerID) || !ValidID(item.LaunchID) || seen || seenLaunch[item.LaunchID] ||
			!slices.Contains([]string{"starting", "ready", "stopping"}, item.State) {
			return nil, false, ErrInvalid
		}
		var reclaimed, sent bool
		err := p.DB.QueryRowContext(ctx, `SELECT process_reclaimed,launch_sent FROM team_workers WHERE id=$1 AND launch_id=$2 AND node_id=$3`,
			item.WorkerID, item.LaunchID, s.managerID).Scan(&reclaimed, &sent)
		if errors.Is(err, sql.ErrNoRows) || err == nil && !sent {
			return nil, false, errTeamNodeForbidden
		}
		if err != nil {
			return nil, false, err
		}
		seenLaunch[item.LaunchID] = true
		if !reclaimed {
			inventory[item.WorkerID] = item
		}
	}
	rows, err := p.DB.QueryContext(ctx, `SELECT id FROM team_workers WHERE node_id=$1 AND launch_sent AND NOT process_reclaimed
 AND launch_epoch IS DISTINCT FROM $2`, s.managerID, s.liveEpoch)
	if err != nil {
		return nil, false, err
	}
	ids, err := scanTeamIDs(rows)
	if err != nil {
		return nil, false, err
	}
	for _, id := range ids {
		if _, ok := inventory[id]; !ok {
			return inventory, false, nil
		}
	}
	return inventory, true, nil
}

type teamWorkerStateReport struct {
	teamWorkerInventory
	Code      *string `json:"code"`
	Reclaimed *bool   `json:"reclaimed"`
}

func (r teamWorkerStateReport) valid() bool {
	if !ValidID(r.WorkerID) || !ValidID(r.LaunchID) || r.Reclaimed == nil {
		return false
	}
	switch r.State {
	case "ready":
		return r.Code == nil && !*r.Reclaimed
	case "failed":
		return stringValue(r.Code) == "launch_failed" || stringValue(r.Code) == "launch_timed_out"
	case "stopped":
		return (*r.Reclaimed && r.Code == nil) || (!*r.Reclaimed && stringValue(r.Code) == "cleanup_pending")
	}
	return false
}

func (p *Postgres) finishTeamWorkerLaunch(ctx context.Context, session *Session, r teamWorkerStateReport) error {
	if !session.siteAI.supportsTeamWorkers() {
		return errTeamNodeForbidden
	}
	if !r.valid() {
		return ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	w, err := readTeamWorker(ctx, tx, r.WorkerID, true)
	if errors.Is(err, ErrNotFound) {
		return errTeamNodeForbidden
	}
	if err != nil {
		return err
	}
	if stringValue(w.Origin.NodeID) != session.managerID || stringValue(w.Origin.LaunchID) != strings.ToLower(r.LaunchID) || !w.launchSent {
		return errTeamNodeForbidden
	}
	if w.Process.Reclaimed {
		return tx.Commit()
	}
	state, reason := r.State, r.Code
	if state == "ready" && w.Process.State == "starting" && !time.Now().Before(*w.launchDeadline) {
		state, reason = "failed", stringPointer("launch_timed_out")
	} else if state == "ready" && w.Process.State != "starting" {
		return tx.Commit()
	} else if w.Process.State == "failed" || w.Process.State == "stopped" {
		state, reason = w.Process.State, w.Process.Reason
	}
	if state == "stopped" && *r.Reclaimed {
		reason = nil
	}
	_, err = tx.ExecContext(ctx, `UPDATE team_workers SET process_state=$2,process_reason=$3,process_reclaimed=$4,
 last_activity_at=clock_timestamp() WHERE id=$1`, w.ID, state, reason, *r.Reclaimed)
	if err != nil {
		return err
	}
	if *r.Reclaimed {
		entry := managementAudit{actorKind: "node", actorID: session.managerID, action: "team.worker_state", target: "worker", targetID: w.ID,
			workspace: &w.WorkspaceID, team: teamAuditRefs{supervisor: w.SupervisorID, worker: &w.ID, version: &w.AssignmentVersion}}
		if err = tx.QueryRowContext(ctx, `SELECT stop_request_id,CASE WHEN stop_request_id IS NULL THEN supervisor_id ELSE stop_supervisor_id END,
 COALESCE(stop_assignment_version,assignment_version) FROM team_workers WHERE id=$1`, w.ID).
			Scan(&entry.requestID, &entry.team.supervisor, &entry.team.version); err != nil {
			return err
		}
		if err = entry.record(ctx, tx, "succeeded", reason); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (p *Postgres) sendTeamWorkers(ctx context.Context, s *Session, live map[string]bool) error {
	if !s.siteAI.supportsTeamWorkers() {
		return nil
	}
	rows, err := p.DB.QueryContext(ctx, `SELECT id FROM team_workers WHERE node_id=$1 AND NOT process_reclaimed
 AND (process_state IN ('starting','stopping','stopped') OR process_state='failed' AND process_reason='launch_timed_out') ORDER BY id`, s.managerID)
	if err != nil {
		return err
	}
	ids, err := scanTeamIDs(rows)
	if err != nil {
		return err
	}
	for _, id := range ids {
		w, err := readTeamWorker(ctx, p.DB, id, false)
		if err != nil {
			return err
		}
		if w.Process.Reclaimed {
			continue
		}
		kind := "team.worker_stop"
		payload := map[string]any{"workerId": w.ID, "launchId": w.Origin.LaunchID}
		if w.Process.State == "starting" {
			if (!s.siteAI.TeamReconciled && !w.launchSent) || !time.Now().Before(*w.launchDeadline) {
				continue
			}
			kind = "team.worker_start"
			if _, reported := s.siteAI.TeamWorkers[w.ID]; reported {
				continue
			}
			payload["workspaceId"], payload["createdBySupervisorId"], payload["engine"], payload["deadlineAt"] =
				w.WorkspaceID, w.Origin.CreatedBy, w.engine, w.launchDeadline.UTC()
		} else if !slices.Contains(s.siteAI.TeamOperations, "stop") {
			continue
		}
		key := kind + ":" + *w.Origin.LaunchID
		live[key] = true
		if time.Since(s.sent[key]) < 5*time.Second {
			continue
		}
		if kind == "team.worker_start" {
			res, err := p.DB.ExecContext(ctx, `UPDATE team_workers w SET launch_sent=true,launch_epoch=$2 WHERE id=$1
 AND process_state='starting' AND launch_deadline>clock_timestamp()
 AND EXISTS(SELECT FROM workspaces a,managers n,team_supervisors t,team_supervisor_workspaces g WHERE
 a.id=w.workspace_id AND a.archive_status='active' AND n.id=w.node_id AND n.dispatch_state='enabled'
 AND (n.dispatch_workspace_ids IS NULL OR a.id=ANY(n.dispatch_workspace_ids)) AND t.id=w.created_by_supervisor_id AND t.enabled
 AND g.supervisor_id=t.id AND g.workspace_id=a.id AND g.granted)`, w.ID, s.liveEpoch)
			if err != nil {
				return err
			}
			if n, err := res.RowsAffected(); err != nil || n == 0 {
				if err != nil {
					return err
				}
				continue
			}
		}
		if err := s.peer.Send(NewEnvelope(kind, s.managerID, "", "", payload)); err != nil {
			s.ready.Store(false)
			p.nodeConnections.Delete(s.managerID)
			_ = s.peer.Close()
			return err
		}
		s.sent[key] = time.Now()
	}
	return nil
}
