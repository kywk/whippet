package corgi

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/core"
)

func recordTaskObservation(ctx context.Context, q core.Execer, run, agent, status, reason string) error {
	_, err := q.ExecContext(ctx, `UPDATE gateway_author_dispatches SET assigned_agent_id=NULLIF($2,''),
		last_gateway_status=$3,last_reason_code=CASE WHEN rejected_capability IS NULL THEN NULLIF($4,'') ELSE last_reason_code END,
		retry_after=NULL,checked_at=now() WHERE run_id=$1`, run, agent, status, reason)
	return err
}

func clearAssignmentPin(ctx context.Context, q core.Execer, run string) error {
	_, err := q.ExecContext(ctx, `UPDATE gateway_author_dispatches SET gateway_attempt_id=NULL,lease_version=NULL,node_id=NULL,
			assignment_model_id=NULL,author_snapshot=NULL,assigned_agent_id=NULL,remote_cancelling=false WHERE run_id=$1`, run)
	return err
}

func recordCancellationReceipt(ctx context.Context, q core.Execer, run, status, reason string) error {
	_, err := q.ExecContext(ctx, `UPDATE gateway_author_dispatches SET last_gateway_status=$2,
		last_reason_code=CASE WHEN rejected_capability IS NULL THEN NULLIF($3,'') ELSE last_reason_code END,retry_after=NULL,checked_at=now() WHERE run_id=$1 AND settled_at IS NULL`, run, status, reason)
	return err
}

func recordSubmissionReceipt(ctx context.Context, q core.Execer, run, task string) error {
	_, err := q.ExecContext(ctx, `UPDATE gateway_author_dispatches SET task_id=$2,
		last_gateway_status='queued',last_reason_code=NULL,retry_after=NULL,checked_at=now()
		WHERE run_id=$1 AND task_id IS NULL`, run, task)
	return err
}

func markSubmissionStarted(ctx context.Context, q core.Execer, run string) (sql.Result, error) {
	return q.ExecContext(ctx, `UPDATE gateway_author_dispatches g SET submit_started=true FROM runs r
			WHERE g.run_id=$1 AND r.id=g.run_id AND r.status='queued' AND g.settled_at IS NULL AND NOT g.submit_started`, run)
}

func recordDispatchFailure(ctx context.Context, q core.Execer, run, code string) error {
	_, err := q.ExecContext(ctx, `UPDATE gateway_author_dispatches SET last_reason_code=$2,retry_after=NULL
			WHERE run_id=$1 AND settled_at IS NULL`, run, code)
	return err
}
