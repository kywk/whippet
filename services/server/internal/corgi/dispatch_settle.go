package corgi

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/whippet/whippet/services/server/internal/core"
)

// settle closes the attempt once. update edits the progress record under the
// row lock; a cancel intent turns any non-success end into outcome cancelled.
func (d *Dispatcher) settle(ctx context.Context, attemptID string, outcome, why string, update func(*Progress)) (AttemptView, error) {
	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return AttemptView{}, err
	}
	defer tx.Rollback()
	a, err := d.lockClaim(ctx, tx, attemptID)
	if err != nil {
		return AttemptView{}, err
	}
	if a.State == "closed" {
		return a.view(), nil
	}
	if update != nil {
		update(&a.P)
	}
	if a.P.Exposed && (a.P.CancelIntent != "" || outcome == "cancelled" || outcome == "timed_out") {
		a.P.CancelIntent = firstNonEmpty(a.P.CancelIntent, why)
		if err = d.holdStop(ctx, tx, &a, "corgi_stop_conflict", StopCheck{}); err != nil {
			return AttemptView{}, err
		}
		if err = saveProgress(ctx, tx, a.ID, a.P); err != nil {
			return AttemptView{}, err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE dispatch_attempts SET state='cancelling' WHERE attempt_id=$1`, a.ID); err != nil {
			return AttemptView{}, err
		}
		a.State = "cancelling"
		return a.view(), d.commitClaim(ctx, tx)
	}
	if a.P.CancelIntent != "" {
		outcome = "cancelled"
		if a.P.CancelIntent == ReasonTimedOut {
			outcome, why = "timed_out", ReasonTimedOut
		}
		if !a.P.Phase.Terminal() {
			a.P.Phase = PhaseCancelled
		}
	}
	if err = saveProgress(ctx, tx, a.ID, a.P); err != nil {
		return AttemptView{}, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE dispatch_attempts SET state='closed',outcome=$2,closed_at=now() WHERE attempt_id=$1`, a.ID, outcome); err != nil {
		return AttemptView{}, err
	}
	switch outcome {
	case "cancelled":
		_, err = tx.ExecContext(ctx, `UPDATE runs SET status='cancelled',finished_at=now() WHERE id=$1 AND status IN ('running','cancelling','collecting')`, a.RunID)
	case "timed_out":
		_, err = tx.ExecContext(ctx, `UPDATE runs SET status='timed_out',finished_at=now(),error=$2 WHERE id=$1 AND status IN ('running','cancelling','collecting')`, a.RunID, why)
	default:
		err = failRun(ctx, tx, a.RunID, why)
	}
	if err != nil {
		return AttemptView{}, err
	}
	if err = recordAudit(ctx, tx, a.Workspace, "corgi.attempt_closed", a.ID, map[string]any{"runId": a.RunID, "outcome": outcome, "reason": a.P.Reason, "traceId": a.P.TraceID, "taskId": a.P.TaskID}); err != nil {
		return AttemptView{}, err
	}
	if err = d.commitClaim(ctx, tx); err != nil {
		return AttemptView{}, err
	}
	a.State, a.Outcome = "closed", outcome
	return a.view(), nil
}

