package author

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/core"
)

func authorIntentReceipt(ctx context.Context, q core.QueryDB, run string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT author_intent_checked FROM runs WHERE id=$1`, run)
}

func rejectQueuedAuthor(ctx context.Context, q core.Execer, run string, reason string) (sql.Result, error) {
	return q.ExecContext(ctx, `UPDATE runs SET status='failed',error=$2,finished_at=now() WHERE id=$1 AND status='queued'`, run, reason)
}

func markAuthorIntentChecked(ctx context.Context, q core.Execer, run string) (sql.Result, error) {
	return q.ExecContext(ctx, `UPDATE runs SET author_intent_checked=true WHERE id=$1 AND status='queued'`, run)
}
