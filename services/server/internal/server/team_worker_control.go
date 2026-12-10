package server

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"time"
)

type teamWorkerCommand struct {
	RegistrationID string `json:"registrationId"`
	WorkerID       string `json:"workerId"`
	Version        int    `json:"expectedAssignmentVersion"`
}

type teamWorkerActor struct {
	admin      platformActor
	supervisor *teamSupervisorPrincipal
}

func (p *Postgres) lockControlledTeamWorker(ctx context.Context, tx *sql.Tx, actor teamWorkerActor, command teamWorkerCommand, operation string, lockNode bool) (teamWorker, error) {
	id := strings.ToLower(command.WorkerID)
	if !ValidID(id) || !validTeamVersion(command.Version) {
		return teamWorker{}, ErrInvalid
	}
	var operations []string
	if actor.supervisor != nil {
		supervisor, reg, err := lockTeamCommand(ctx, tx, *actor.supervisor, command.RegistrationID, operation)
		if err != nil {
			return teamWorker{}, err
		}
		operations = teamEffectiveOperations(supervisor.Operations, reg.capabilities.Operations)
	} else if err := lockManagementSuperAdmin(ctx, tx, actor.admin); err != nil {
		return teamWorker{}, err
	}
	before, err := readTeamWorker(ctx, tx, id, false)
	if err != nil {
		return teamWorker{}, err
	}
	if actor.supervisor != nil && !actor.owns(before) {
		return teamWorker{}, ErrNotFound
	}
	if actor.supervisor == nil {
		if err = requireActiveWorkspace(ctx, tx, before.WorkspaceID); err != nil {
			return teamWorker{}, err
		}
		if err = lockTeamSupervisorIDs(ctx, tx, before.SupervisorID); err != nil {
			return teamWorker{}, err
		}
	}
	if lockNode && before.Origin.NodeID != nil {
		if _, err = readNodeDispatchState(ctx, tx, *before.Origin.NodeID, true); err != nil {
			return teamWorker{}, err
		}
	}
	w, err := readTeamWorker(ctx, tx, id, true)
	if err != nil {
		return w, err
	}
	if actor.supervisor != nil && !actor.owns(w) {
		return teamWorker{}, ErrNotFound
	}
	if actor.supervisor == nil && w.AssignmentVersion != before.AssignmentVersion {
		return w, errTeamAssignment
	}
	w.controlOperations = operations
	return w, nil
}

func (actor teamWorkerActor) owns(w teamWorker) bool {
	return actor.supervisor.WorkspaceID == w.WorkspaceID && actor.supervisor.SupervisorID == stringValue(w.SupervisorID)
}

func (actor teamWorkerActor) audit(action string, w teamWorker, requestID *string) managementAudit {
	entry := platformAudit(actor.admin, action, "worker", w.ID, &w.WorkspaceID)
	if actor.supervisor != nil {
		entry.actorKind, entry.actorID, entry.action = "supervisor", actor.supervisor.SupervisorID, "team_"+action
	}
	entry.requestID = requestID
	entry.team = teamAuditRefs{supervisor: w.SupervisorID, worker: &w.ID, version: &w.AssignmentVersion}
	return entry
}

func checkTeamWorkerVersion(w teamWorker, version int) error {
	if w.AssignmentVersion != version {
		return errTeamAssignment
	}
	return nil
}

