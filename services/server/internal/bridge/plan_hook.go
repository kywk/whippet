package bridge

import (
	"context"
	"database/sql"

	"github.com/lib/pq"
)

// PlanRefresher is the plan service's terminal-outcome hook: a composed Use Case whose validation Run failed,
// was cancelled or timed out is stopped. The managed path calls it when a Manager reports a result; delegated
// validation Runs end inside the Bridge service, so the same hook runs from here, in the same transaction.
type PlanRefresher interface {
	RefreshOutcomesInTx(ctx context.Context, tx *sql.Tx, testID string) error
}

// refreshPlans runs the hook for the tests of the given validation Runs. A nil refresher is a no-op.
func (s *Service) refreshPlans(ctx context.Context, tx *sql.Tx, runIDs []string) error {
	if s.Plans == nil || len(runIDs) == 0 {
		return nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT test_id FROM runs WHERE id=ANY($1::uuid[]) AND kind='validation' AND test_id IS NOT NULL`, pq.Array(runIDs))
	if err != nil {
		return err
	}
	var tests []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		tests = append(tests, id)
	}
	rows.Close()
	for _, id := range tests {
		if err = s.Plans.RefreshOutcomesInTx(ctx, tx, id); err != nil {
			return err
		}
	}
	return nil
}
