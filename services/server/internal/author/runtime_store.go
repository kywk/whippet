package author

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/core"
)

func lockRuntimeSelection(ctx context.Context, q core.QueryDB, workspace string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT agent_runtime FROM workspaces WHERE id=$1 FOR SHARE`, workspace)
}

func readRuntimeSettings(ctx context.Context, q core.QueryDB, workspace string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT (settings->>'revision')::integer,agent_runtime FROM workspaces WHERE id=$1`, workspace)
}

func readRuntimeSelection(ctx context.Context, q core.QueryDB, workspace string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT agent_runtime FROM workspaces WHERE id=$1`, workspace)
}

func updateRuntimeSelection(ctx context.Context, q core.Execer, workspace string, selection string, revision int) (sql.Result, error) {
	return q.ExecContext(ctx, `UPDATE workspaces SET agent_runtime=$2,settings=jsonb_set(settings,'{revision}',to_jsonb($3::integer)) WHERE id=$1`, workspace, selection, revision)
}
