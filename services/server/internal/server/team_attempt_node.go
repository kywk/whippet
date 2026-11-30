package server

import (
	"context"
	"database/sql"
	"errors"
)

// The caller holds the Run lock. A late normal result can neither establish
// a terminal state nor apply author or validation output after cancellation.
func finishManagedTeamCancellation(ctx context.Context, tx *sql.Tx, run, attempt, status string, incoming Result) (bool, error) {
	if status != "cancelling" && status != "cancelled" && status != "interrupted" {
		return false, nil
	}
	dispatch, err := readTeamDispatchAttempt(ctx, tx, run, attempt, "")
	if errors.Is(err, ErrNotFound) || err == nil && dispatch.NodeID == nil {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if status != "cancelling" {
		return true, nil
	}
	if incoming.Status != "cancelled" {
		entry := managementAudit{actorKind: "node", actorID: *dispatch.NodeID, action: "result", target: "worker",
			targetID: dispatch.WorkerID, workspace: &dispatch.WorkspaceID, team: dispatch.auditRefs()}
		return true, entry.record(ctx, tx, "denied", stringPointer(string(errTeamCancelRequested)))
	}
	if _, err = tx.ExecContext(ctx, `UPDATE runs SET status='cancelled',error='',finished_at=clock_timestamp(),
 acknowledged_at=COALESCE(acknowledged_at,now()),
 author_reported_status=CASE WHEN kind='author' THEN 'cancelled' ELSE author_reported_status END
 WHERE id=$1 AND attempt_id=$2`, run, attempt); err != nil {
		return true, err
	}
	return true, settleTeamAttempt(ctx, tx, dispatch, "node", *dispatch.NodeID, "result", nil)
}

type teamAttemptReconciliation struct {
	State     string `json:"state"`
	Reclaimed *bool  `json:"reclaimed"`
}

func (p *Postgres) reconcileManagedTeamAttempt(ctx context.Context, node, run, attempt string, r teamAttemptReconciliation) error {
	if r.State != "outcome_unknown" || r.Reclaimed == nil {
		return ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	dispatch, err := readTeamDispatchAttempt(ctx, tx, run, attempt, "")
	if errors.Is(err, ErrNotFound) || err == nil && stringValue(dispatch.NodeID) != node {
		return errTeamNodeForbidden
	}
	if err != nil {
		return err
	}
	status, err := lockAttempt(ctx, tx, node, run, attempt)
	if err != nil {
		return err
	}
	if !Terminal(status) {
		if _, err = tx.ExecContext(ctx, `UPDATE runs SET status='interrupted',error='outcome_unknown',
 finished_at=clock_timestamp(),acknowledged_at=COALESCE(acknowledged_at,now()) WHERE id=$1`, run); err != nil {
			return err
		}
		if err = settleTeamAttempt(ctx, tx, dispatch, "node", node, "team.attempt_reconciled", stringPointer("outcome_unknown")); err != nil {
			return err
		}
	}
	if *r.Reclaimed {
		if _, err = tx.ExecContext(ctx, `UPDATE runs SET slot_released=true WHERE id=$1 AND attempt_id=$2`, run, attempt); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (p *Postgres) sendCurrentTeamDispatch(ctx context.Context, s *Session, a Assignment, frame Envelope) (bool, error) {
	txCtx, cancelTx := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelTx()
	stopTickCancellation := context.AfterFunc(ctx, cancelTx)
	defer stopTickCancellation()
	tx, err := p.DB.BeginTx(txCtx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	// Match reservation lock order. A node token change and a Run cancellation
	// must each commit either before the corresponding check or after the send.
	allowed, err := nodeSessionAuthorized(ctx, tx, s, true)
	if err != nil {
		return false, err
	}
	if !allowed {
		return false, errTeamNodeForbidden
	}
	var expired bool
	err = tx.QueryRowContext(ctx, `SELECT d.created_at+r.timeout_ms*interval '1 millisecond'<=clock_timestamp()
 FROM runs r JOIN team_dispatches d ON d.attempt_id=r.attempt_id AND d.run_id=r.id AND d.node_id=r.manager_id
 WHERE r.id=$1 AND r.attempt_id=$2 AND r.manager_id=$3 AND r.status='dispatched' AND r.acknowledged_at IS NULL
 FOR UPDATE OF r`, a.ID, a.AttemptID, s.managerID).Scan(&expired)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if expired {
		d, err := readTeamDispatchAttempt(ctx, tx, a.ID, a.AttemptID, a.WorkspaceID)
		if err != nil {
			return false, err
		}
		request := NewID()
		entry := managementAudit{actorKind: "system", actorID: "server", action: "cancel", target: "worker", targetID: d.WorkerID,
			workspace: &d.WorkspaceID, requestID: &request, team: d.auditRefs()}
		if err = requestTeamCancellation(ctx, tx, d, entry); err != nil {
			return false, err
		}
		return false, tx.Commit()
	}
	// A tick deadline can abort lock acquisition. Once the bounded socket
	// write starts, both row locks must stay held until Send returns.
	stopTickCancellation()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err = s.peer.Send(frame); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

func (p *Postgres) teamAttemptCleanupReconciled(ctx context.Context, node string) (bool, error) {
	var done bool
	err := p.DB.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT FROM runs r JOIN team_dispatches d ON d.attempt_id=r.attempt_id
  WHERE d.node_id=$1 AND NOT r.slot_released AND d.reason='outcome_unknown')`, node).Scan(&done)
	return done, err
}
