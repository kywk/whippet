package corgi

import (
	"context"
	"errors"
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

// settleUnknown records a send whose outcome cannot be established. The attempt
// stays open for reconciliation. A message ID alone cannot identify a task.
func (d *Dispatcher) settleUnknown(ctx context.Context, a attemptRow, reason, gap string, status int, trace string) (AttemptView, error) {
	return d.update(ctx, a.ID, func(p *Progress) {
		p.Phase, p.Reason, p.Gap, p.HTTPStatus, p.TraceID, p.Exposed = PhaseUnknown, reason, gap, status, trace, true
		if gap != "" {
			p.Phase = PhaseReconciling
		}
	})
}
