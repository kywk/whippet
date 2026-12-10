package corgi

import (
	"context"
	"github.com/whippet/whippet/services/server/internal/core"
)

func readToolReceipt(ctx context.Context, q core.QueryDB, run, call string) (string, string, error) {
	var v string
	var other string
	err := q.QueryRowContext(ctx, `SELECT tool_id,argument_digest FROM gateway_tool_calls WHERE run_id=$1 AND call_id=$2`, run, call).Scan(&v, &other)
	return v, other, err
}

func countToolCalls(ctx context.Context, q core.QueryDB, run string) (int, error) {
	var v int
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM gateway_tool_calls WHERE run_id=$1`, run).Scan(&v)
	return v, err
}

func insertToolReceipt(ctx context.Context, q core.Execer, run, call, tool, digest string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO gateway_tool_calls(run_id,call_id,tool_id,argument_digest) VALUES($1,$2,$3,$4)`, run, call, tool, digest)
	return err
}
