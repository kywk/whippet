package corgi

import (
	"context"
	"errors"
	"time"
)

// ResumeStale only sends if the locked record proves no request was accepted.
func (d *Dispatcher) ResumeStale(ctx context.Context) error {
	ids, err := d.ids(ctx, `SELECT attempt_id FROM dispatch_attempts
 WHERE corgi_operation_key IS NOT NULL AND state IN ('leased','cancelling') AND remote_task_id IS NULL
 AND progress#>>'{corgi,phase}' IN ('prepared','sending','retry_wait','unknown_result')
 AND lease_expires_at<=now() AND corgi_due<=now() ORDER BY corgi_due LIMIT 10`)
	if err != nil {
		return err
	}
	var errs []error
	for _, id := range ids {
		_, err = d.advance(ctx, id)
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// A lost reply and a takeover after markSending are indistinguishable.
// Reacquire the frozen child and alias. Never turn a lookup failure into a send.
func (d *Dispatcher) recoverSend(ctx context.Context, a attemptRow, expired bool) (AttemptView, error) {
	p := a.P
	manual := func() (AttemptView, error) {
		return d.settleUnknown(ctx, a, firstNonEmpty(p.Reason, "unknown_result"), GapG1, p.HTTPStatus, p.TraceID)
	}
	if expired || p.MessageID == "" {
		return manual()
	}
	call, cancel := context.WithDeadline(ctx, a.Deadline)
	defer cancel()
	lease, err := d.Runtime.Acquire(call, a.Workspace, p)
	if err == nil {
		recovery, ok := lease.(RecoveryLease)
		if !ok {
			return manual()
		}
		task, err := recovery.GetTaskByMessageID(call, p.MessageID)
		if err == nil && task != nil {
			return d.accepted(ctx, a, task)
		}
	}
	// Unknown includes deleted tasks. Retain the claim on capacity until
	// a task is found or the deadline requires manual reconciliation.
	return d.update(ctx, a.ID, func(q *Progress) {
		at := d.now().Add(5 * time.Second)
		if at.After(a.Deadline) {
			at = a.Deadline
		}
		q.Phase, q.Exposed, q.RetryAt = PhaseUnknown, true, &at
		q.Reason = firstNonEmpty(q.Reason, "unknown_result")
	})
}

// settleUnknown records a send whose outcome cannot be established. The attempt
// stays open for reconciliation. Only a positive lookup establishes acceptance.
func (d *Dispatcher) settleUnknown(ctx context.Context, a attemptRow, reason, gap string, status int, trace string) (AttemptView, error) {
	return d.update(ctx, a.ID, func(p *Progress) {
		p.Phase, p.Reason, p.Gap, p.HTTPStatus, p.TraceID, p.Exposed = PhaseUnknown, reason, gap, status, trace, true
		if gap != "" {
			p.Phase = PhaseReconciling
		}
	})
}
