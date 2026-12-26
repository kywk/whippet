package author

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/core"
)

func readReview(ctx context.Context, q core.QueryDB, session string, workspace string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT r.id,COALESCE(t.id::text,''),COALESCE(t.name,''),COALESCE(r.request_text,''),r.created_at,r.continued_run_id
 FROM new_test_reviews r LEFT JOIN tests t ON t.id=r.matched_test_id AND t.workspace_id=$2 AND t.deleted_at IS NULL
 WHERE r.editing_session_id=$1`, session, workspace)
}

func querySimilarTestCandidates(ctx context.Context, q core.QueryDB, workspace string, test string) (*sql.Rows, error) {
	return q.QueryContext(ctx, `SELECT t.id,t.name,LEFT(COALESCE(n.description_override,v.description,t.description),480),COALESCE(t.tags,'[]'::jsonb)
 FROM tests t JOIN test_versions v ON v.id=t.published_version_id AND v.test_id=t.id
 LEFT JOIN test_version_notes n ON n.version_id=v.id
 WHERE t.workspace_id=$1 AND (CASE WHEN $2='' THEN t.archived_at IS NULL ELSE t.id<>NULLIF($2,'')::uuid END) AND t.kind IN ('test','usecase') AND t.deleted_at IS NULL
 ORDER BY v.created_at DESC,t.id`, workspace, test)
}

func countInitialUserTurns(ctx context.Context, q core.QueryDB, conversation string, limit int) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT count(*) FROM (SELECT 1 FROM messages WHERE conversation_id=$1 AND role='user' LIMIT $2) turns`, conversation, limit)
}

func insertReview(ctx context.Context, q core.QueryDB, session string, review string, matchedTest string, content string) *sql.Row {
	return q.QueryRowContext(ctx, `INSERT INTO new_test_reviews(editing_session_id,id,matched_test_id,request_text)
 VALUES($1,$2,$3,$4) RETURNING created_at`, session, review, matchedTest, content)
}

func lockSimilarTest(ctx context.Context, q core.QueryDB, test string, workspace string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT id FROM tests WHERE id=$1 AND workspace_id=$2 AND kind IN ('test','usecase')
 AND published_version_id IS NOT NULL AND deleted_at IS NULL FOR UPDATE`, test, workspace)
}

func clearReviewMatch(ctx context.Context, q core.Execer, session string) (sql.Result, error) {
	return q.ExecContext(ctx, `UPDATE new_test_reviews SET matched_test_id=NULL,request_text=NULL WHERE editing_session_id=$1`, session)
}

func bindReviewRun(ctx context.Context, q core.Execer, session string, run string) (sql.Result, error) {
	return q.ExecContext(ctx, `UPDATE new_test_reviews SET continued_run_id=$2 WHERE editing_session_id=$1`, session, run)
}
