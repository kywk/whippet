package run

import (
	"context"

	"github.com/whippet/whippet/services/server/internal/core"
)

func (s *store) LiveTarget(ctx context.Context, runID string) (LiveTarget, error) {
	var target LiveTarget
	err := s.db.QueryRowContext(ctx, `SELECT r.id,COALESCE(r.test_id::text,''),r.workspace_id,COALESCE(r.manager_id,''),
        COALESCE(r.attempt_id::text,''),r.status FROM runs r WHERE r.id=$1 AND (r.kind IN ('run','validation') OR
        (r.kind='author' AND r.author_payload->'allowedTools' ?| ARRAY['browser_navigate','browser_snapshot','browser_click','browser_fill','browser_login','browser_login_account']))`, runID).
		Scan(&target.RunID, &target.TestID, &target.WorkspaceID, &target.ManagerID, &target.AttemptID, &target.Status)
	return target, core.DBError(err)
}
