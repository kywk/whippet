package corgi

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
)

// accepted records the task Corgi returned and, when it is already terminal,
// collects it.
func (d *Dispatcher) accepted(ctx context.Context, a attemptRow, task *RemoteTask) (AttemptView, error) {
	phase, ok := A2APhase(task.State)
	if !ok {
		phase = PhaseAccepted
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
	p := &cur.P
	if p.TaskID != "" && p.TaskID != task.ID {
		return cur.view(), errPrincipal
	}
	if p.CancelIntent == "" && p.Phase.Terminal() && phase != p.Phase && phase != PhaseCancelled {
		return cur.view(), nil
	}
	first := p.TaskID == ""
	p.HTTPStatus, p.TraceID, p.Gap = 0, "", ""
	p.CancelAccepted = p.CancelAccepted || task.CancelAccepted
	p.CancelLookup = false
	if task.Executor.Verified && p.CancelIntent == "" && phase == PhaseCompleted {
		p.Executor = task.Executor
	}
	// contextId is historical audit data. Only taskId identifies the task.
	p.TaskID, p.A2AState, p.Phase, p.RetryAt = task.ID, task.State, phase, nil
	p.RetryStep = 0
	if d.scheduler != nil && !phase.Terminal() && p.CancelIntent == "" {
		delay := time.Second
		if !first {
			delay = 2 * time.Second
		}
		at := d.now().Add(delay)
		p.RetryAt = &at
	}
	if phase == PhaseCancelled && p.CancelIntent == "" {
		p.CancelIntent = "corgi_cancelled"
	}
	if p.CancelIntent != "" {
		reason := "corgi_cancel_requested"
		if p.CancelAccepted {
			reason = "corgi_stop_pending"
		}
		var check StopCheck
		if phase == PhaseCancelled && !first && !task.CancelAccepted {
			check, reason = checkStop(task.snapshot, *p)
		} else if phase.Terminal() && phase != PhaseCancelled {
			reason = "corgi_stop_conflict"
		}
		if err = d.holdStop(ctx, tx, &cur, reason, check); err != nil {
			return AttemptView{}, err
		}
		if (!p.CancelAccepted && !phase.Terminal()) || (phase == PhaseCancelled && (first || task.CancelAccepted)) {
			p.RetryAt = nil
		}
	} else if task.keysUnavailable {
		p.scheduleRetry(d.now(), cur.Deadline, ReasonKeysUnavailable, 0)
	} else {
		p.Reason = ""
	}
	state := "running"
	if p.CancelIntent != "" {
		state = "cancelling"
	}
	if _, err = tx.ExecContext(ctx, `UPDATE dispatch_attempts SET state=$2 WHERE attempt_id=$1`, cur.ID, state); err != nil {
		return AttemptView{}, err
	}
	if first {
		if _, err = tx.ExecContext(ctx, `UPDATE agent_dispatches SET transport_state='sent',remote=remote||jsonb_build_object('corgi',jsonb_build_object('taskId',$2::text,'contextId',$3::text,'messageId',$4::text,'projectId',$5::text)) WHERE run_id=$1`,
			cur.RunID, p.TaskID, p.ContextID, p.MessageID, p.ProjectID); err != nil {
			return AttemptView{}, err
		}
	}
	if err = saveProgress(ctx, tx, cur.ID, *p); err != nil {
		return AttemptView{}, err
	}
	if first {
		if err = recordAudit(ctx, tx, cur.Workspace, "corgi.task_accepted", cur.ID, map[string]any{"runId": cur.RunID, "taskId": p.TaskID, "contextId": p.ContextID, "phase": string(phase)}); err != nil {
			return AttemptView{}, err
		}
	}
	if err = d.commitClaim(ctx, tx); err != nil {
		return AttemptView{}, err
	}
	cur.State = state
	if !phase.Terminal() || p.CancelIntent != "" {
		if first && d.scheduler != nil && p.CancelIntent == "" && !task.keysUnavailable {
			d.scheduler.watch(cur)
		}
		return cur.view(), nil
	}
	return d.collect(ctx, cur, task.Output)
}

// Query resumes a known task without invoking the alias again.
func (d *Dispatcher) Query(ctx context.Context, runID string) (AttemptView, error) {
	a, err := d.latest(ctx, d.DB, runID, false)
	if err != nil {
		return AttemptView{RunID: runID}, err
	}
	if a.P.TaskID == "" {
		return d.observe(ctx, a)
	}
	if a.State == "closed" || a.State == "collecting" || a.P.Phase == PhaseReconciling && a.P.TaskID != "" {
		return a.view(), nil
	}
	return d.advance(ctx, a.ID)
}

func (d *Dispatcher) observe(ctx context.Context, a attemptRow) (AttemptView, error) {
	p := a.P
	if p.TaskID == "" {
		v := a.view()
		if p.Exposed {
			v.Blocked = &BlockedError{Gap: GapG1, Reason: ReasonTaskQueryBlocked}
		}
		return v, nil
	}
	cancel := p.CancelIntent != "" && !p.CancelAccepted && !p.CancelLookup && !p.Phase.Terminal()
	lease, err := d.Runtime.Acquire(ctx, a.Workspace, p)
	if err == nil {
		// Crash after POST and loss of its reply both require a GET on takeover.
		if cancel {
			if _, err = d.update(ctx, a.ID, func(q *Progress) { q.CancelLookup = true; q.Reason = "corgi_cancel_requested" }); err != nil {
				return a.view(), err
			}
		}
		if err = d.claim.check(ctx, d.DB); err != nil {
			return a.view(), err
		}
		task, e := lease.Snapshot(ctx, p, cancel)
		if e == nil {
			task.CancelAccepted = cancel
			return d.accepted(ctx, a, task)
		}
		err = e
	}
	f := classifySend(err)
	if errors.Is(err, errPrincipal) {
		f.Kind, f.Reason = sendRejected, ReasonPrincipal
	}
	return d.update(ctx, a.ID, func(q *Progress) {
		if q.CancelIntent != "" {
			q.CancelLookup = true
			q.HTTPStatus = f.HTTPStatus
			q.Reason = "corgi_stop_query_failed"
			if cancel {
				q.Reason = "corgi_cancel_unknown"
			}
			if errors.Is(err, errPrincipal) {
				q.Reason = "corgi_stop_mismatch"
			}
			at := d.now().Add(max(30*time.Second, f.RetryAfter))
			q.RetryAt = &at
			return
		}
		if q.Phase.Terminal() {
			return
		}
		if errors.Is(err, errReceiptKeys) {
			q.TraceID, q.HTTPStatus = "", 0
			q.scheduleRetry(d.now(), a.Deadline, ReasonKeysUnavailable, 0)
			return
		}
		q.Reason, q.TraceID, q.HTTPStatus = f.Reason, f.TraceID, f.HTTPStatus
		if f.Kind == sendRejected {
			q.Phase = PhaseReconciling
			return
		}
		at := d.now().Add(max(time.Second, f.RetryAfter))
		q.RetryAt = &at
	})
}

// Cancel persists intent before contacting the Gateway.
func (d *Dispatcher) Cancel(ctx context.Context, runID, reason string) (AttemptView, error) {
	if reason == "" {
		reason = "cancelled"
	}
	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return AttemptView{}, err
	}
	defer tx.Rollback()
	var run string
	if err = tx.QueryRowContext(ctx, `SELECT r.status FROM runs r JOIN agent_dispatches d ON d.run_id=r.id AND d.source_kind='corgi' WHERE r.id=$1 FOR UPDATE OF r`, runID).Scan(&run); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return AttemptView{RunID: runID}, core.ErrNotFound
		}
		return AttemptView{}, err
	}
	a, err := d.latest(ctx, tx, runID, true)
	if errors.Is(err, core.ErrNotFound) {
		if _, err = tx.ExecContext(ctx, `UPDATE runs SET status='cancelled',finished_at=now(),cancellation_reason=$2 WHERE id=$1 AND status='queued'`, runID, reason); err != nil {
			return AttemptView{}, err
		}
		return AttemptView{RunID: runID, State: "closed", Outcome: "cancelled"}, tx.Commit()
	}
	if err != nil {
		return AttemptView{}, err
	}
	if a.State == "closed" || a.P.CancelIntent != "" {
		return a.view(), nil
	}
	a.P.CancelIntent = reason
	if a.P.Phase == PhaseReconciling && a.P.TaskID != "" {
		a.P.Phase = PhaseAccepted
	}
	if !a.P.Exposed {
		a.P.Phase = PhaseCancelled
		if err = saveProgress(ctx, tx, a.ID, a.P); err != nil {
			return AttemptView{}, err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE dispatch_attempts SET state='closed',outcome='cancelled',closed_at=now(),corgi_version=corgi_version+1,corgi_owner=NULL WHERE attempt_id=$1`, a.ID); err != nil {
			return AttemptView{}, err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE runs SET status='cancelled',finished_at=now(),cancellation_reason=$2 WHERE id=$1 AND status IN ('running','cancelling','collecting')`, runID, reason); err != nil {
			return AttemptView{}, err
		}
		if err = recordAudit(ctx, tx, a.Workspace, "corgi.attempt_cancelled", a.ID, map[string]any{"runId": runID, "sent": false}); err != nil {
			return AttemptView{}, err
		}
		if err = NotifyRun(ctx, tx, runID); err != nil {
			return AttemptView{}, err
		}
		a.State, a.Outcome = "closed", "cancelled"
		return a.view(), tx.Commit()
	}
	if err = saveProgress(ctx, tx, a.ID, a.P); err != nil {
		return AttemptView{}, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE dispatch_attempts SET state='cancelling',corgi_due=clock_timestamp(),
 corgi_version=corgi_version+CASE WHEN remote_task_id IS NULL THEN 0 ELSE 1 END,
 lease_expires_at=CASE WHEN remote_task_id IS NULL THEN lease_expires_at ELSE clock_timestamp() END,
 cancel_reason=COALESCE(cancel_reason,$2) WHERE attempt_id=$1`, a.ID, reason); err != nil {
		return AttemptView{}, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE runs SET status='cancelling',error='corgi_cancel_requested',activity_xid=pg_current_xact_id(),cancellation_reason=COALESCE(cancellation_reason,$2) WHERE id=$1 AND status IN ('running','collecting','cancelling')`, runID, reason); err != nil {
		return AttemptView{}, err
	}
	if err = recordAudit(ctx, tx, a.Workspace, "corgi.cancel_requested", a.ID, map[string]any{"runId": runID, "taskId": a.P.TaskID}); err != nil {
		return AttemptView{}, err
	}
	if err = tx.Commit(); err != nil {
		return AttemptView{}, err
	}
	a.State = "cancelling"
	return d.advance(ctx, a.ID)
}
