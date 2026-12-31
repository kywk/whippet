package author

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/notice"
)

func readCompletionInput(ctx context.Context, q core.QueryDB, run string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT author_reported_status,draft_revision,author_payload,editing_session_id,script_snapshot,workspace_settings,workspace_context,script_origin FROM runs WHERE id=$1`, run)
}

func beginPlatformCompletion(ctx context.Context, q core.Execer) (sql.Result, error) {
	return q.ExecContext(ctx, "SAVEPOINT platform_completion")
}

func rollbackPlatformCompletion(ctx context.Context, q core.Execer) (sql.Result, error) {
	return q.ExecContext(ctx, "ROLLBACK TO SAVEPOINT platform_completion")
}

func releasePlatformCompletion(ctx context.Context, q core.Execer) (sql.Result, error) {
	return q.ExecContext(ctx, "RELEASE SAVEPOINT platform_completion")
}

func beginBatchSummary(ctx context.Context, q core.Execer) (sql.Result, error) {
	return q.ExecContext(ctx, "SAVEPOINT batch_summary")
}

func rollbackBatchSummary(ctx context.Context, q core.Execer) (sql.Result, error) {
	return q.ExecContext(ctx, "ROLLBACK TO SAVEPOINT batch_summary")
}

func savePartialResult(ctx context.Context, q core.Execer, run string, partial string, continuationContext *int64) (sql.Result, error) {
	return q.ExecContext(ctx, `UPDATE runs SET author_partial=$2,author_partial_context_revision=$3 WHERE id=$1`, run, partial, continuationContext)
}

func appendAssistantReply(ctx context.Context, q core.Execer, message string, conversation string, content string, run string, base int, applied *int, script *string, validation *string, newTestNeeded bool, notices []notice.Text) (sql.Result, error) {
	return q.ExecContext(ctx, `INSERT INTO messages(id,conversation_id,role,content,run_id,base_revision,applied_revision,proposed_script,validation_run_id,new_test_needed,notices)
       VALUES($1,$2,'assistant',$3,$4,$5,$6,$7,$8,$9,$10)`, message, conversation, content, run, base, applied, script, validation, newTestNeeded, notice.Encode(notices))
}

func advanceEditingRecap(ctx context.Context, q core.Execer, session string, recap *string) (sql.Result, error) {
	return q.ExecContext(ctx, `UPDATE editing_sessions SET context_revision=context_revision+1,conversation_summary=COALESCE($2,conversation_summary) WHERE id=$1`, session, recap)
}

func finishAuthorRun(ctx context.Context, q core.Execer, run string, status string, message string, reported string) (sql.Result, error) {
	return q.ExecContext(ctx, `UPDATE runs SET status=$2,error=$3,finished_at=now(),author_reported_status=$4,
  acknowledged_at=COALESCE(acknowledged_at,now()) WHERE id=$1`, run, status, message, reported)
}

func readInterviewCompletionInput(ctx context.Context, q core.QueryDB, run string, workspace string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT author_reported_status,author_payload,workspace_context FROM runs WHERE id=$1 AND workspace_id=$2 AND test_id IS NULL`, run, workspace)
}
