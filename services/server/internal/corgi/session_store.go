package corgi

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/core"
)

func sessionLeaseRows(ctx context.Context, q core.QueryDB, node string, external bool) (*sql.Rows, error) {
	return q.QueryContext(ctx, `SELECT g.gateway_attempt_id,g.lease_version FROM gateway_author_dispatches g
		WHERE g.settled_at IS NULL AND g.rejected_capability IS NULL AND g.node_id=$1 AND (NOT $2 OR EXISTS(
			SELECT FROM external_author_claims a JOIN agent_tokens t ON t.id=a.token_id
			WHERE a.run_id=g.run_id AND a.state='active' AND t.revoked_at IS NULL
			AND (a.expires_at>now() OR g.worker_result IS NOT NULL)))
		ORDER BY g.gateway_attempt_id`, node, external)
}
