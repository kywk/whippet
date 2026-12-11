package author

import (
	"context"

	"github.com/lib/pq"
	"github.com/whippet/whippet/services/server/internal/core"
)

type ClaimCancellationStore struct{}

func (ClaimCancellationStore) CancelRunClaim(ctx context.Context, q core.Execer, id string) error {
	_, err := q.ExecContext(ctx, `UPDATE external_author_claims SET state='cancelled' WHERE run_id=$1 AND state='active'`, id)
	return err
}

func (ClaimCancellationStore) CancelWorkspaceClaims(ctx context.Context, q core.Execer, id string) error {
	_, err := q.ExecContext(ctx, `UPDATE external_author_claims c SET state='cancelled' FROM runs r
 WHERE c.workspace_id=$1 AND c.state='active' AND r.id=c.run_id`, id)
	return err
}

func (ClaimCancellationStore) CancelRunClaims(ctx context.Context, q core.Execer, ids []string) error {
	_, err := q.ExecContext(ctx, `UPDATE external_author_claims SET state='cancelled' WHERE run_id=ANY($1::uuid[]) AND state='active'`, pq.StringArray(ids))
	return err
}
