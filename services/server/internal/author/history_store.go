package author

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/core"
)

func queryHistoryFragments(ctx context.Context, q core.QueryDB, conversation string, sequence int64, offset int64, maxBytes int, maxItems int) (*sql.Rows, error) {
	return q.QueryContext(ctx, `SELECT sequence,role,octet_length(content),substring(convert_to(content,'UTF8')
 FROM (CASE WHEN sequence=$2 THEN LEAST($3::bigint,octet_length(content)::bigint) ELSE 0 END)::integer+1 FOR $4)
 FROM messages WHERE conversation_id=$1 AND sequence<=$2 ORDER BY sequence DESC LIMIT $5`, conversation, sequence, offset, maxBytes, maxItems)
}

func readHistoryMaxSequence(ctx context.Context, q core.QueryDB, conversation string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT COALESCE(MAX(sequence),0)::text FROM messages WHERE conversation_id=$1`, conversation)
}

func readHarnessInput(ctx context.Context, q core.QueryDB, run string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT workspace_id,test_id,editing_session_id,kind,author_payload FROM runs WHERE id=$1`, run)
}

func lockWorkspaceConversation(ctx context.Context, q core.QueryDB, workspace string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT id,context_revision FROM conversations WHERE workspace_id=$1 AND owner_type='workspace'
 AND test_id IS NULL AND editing_session_id IS NULL FOR SHARE`, workspace)
}

func conversationOwned(ctx context.Context, q core.QueryDB, conversation string, workspace string, test *string, session *string, owner string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM conversations WHERE id=$1 AND workspace_id=$2
 AND test_id IS NOT DISTINCT FROM $3::uuid AND editing_session_id IS NOT DISTINCT FROM $4::uuid AND owner_type=$5)`, conversation, workspace, test, session, owner)
}

func lockHarnessRun(ctx context.Context, q core.QueryDB, run string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT manager_id,attempt_id,status,slot_released FROM runs WHERE id=$1 FOR UPDATE`, run)
}

func readHistoryReceipt(ctx context.Context, q core.QueryDB, run string, attempt string, call string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT request_hash,result FROM harness_history_calls WHERE run_id=$1 AND attempt_id=$2 AND call_id=$3`, run, attempt, call)
}

func countHarnessCalls(ctx context.Context, q core.QueryDB, run string, attempt string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM harness_history_calls WHERE run_id=$1 AND attempt_id=$2),(SELECT count(*) FROM platform_tool_calls WHERE run_id=$1 AND attempt_id=$2)`, run, attempt)
}

func insertHistoryReceipt(ctx context.Context, q core.Execer, run string, attempt string, call string, hash string, result string) (sql.Result, error) {
	return q.ExecContext(ctx, `INSERT INTO harness_history_calls(run_id,attempt_id,call_id,request_hash,result) VALUES($1,$2,$3,$4,$5)`, run, attempt, call, hash, result)
}
