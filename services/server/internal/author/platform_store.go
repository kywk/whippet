package author

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/core"
)

func readHarnessTestKind(ctx context.Context, q core.QueryDB, test string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT kind FROM tests WHERE id=$1`, test)
}

func lockPlatformRun(ctx context.Context, q core.QueryDB, run string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT manager_id,attempt_id,status,slot_released,CASE WHEN (EXISTS(SELECT FROM gateway_author_dispatches route WHERE route.run_id=runs.id AND route.capability='whippet.author.external') OR EXISTS(SELECT FROM agent_dispatches ad WHERE ad.run_id=runs.id AND ad.source_kind IN ('external','corgi'))) THEN 'external' ELSE 'builtin' END FROM runs WHERE id=$1 FOR UPDATE`, run)
}

func platformCursorIssued(ctx context.Context, q core.QueryDB, run string, attempt string, cursor string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM platform_tool_calls WHERE run_id=$1 AND attempt_id=$2 AND result->>'nextCursor'=$3)`, run, attempt, cursor)
}

func readPlatformReceipt(ctx context.Context, q core.QueryDB, run string, attempt string, call string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT request_hash,result FROM platform_tool_calls WHERE run_id=$1 AND attempt_id=$2 AND call_id=$3`, run, attempt, call)
}

func countPlatformCalls(ctx context.Context, q core.QueryDB, run string, attempt string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM platform_tool_calls WHERE run_id=$1 AND attempt_id=$2)+(SELECT count(*) FROM harness_history_calls WHERE run_id=$1 AND attempt_id=$2)`, run, attempt)
}

func priorCatalogSearch(ctx context.Context, q core.QueryDB, run string, attempt string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM platform_tool_calls WHERE run_id=$1 AND attempt_id=$2 AND result ? 'items' AND result ? 'nextCursor')`, run, attempt)
}

func readCatalogModule(ctx context.Context, q core.QueryDB, version string, workspace string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT t.id,v.id,v.script,v.script_origin,v.module FROM test_versions v JOIN tests t ON t.id=v.test_id WHERE v.id=$1 AND t.workspace_id=$2 AND t.kind='module' AND v.module IS NOT NULL`, version, workspace)
}

func insertPlatformReceipt(ctx context.Context, q core.Execer, run string, attempt string, call string, hash string, result string) (sql.Result, error) {
	return q.ExecContext(ctx, `INSERT INTO platform_tool_calls(run_id,attempt_id,call_id,request_hash,result) VALUES($1,$2,$3,$4,$5)`, run, attempt, call, hash, result)
}

func queryCatalogModules(ctx context.Context, q core.QueryDB, workspace string, after string, query string, limit int) (*sql.Rows, error) {
	return q.QueryContext(ctx, `SELECT t.id,v.id,t.name,v.module FROM tests t JOIN test_versions v ON v.id=t.published_version_id
 WHERE t.workspace_id=$1 AND t.kind='module' AND t.deleted_at IS NULL AND v.module IS NOT NULL
 AND t.id>$2::uuid AND (strpos(lower(t.name),lower($3))>0 OR strpos(lower(t.slug),lower($3))>0)
 ORDER BY t.id LIMIT $4`, workspace, after, query, limit)
}