func (p *Postgres) setTeamWorkerAccepting(ctx context.Context, actor teamWorkerActor, command teamWorkerCommand, accepting bool) (teamWorker, error) {
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return teamWorker{}, err
	}
	defer tx.Rollback()
	w, err := p.lockControlledTeamWorker(ctx, tx, actor, command, "set_accepting", accepting)
	if err != nil {
		return w, err
	}
	if err = checkTeamWorkerVersion(w, command.Version); err != nil {
		return w, err
	}
	if w.Process != nil && (w.Process.Reclaimed || w.Process.State == "stopping") {
		return w, errManagementAction
	}
	if accepting {
		if err = p.checkTeamWorkerResume(ctx, tx, w); err != nil {
			return w, err
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE team_workers SET accepting=$2 WHERE id=$1`, w.ID, accepting); err != nil {
		return w, err
	}
	if !accepting {
		if err = withdrawTeamOffers(ctx, tx, `worker_id=$1`, w.ID); err != nil {
			return w, err
		}
	}
	if err = actor.audit("set_accepting", w, nil).record(ctx, tx, "succeeded", nil); err != nil {
		return w, err
	}
	w.Accepting = accepting
	w, err = p.teamWorkerView(ctx, tx, w, actor.supervisor == nil)
	if err != nil {
		return w, err
	}
	return w, tx.Commit()
}

func (p *Postgres) checkTeamWorkerResume(ctx context.Context, tx *sql.Tx, w teamWorker) error {
	if w.SupervisorID == nil {
		return errTeamWorker
	}
	var authorized bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM team_supervisors s JOIN team_supervisor_workspaces g ON s.id=g.supervisor_id
 WHERE s.id=$1 AND g.workspace_id=$2 AND s.enabled AND g.granted AND g.credential_hash IS NOT NULL)`, *w.SupervisorID, w.WorkspaceID).Scan(&authorized)
	if err != nil {
		return err
	}
	if !authorized {
		return errTeamWorker
	}
	view, err := p.teamWorkerView(ctx, tx, w, false)
	if err != nil {
		return err
	}
	if view.Connection != "online" {
		return errTeamWorker
	}
	if w.Origin.NodeID != nil {
		node, err := readNodeDispatchState(ctx, tx, *w.Origin.NodeID, false)
		if err != nil {
			return err
		}
		if !node.allows(w.WorkspaceID) {
			return errTeamNode
		}
	}
	return nil
}

type teamStopRequest struct {
	teamWorkerCommand
	RequestID string `json:"requestId"`
}

func (p *Postgres) stopTeamWorker(ctx context.Context, actor teamWorkerActor, request teamStopRequest) (teamWorker, error) {
	request.RequestID = strings.ToLower(request.RequestID)
	if !ValidID(request.RequestID) {
		return teamWorker{}, ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return teamWorker{}, err
	}
	defer tx.Rollback()
	w, err := p.lockControlledTeamWorker(ctx, tx, actor, request.teamWorkerCommand, "stop", true)
	if err != nil {
		return w, err
	}
	receipt := actor.request(w.WorkspaceID, "stop", request.RequestID)
	id, digest, err := receipt.lookup(ctx, tx, struct {
		Worker, Launch string
		Version        int
	}{w.ID, stringValue(w.Origin.LaunchID), request.Version})
	if err != nil {
		return w, err
	}
	if id == "" {
		if err = checkTeamWorkerVersion(w, request.Version); err != nil {
			return w, err
		}
		if w.Process == nil || w.Process.Reclaimed {
			return w, errManagementAction
		}
		busy, _, err := teamWorkerActivity(ctx, tx, w.ID)
		if err != nil {
			return w, err
		}
		if busy {
			return w, errManagementBusy
		}
		conn := p.nodeConnection(*w.Origin.NodeID)
		if w.launchSent && (!conn.online(time.Now()) || !slices.Contains(conn.TeamOperations, "stop")) {
			return w, errTeamNode
		}
		state, outcome := "stopping", "accepted"
		if !w.launchSent {
			state, outcome = "stopped", "succeeded"
		}
		if _, err = tx.ExecContext(ctx, `UPDATE team_workers SET accepting=false,process_state=$3,process_reason=NULL,
 process_reclaimed=NOT launch_sent,stop_request_id=COALESCE(stop_request_id,$4),
 stop_supervisor_id=CASE WHEN stop_request_id IS NULL THEN supervisor_id ELSE stop_supervisor_id END,
 stop_assignment_version=COALESCE(stop_assignment_version,assignment_version)
 WHERE id=$1 AND launch_id=$2 AND NOT process_reclaimed`, w.ID, *w.Origin.LaunchID, state, request.RequestID); err != nil {
			return w, err
		}
		if err = receipt.save(ctx, tx, digest, w.ID); err != nil {
			return w, err
		}
		if err = actor.audit("stop", w, &request.RequestID).record(ctx, tx, outcome, nil); err != nil {
			return w, err
		}
		w.Accepting, w.Process = false, &teamWorkerProcess{State: state, Reclaimed: !w.launchSent}
	}
	w, err = p.teamWorkerView(ctx, tx, w, actor.supervisor == nil)
	if err != nil {
		return w, err
	}
	return w, tx.Commit()
}
