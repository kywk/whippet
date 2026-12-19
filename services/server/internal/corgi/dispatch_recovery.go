package corgi

import (
	"context"
	"errors"
)

// ResumeStale replays sends that no process is working on. Only attempts that
// never got a taskId qualify, and each is claimed with a heartbeat so two
// processes do not both replay it.
func (d *Dispatcher) ResumeStale(ctx context.Context) error {
	rows, err := d.DB.QueryContext(ctx, attemptSelect+`WHERE a.state IN ('leased','reconciling') AND a.remote_task_id IS NULL
 AND a.progress#>>'{corgi,phase}' IN ('prepared','sending','retry_wait','unknown_result')
 AND (a.last_heartbeat_at IS NULL OR a.last_heartbeat_at < now() - make_interval(secs => $1))
 AND (a.progress#>>'{corgi,cancelIntent}') IS NULL LIMIT 10`, d.resumeAfter().Seconds())
	if err != nil {
		return err
	}
	var todo []attemptRow
	for rows.Next() {
		a, err := scanAttemptRow(rows)
		if err != nil {
			rows.Close()
			return err
		}
		todo = append(todo, a)
	}
	rows.Close()
	var errs []error
	for _, a := range todo {
		if a.P.RetryAt != nil && d.now().Before(*a.P.RetryAt) {
			continue
		}
		res, err := d.DB.ExecContext(ctx, `UPDATE dispatch_attempts SET last_heartbeat_at=now() WHERE attempt_id=$1 AND remote_task_id IS NULL AND state='leased' AND (last_heartbeat_at IS NULL OR last_heartbeat_at < now() - make_interval(secs => $2))`,
			a.ID, d.resumeAfter().Seconds())
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if n, _ := res.RowsAffected(); n != 1 {
			continue
		}
		if a.P.Exposed {
			_, err = d.settleUnknown(ctx, a, firstNonEmpty(a.P.Reason, "unknown_result"), GapG1, a.P.HTTPStatus, a.P.TraceID)
		} else {
			_, err = d.send(ctx, a)
		}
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
