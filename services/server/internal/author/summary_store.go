package author

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/core"
)

func readSummaryRunInput(ctx context.Context, q core.QueryDB, run string, lock bool) *sql.Row {
	suffix := ""
	if lock {
		suffix = " FOR UPDATE"
	}
	return q.QueryRowContext(ctx, `SELECT id,status,test_id,script_snapshot,workspace_settings,author_payload,workspace_context,script_origin FROM runs WHERE id=$1 AND kind='author'`+suffix, run)
}
