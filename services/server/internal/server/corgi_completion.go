package server

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/corgi"
	"github.com/whippet/whippet/services/server/internal/run"
)

type corgiRunCallbacks struct{ store *Postgres }

func (a corgiRunCallbacks) LockAttempt(ctx context.Context, tx *sql.Tx, manager, run, attempt string) (string, error) {
	return lockAttempt(ctx, tx, manager, run, attempt)
}

func (a corgiRunCallbacks) ProgressPlan(ctx context.Context, run string) error {
	return a.store.ProgressWork(ctx, []string{run}, nil)
}

func (a corgiRunCallbacks) CompleteValidation(ctx context.Context, d corgi.Completion, status string,
	readPayload func(*sql.Tx) ([]byte, error), allowed func(*sql.Tx) (bool, error), finish func(*sql.Tx) error,
) error {
	return a.store.RunService.CompleteGatewayValidation(ctx, d.ManagerID, d.RunID, d.AttemptID, d.TestID, status, run.GatewayValidationHooks{
		LoadResult:   readPayload,
		ActorAllowed: allowed,
		Finish:       finish,
		RefreshPlan: func(tx *sql.Tx, testID string) error {
			return a.store.RefreshOutcomesInTx(ctx, tx, testID)
		},
	})
}
