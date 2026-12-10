package corgi

import (
	"context"
	"github.com/whippet/whippet/services/server/internal/core"
)

func rejectGatewayAuthor(ctx context.Context, q core.Execer, run, reason string) error {
	_, err := q.ExecContext(ctx, `UPDATE runs SET status='cancelling',error=$2
		WHERE id=$1 AND status IN ('queued','dispatched','running','collecting')`, run, reason)
	return err
}

func loadAuthorPayload(ctx context.Context, q core.QueryDB, run string) (string, error) {
	var v string
	err := q.QueryRowContext(ctx, `SELECT COALESCE(author_payload::text,'') FROM runs WHERE id=$1`, run).Scan(&v)
	return v, err
}

func pinAssignment(ctx context.Context, q core.Execer, run, attempt string, version int64, node, model string, snapshot any, agent string) error {
	_, err := q.ExecContext(ctx, `UPDATE gateway_author_dispatches SET gateway_attempt_id=$2,lease_version=$3,node_id=$4,
			assignment_model_id=NULLIF($5,''),author_snapshot=$6,assigned_agent_id=COALESCE(NULLIF($7,''),assigned_agent_id)
			WHERE run_id=$1`, run, attempt, version, node, model, snapshot, agent)
	return err
}

func recordRejectionReason(ctx context.Context, q core.Execer, run, reason string) error {
	_, err := q.ExecContext(ctx, `UPDATE gateway_author_dispatches SET last_reason_code=$2 WHERE run_id=$1`, run, reason)
	return err
}
