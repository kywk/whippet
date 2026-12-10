package server

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/whippet/whippet/services/server/internal/corgi"
)

type corgiRunCallbacks struct{ store *Postgres }

func (a corgiRunCallbacks) LockAttempt(ctx context.Context, tx *sql.Tx, manager, run, attempt string) (string, error) {
	return lockAttempt(ctx, tx, manager, run, attempt)
}

func (a corgiRunCallbacks) ProgressPlan(ctx context.Context, run string) error {
	return a.store.progressPlanWork(ctx, []string{run}, nil)
}

func (a corgiRunCallbacks) CompleteValidation(ctx context.Context, d corgi.Completion, status string,
	readPayload func(*sql.Tx) ([]byte, error), allowed func(*sql.Tx) (bool, error), finish func(*sql.Tx) error,
) error {
	tx, err := a.store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	current, err := lockAttempt(ctx, tx, d.ManagerID, d.RunID, d.AttemptID)
	if err != nil {
		return err
	}
	if Terminal(current) {
		// The Manager has already reclaimed this attempt. Keep the terminal
		// outcome and settle its Corgi receipt in the same transaction.
		if err := finish(tx); err != nil {
			return err
		}
		return tx.Commit()
	}
	payload, err := readPayload(tx)
	if err != nil {
		return err
	}
	var result Result
	if err := json.Unmarshal(payload, &result); err != nil {
		return err
	}
	if len(result.LoginVerification) != 0 || !result.Valid() {
		return ErrInvalid
	}
	if status == "succeeded" {
		permitted, err := allowed(tx)
		if err != nil {
			return err
		}
		if !permitted || current == "cancelling" {
			status = "cancelled"
		}
	}
	if status != result.Status {
		result = Result{Status: status}
	}
	if err := saveExecutionResult(ctx, tx, d.RunID, d.AttemptID, result); err != nil {
		return err
	}
	if err := finish(tx); err != nil {
		return err
	}
	if d.TestID != nil {
		if err := refreshPlanOutcomes(ctx, tx, *d.TestID); err != nil {
			return err
		}
	}
	return tx.Commit()
}
