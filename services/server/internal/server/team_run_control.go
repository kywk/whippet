package server

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/lib/pq"
)

const (
	errTeamCancelRequested managementError = "cancel_requested"
	errTeamStaleAttempt    managementError = "stale_attempt"
)

type teamCancelRequest struct {
	teamWorkerCommand
	RequestID string `json:"requestId"`
	RunID     string `json:"runId"`
	AttemptID string `json:"attemptId"`
}

type teamDispatchAttempt struct {
	teamAttempt
	id, runID string
}

func (d teamDispatchAttempt) auditRefs() teamAuditRefs {
	return teamAuditRefs{&d.SupervisorID, &d.WorkerID, &d.runID, &d.AttemptID, &d.AssignmentVersion}
}

func readTeamDispatchAttempt(ctx context.Context, q queryDB, run, attempt, workspace string) (teamDispatchAttempt, error) {
	var d teamDispatchAttempt
	err := q.QueryRowContext(ctx, `SELECT id,run_id,supervisor_id,worker_id,workspace_id,assignment_version,attempt_id,node_id,lease_id
 FROM team_dispatches WHERE run_id=$1 AND attempt_id=$2 AND ($3='' OR workspace_id=NULLIF($3,'')::uuid)`, run, attempt, workspace).
		Scan(&d.id, &d.runID, &d.SupervisorID, &d.WorkerID, &d.WorkspaceID, &d.AssignmentVersion, &d.AttemptID, &d.NodeID, &d.LeaseID)
	return d, dbError(err)
}

func (actor teamWorkerActor) request(workspace, action, id string) teamRequest {
	if actor.supervisor != nil {
		return teamRequest{"supervisor", actor.supervisor.SupervisorID, workspace, "team_" + action, id}
	}
	return adminTeamRequest(actor.admin, workspace, action, id)
}

func (p *Postgres) cancelTeamWorkerAttempt(ctx context.Context, actor teamWorkerActor, request teamCancelRequest) (teamRunReply, error) {
	request.RequestID = strings.ToLower(request.RequestID)
	request.RunID, request.AttemptID = strings.ToLower(request.RunID), strings.ToLower(request.AttemptID)
	if !ValidID(request.RequestID) || !ValidID(request.RunID) || !ValidID(request.AttemptID) {
		return teamRunReply{}, ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return teamRunReply{}, err
	}
	defer tx.Rollback()
	w, err := p.lockControlledTeamWorker(ctx, tx, actor, request.teamWorkerCommand, "cancel", false)
	if err != nil {
		return teamRunReply{}, err
	}
	receipt := actor.request(w.WorkspaceID, "cancel", request.RequestID)
	id, digest, err := receipt.lookup(ctx, tx, struct {
		Worker, Run, Attempt string
		Version              int
	}{w.ID, request.RunID, request.AttemptID, request.Version})
	if err != nil {
		return teamRunReply{}, err
	}
	if id == "" {
		if err = checkTeamWorkerVersion(w, request.Version); err != nil {
			return teamRunReply{}, err
		}
		dispatch, err := readTeamDispatchAttempt(ctx, tx, request.RunID, request.AttemptID, w.WorkspaceID)
		if err != nil {
			return teamRunReply{}, err
		}
		if dispatch.WorkerID != w.ID {
			return teamRunReply{}, ErrNotFound
		}
		entry := actor.audit("cancel", w, &request.RequestID)
		entry.team = dispatch.auditRefs()
		if err = requestTeamCancellation(ctx, tx, dispatch, entry); err != nil {
			return teamRunReply{}, err
		}
		id = dispatch.id
		if err = receipt.save(ctx, tx, digest, id); err != nil {
			return teamRunReply{}, err
		}
	}
	reply, err := readTeamDispatchReply(ctx, tx, id)
	if err != nil {
		return reply, err
	}
	return reply, tx.Commit()
}

func requestTeamCancellation(ctx context.Context, tx *sql.Tx, d teamDispatchAttempt, entry managementAudit) error {
	// External submit, lease expiry and cancellation all serialize claim -> Run.
	if d.LeaseID != nil {
		var lease string
		if err := tx.QueryRowContext(ctx, `SELECT lease_id FROM external_author_claims WHERE run_id=$1 AND attempt_id=$2 AND lease_id=$3 FOR UPDATE`,
			d.runID, d.AttemptID, *d.LeaseID).Scan(&lease); err != nil {
			return dbError(err)
		}
	}
	var status string
	if err := tx.QueryRowContext(ctx, `SELECT status FROM runs WHERE id=$1 AND attempt_id=$2 FOR UPDATE`, d.runID, d.AttemptID).Scan(&status); err != nil {
		return dbError(err)
	}
	if Terminal(status) {
		return entry.record(ctx, tx, "succeeded", nil)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE team_dispatches SET cancel_request_id=$2,cancel_requested_at=clock_timestamp()
 WHERE id=$1 AND cancel_request_id IS NULL`, d.id, entry.requestID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE runs SET status='cancelling' WHERE id=$1 AND status<>'cancelling'`, d.runID); err != nil {
		return err
	}
	if d.LeaseID != nil {
		if err := closeTeamClaimBrowser(ctx, tx, d.runID); err != nil {
			return err
		}
	}
	return entry.record(ctx, tx, "accepted", nil)
}

func closeTeamClaimBrowser(ctx context.Context, tx *sql.Tx, run string) error {
	_, err := tx.ExecContext(ctx, `UPDATE agent_browser_leases SET state='closing'
 WHERE author_run_id=$1 AND NOT reclaimed AND state IN ('opening','ready')`, run)
	return err
}