// collect settles a terminal task. A completed output goes to the applier in the
// same transaction as the attempt close; a cancel intent wins over any result.
func (d *Dispatcher) collect(ctx context.Context, a attemptRow, output any) (AttemptView, error) {
	if a.P.CancelIntent != "" {
		return d.settle(ctx, a.ID, "cancelled", a.P.CancelIntent, nil)
	}
	switch a.P.Phase {
	case PhaseCompleted:
		if !a.P.Executor.Verified {
			return d.settle(ctx, a.ID, "failed", "receipt_invalid", func(p *Progress) { p.Phase, p.Reason = PhaseFailed, "receipt_invalid" })
		}
	case PhaseCancelled:
		return d.settle(ctx, a.ID, "cancelled", "corgi_cancelled", nil)
	default:
		return d.settle(ctx, a.ID, "failed", "corgi_"+string(a.P.Phase), nil)
	}
	candidate, err := candidateOf(a.Role, output)
	if err != nil {
		return d.settle(ctx, a.ID, "failed", ReasonOutputInvalid, func(p *Progress) { p.Phase, p.Reason = PhaseFailed, ReasonOutputInvalid })
	}
	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return AttemptView{}, err
	}
	defer tx.Rollback()
	cur, err := d.lockClaim(ctx, tx, a.ID)
	if err != nil {
		return AttemptView{}, err
	}
	if cur.State == "closed" {
		return cur.view(), nil
	}
	var overdue, stopped bool
	if err = tx.QueryRowContext(ctx, `SELECT a.deadline_at<=clock_timestamp(),r.cancel_requested OR r.status<>'running'
 FROM runs r JOIN dispatch_attempts a ON a.run_id=r.id WHERE a.attempt_id=$1 FOR UPDATE OF r`, a.ID).Scan(&overdue, &stopped); err != nil {
		return AttemptView{}, err
	}
	if overdue || stopped {
		tx.Rollback()
		if stopped {
			return d.settle(ctx, a.ID, "cancelled", "run_cancelled", nil)
		}
		return d.settle(ctx, a.ID, "timed_out", ReasonTimedOut, nil)
	}
	why, err := d.authority(ctx, tx, cur.Workspace, cur.Role, cur.P.SourceID, &cur.P)
	if err != nil {
		return AttemptView{}, err
	}
	if why != nil || cur.P.CancelIntent != "" {
		tx.Rollback()
		reason := cur.P.CancelIntent
		if why != nil {
			reason = why.reason
		}
		return d.settle(ctx, cur.ID, "failed", reason, func(p *Progress) { p.Reason = reason })
	}
	if d.Applier == nil {
		// No consumer wired: keep the output with the attempt, do not claim success.
		if _, err = tx.ExecContext(ctx, `UPDATE dispatch_attempts SET result=$2::jsonb,state='collecting' WHERE attempt_id=$1`, cur.ID, core.JSONText(map[string]any{"output": candidate})); err != nil {
			return AttemptView{}, err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE runs SET status='collecting' WHERE id=$1 AND status='running'`, cur.RunID); err != nil {
			return AttemptView{}, err
		}
		if err = d.commitClaim(ctx, tx); err != nil {
			return AttemptView{}, err
		}
		cur.State = "collecting"
		return cur.view(), nil
	}
	if err = d.Applier.Apply(ctx, tx, cur.ref(), candidate); err != nil {
		tx.Rollback()
		return d.settle(ctx, a.ID, "failed", ReasonOutputInvalid, func(p *Progress) { p.Phase, p.Reason = PhaseFailed, ReasonOutputInvalid })
	}
	var run string
	if err = tx.QueryRowContext(ctx, `SELECT status FROM runs WHERE id=$1`, cur.RunID).Scan(&run); err != nil {
		return AttemptView{}, err
	}
	outcome := "succeeded"
	switch run {
	case "succeeded", "running", "collecting":
	case "cancelled", "cancelling":
		outcome = "cancelled"
	case "timed_out":
		outcome = "timed_out"
	default:
		outcome = "failed"
	}
	if _, err = tx.ExecContext(ctx, `UPDATE dispatch_attempts SET state='closed',outcome=$2,closed_at=now(),submit_id=$3,result=$4::jsonb WHERE attempt_id=$1`,
		cur.ID, outcome, cur.P.MessageID, core.JSONText(map[string]any{"taskId": cur.P.TaskID, "state": run})); err != nil {
		return AttemptView{}, err
	}
	if err = recordAudit(ctx, tx, cur.Workspace, "corgi.attempt_closed", cur.ID, map[string]any{"runId": cur.RunID, "outcome": outcome, "taskId": cur.P.TaskID}); err != nil {
		return AttemptView{}, err
	}
	if err = d.commitClaim(ctx, tx); err != nil {
		return AttemptView{}, err
	}
	cur.State, cur.Outcome = "closed", outcome
	return cur.view(), nil
}

// candidateOf extracts the single object an alias returns:
// {"proposal": {...}} (workspace-setup) or {"candidate": {...}} (qa-author).
func candidateOf(role string, output any) (json.RawMessage, error) {
	m, ok := output.(map[string]any)
	key := "candidate"
	if role == "workspace-setup" {
		key = "proposal"
	} else if role != "qa-author" {
		return nil, errors.New("unknown author role")
	}
	v, valid := m[key].(map[string]any)
	if !ok || len(m) != 1 || !valid || v == nil {
		return nil, errors.New("invalid role output")
	}
	return json.Marshal(v)
}
