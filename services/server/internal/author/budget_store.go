package author

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/core"
)

func readChainBudget(ctx context.Context, q core.QueryDB, sourceRun string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT root_run_id,ordinal,max_runs,budget_limit,spent_before FROM author_chain_budgets WHERE run_id=$1`, sourceRun)
}

func insertChainBudget(ctx context.Context, q core.Execer, run string, rootRun string, ordinal int, maxRuns int, budget string, usage string) (sql.Result, error) {
	return q.ExecContext(ctx, `INSERT INTO author_chain_budgets(run_id,root_run_id,ordinal,max_runs,budget_limit,spent_before) VALUES($1,$2,$3,$4,$5,$6)`, run, rootRun, ordinal, maxRuns, budget, usage)
}