func requestWorkspaceTeamCancellations(ctx context.Context, tx *sql.Tx, workspace string, runIDs pq.StringArray) error {
	rows, err := tx.QueryContext(ctx, `SELECT d.run_id,d.attempt_id FROM team_dispatches d JOIN runs r ON r.id=d.run_id AND r.attempt_id=d.attempt_id
 WHERE d.workspace_id=$1 AND ($2::uuid[] IS NULL OR d.run_id=ANY($2)) AND d.state='active' AND d.cancel_request_id IS NULL
 AND r.status IN ('dispatched','running','collecting','cancelling') ORDER BY d.run_id`, workspace, runIDs)
	if err != nil {
		return err
	}
	type key struct{ run, attempt string }
	var targets []key
	for rows.Next() {
		var k key
		if err = rows.Scan(&k.run, &k.attempt); err != nil {
			rows.Close()
			return err
		}
		targets = append(targets, k)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	rows.Close()
	for _, target := range targets {
		dispatch, err := readTeamDispatchAttempt(ctx, tx, target.run, target.attempt, workspace)
		if err != nil {
			return err
		}
		request := NewID()
		entry := platformAudit(actorFromContext(ctx), "cancel", "worker", dispatch.WorkerID, &workspace)
		entry.requestID, entry.team = &request, dispatch.auditRefs()
		if err = requestTeamCancellation(ctx, tx, dispatch, entry); err != nil {
			return err
		}
	}
	return nil
}

func (p *Postgres) cancelTeamRunInTx(ctx context.Context, tx *sql.Tx, run, workspace string) (Run, error) {
	// A dispatch racing this update either loses its queued Run or commits the
	// original attempt before cancellation acquires its claim and Run locks.
	_, err := tx.ExecContext(ctx, `UPDATE runs SET status='cancelled',finished_at=now()
 WHERE id=$1 AND status='queued' AND attempt_id IS NULL`, run)
	if err != nil {
		return Run{}, err
	}
	var attempt *string
	if err = tx.QueryRowContext(ctx, `SELECT attempt_id FROM runs WHERE id=$1`, run).Scan(&attempt); err != nil {
		return Run{}, dbError(err)
	}
	if attempt != nil {
		dispatch, err := readTeamDispatchAttempt(ctx, tx, run, *attempt, workspace)
		if err != nil {
			return Run{}, err
		}
		requestID := NewID()
		entry := platformAudit(actorFromContext(ctx), "cancel", "worker", dispatch.WorkerID, &workspace)
		entry.requestID, entry.team = &requestID, dispatch.auditRefs()
		if err = requestTeamCancellation(ctx, tx, dispatch, entry); err != nil {
			return Run{}, err
		}
	} else if err = withdrawTeamOffers(ctx, tx, `run_id=$1`, run); err != nil {
		return Run{}, err
	}
	return scanRun(tx.QueryRowContext(ctx, `SELECT `+runColumns+` FROM runs r WHERE r.id=$1`, run))
}

func settleTeamAttempt(ctx context.Context, tx *sql.Tx, d teamDispatchAttempt, actorKind, actorID, action string, reason *string) error {
	var request *string
	err := tx.QueryRowContext(ctx, `UPDATE team_dispatches SET reason=$2,
 cancel_resolved_at=CASE WHEN cancel_request_id IS NOT NULL THEN COALESCE(cancel_resolved_at,clock_timestamp()) END
 WHERE id=$1 RETURNING cancel_request_id`, d.id, reason).Scan(&request)
	if err != nil {
		return dbError(err)
	}
	entry := managementAudit{actorKind: actorKind, actorID: actorID, action: action, target: "worker", targetID: d.WorkerID,
		workspace: &d.WorkspaceID, requestID: request, team: d.auditRefs()}
	return entry.record(ctx, tx, "succeeded", reason)
}

func lookupTeamExternalAttempt(ctx context.Context, tx *sql.Tx, c externalClaim) (teamDispatchAttempt, error) {
	d, err := readTeamDispatchAttempt(ctx, tx, c.RunID, c.AttemptID, c.WorkspaceID)
	if err == nil && (d.LeaseID == nil || *d.LeaseID != c.LeaseID || d.WorkerID != stringValue(c.TeamWorkerID)) {
		return d, ErrNotFound
	}
	return d, err
}

func finishTeamExternalAttempt(ctx context.Context, tx *sql.Tx, c externalClaim, confirmed bool, claimState, actorKind, actorID, action string) error {
	d, err := lookupTeamExternalAttempt(ctx, tx, c)
	if err != nil {
		return err
	}
	status, reason := "cancelled", (*string)(nil)
	if !confirmed {
		status, reason = "interrupted", stringPointer("outcome_unknown")
	}
	result, err := tx.ExecContext(ctx, `UPDATE runs SET status=$3,error=COALESCE($4,''),finished_at=now()
 WHERE id=$1 AND attempt_id=$2 AND status IN ('running','cancelling')`, c.RunID, c.AttemptID, status, reason)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE external_author_claims SET state=$2 WHERE run_id=$1 AND state='active'`, c.RunID, claimState); err != nil {
		return err
	}
	if err = closeTeamClaimBrowser(ctx, tx, c.RunID); err != nil {
		return err
	}
	if count == 0 {
		return nil
	}
	return settleTeamAttempt(ctx, tx, d, actorKind, actorID, action, reason)
}

func isTeamAttemptError(err error) bool {
	return errors.Is(err, errTeamCancelRequested) || errors.Is(err, errTeamStaleAttempt) || errors.Is(err, ErrNotFound)
}
