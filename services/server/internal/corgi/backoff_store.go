package corgi

import (
	"context"
	"github.com/whippet/whippet/services/server/internal/core"
)

func writeDispatchBackoff(ctx context.Context, q core.Execer, run, reason string, seconds float64, keyVersion int, workspace string) error {
	_, err := q.ExecContext(ctx, `WITH current_key AS (
		SELECT workspace_id FROM workspace_gateway_configs WHERE workspace_id=$5 AND key_version=$4 FOR SHARE
	)
	UPDATE gateway_author_dispatches g SET last_reason_code=$2,
		submission_blocked_key=CASE WHEN task_id IS NULL AND $2 IN ('unauthenticated','credential_suspended','project_suspended','policy_denied') THEN $4 ELSE submission_blocked_key END,
        retry_after=now()+CASE
            WHEN task_id IS NULL AND $3::double precision=0 THEN
                (CASE WHEN submission_attempts=1 THEN 1 ELSE 2 END + random()*0.25)*interval '1 second'
            WHEN $3::double precision>0 THEN $3::double precision*interval '1 second'
			WHEN g.retry_after IS NOT NULL AND g.last_reason_code='gateway_unavailable'
			THEN LEAST(interval '30 seconds', GREATEST(interval '2 seconds', 2*(g.retry_after-g.checked_at)))
			ELSE interval '2 seconds' END, checked_at=now()
		FROM current_key c WHERE g.run_id=$1 AND g.settled_at IS NULL AND c.workspace_id=g.workspace_id`, run, reason, seconds, keyVersion, workspace)
	return err
}

func writeBrowserBackoff(ctx context.Context, q core.Execer, session, workspace string, seconds float64, keyVersion int) error {
	_, err := q.ExecContext(ctx, `WITH current_key AS (
		SELECT workspace_id FROM workspace_gateway_configs WHERE workspace_id=$2 AND key_version=$4 FOR SHARE
	)
	UPDATE gateway_browser_reservations g SET
		retry_after=now()+CASE WHEN $3::double precision>0 THEN $3::double precision*interval '1 second'
			WHEN g.retry_after IS NOT NULL THEN LEAST(interval '30 seconds', GREATEST(interval '2 seconds', 2*(g.retry_after-g.checked_at)))
			ELSE interval '2 seconds' END, checked_at=now()
		WHERE g.session_id=$1 AND g.settled_at IS NULL AND EXISTS (SELECT FROM current_key)`, session, workspace, seconds, keyVersion)
	return err
}
