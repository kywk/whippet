package run

import (
	"context"

	"github.com/whippet/whippet/services/server/internal/core"
)

func readBundleTest(ctx context.Context, q core.QueryDB, testID string) (kind, workspace string, slug *string, err error) {
	err = q.QueryRowContext(ctx, `SELECT kind,workspace_id,slug FROM tests WHERE id=$1`, testID).Scan(&kind, &workspace, &slug)
	return kind, workspace, slug, core.DBError(err)
}
func readBundlePlan(ctx context.Context, q core.QueryDB, sessionID string) (string, error) {
	var plan string
	// Only the owning editing session may resolve its private candidates.
	err := q.QueryRowContext(ctx, `SELECT COALESCE((SELECT id::text FROM plans WHERE editing_session_id=$1 AND status IN ('running','composed')),'')`, sessionID).Scan(&plan)
	return plan, err
}
