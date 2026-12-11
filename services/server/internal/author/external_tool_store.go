package author

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/core"
)

func readAuthorPayload(ctx context.Context, q core.QueryDB, run string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT author_payload FROM runs WHERE id=$1`, run)
}

func readExternalToolReceipt(ctx context.Context, q core.QueryDB, run string, call string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT request_hash,state,result FROM external_author_tool_calls WHERE run_id=$1 AND call_id=$2`, run, call)
}

func markExternalToolSent(ctx context.Context, q core.Execer, run string, call string) (sql.Result, error) {
	return q.ExecContext(ctx, `UPDATE external_author_tool_calls SET state='sent' WHERE run_id=$1 AND call_id=$2 AND state='pending'`, run, call)
}

func countExternalToolCalls(ctx context.Context, q core.QueryDB, run string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT count(*) FROM external_author_tool_calls WHERE run_id=$1`, run)
}

func insertExternalToolCall(ctx context.Context, q core.Execer, run string, call string, hash []byte) (sql.Result, error) {
	return q.ExecContext(ctx, `INSERT INTO external_author_tool_calls(run_id,call_id,request_hash,state) VALUES($1,$2,$3,'sent')`, run, call, hash)
}

func finishExternalToolCall(ctx context.Context, q core.Execer, run string, call string, state string, receipt string) (sql.Result, error) {
	return q.ExecContext(ctx, `UPDATE external_author_tool_calls SET state=$3,result=$4 WHERE run_id=$1 AND call_id=$2 AND state='sent'`, run, call, state, receipt)
}

func readExternalHistoryInput(ctx context.Context, q core.QueryDB, run string, attempt string, workspace string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT author_payload,test_id,editing_session_id FROM runs WHERE id=$1 AND attempt_id=$2 AND workspace_id=$3`, run, attempt, workspace)
}
