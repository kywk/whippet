package run

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

func (p *Service) AddEvent(ctx context.Context, managerID, runID, attemptID string, event core.Event) error {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	status, err := LockAttempt(ctx, tx, managerID, runID, attemptID)
	if err != nil {
		return err
	}
	if core.Terminal(status) {
		return nil
	}
	if event.Kind == "log" {
		kind, err := runKind(ctx, tx, runID)
		if err != nil {
			return err
		}
		if kind == workspace.WorkspaceLoginVerificationKind {
			return nil
		}
	}
	if err := saveEvent(ctx, tx, runID, attemptID, event); err != nil {
		return err
	}
	return tx.Commit()
}

func (p *Service) Complete(ctx context.Context, managerID, runID, attemptID string, result Result) error {
	if !result.Valid() {
		return core.ErrInvalid
	}
	if handled, err := p.completion.StageGatewayWorkerResult(ctx, managerID, runID, attemptID, result); handled || err != nil {
		return err
	}
	kind, testID, workspaceID, err := p.completionTarget(ctx, managerID, runID, attemptID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return core.ErrConflict
		}
		return err
	}
	if kind == "author" {
		if testID == nil {
			return p.completion.CompleteWorkspaceAuthor(ctx, workspaceID, managerID, runID, attemptID, result)
		}
		return p.completion.CompleteAuthor(ctx, *testID, managerID, runID, attemptID, result)
	}
	if kind == workspace.WorkspaceLoginVerificationKind {
		return p.completion.CompleteWorkspaceLogin(ctx, workspaceID, managerID, runID, attemptID, result)
	}
	if len(result.LoginVerification) > 0 {
		return core.ErrInvalid
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	status, err := LockAttempt(ctx, tx, managerID, runID, attemptID)
	if err != nil {
		return err
	}
	if core.Terminal(status) {
		if status != result.Status {
			return fmt.Errorf("%w: terminal result is immutable", core.ErrConflict)
		}
		return nil
	}
	if err := SaveExecutionResult(ctx, tx, runID, attemptID, result); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if testID != nil {
		return p.completion.RefreshPlanOutcomes(ctx, *testID)
	}
	return nil
}

// GatewayValidationHooks share the Run transaction with receipt settlement
// and plan updates, while the gateway owns receipt data and authorization.
type GatewayValidationHooks struct {
	LoadResult   func(*sql.Tx) ([]byte, error)
	ActorAllowed func(*sql.Tx) (bool, error)
	Finish       func(*sql.Tx) error
	RefreshPlan  func(*sql.Tx, string) error
}

func (p *Service) CompleteGatewayValidation(ctx context.Context, managerID, runID, attemptID string, testID *string, status string, hooks GatewayValidationHooks) error {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	current, err := LockAttempt(ctx, tx, managerID, runID, attemptID)
	if err != nil {
		return err
	}
	if core.Terminal(current) {
		// The Manager has already reclaimed this attempt. Keep the terminal
		// outcome and settle its Corgi receipt in the same transaction.
		if err := hooks.Finish(tx); err != nil {
			return err
		}
		return tx.Commit()
	}
	payload, err := hooks.LoadResult(tx)
	if err != nil {
		return err
	}
	var result Result
	if err := json.Unmarshal(payload, &result); err != nil {
		return err
	}
	if len(result.LoginVerification) != 0 || !result.Valid() {
		return core.ErrInvalid
	}
	if status == "succeeded" {
		allowed, err := hooks.ActorAllowed(tx)
		if err != nil {
			return err
		}
		if !allowed || current == "cancelling" {
			status = "cancelled"
		}
	}
	if status != result.Status {
		result = Result{Status: status}
	}
	if err := SaveExecutionResult(ctx, tx, runID, attemptID, result); err != nil {
		return err
	}
	if err := hooks.Finish(tx); err != nil {
		return err
	}
	if testID != nil {
		if err := hooks.RefreshPlan(tx, *testID); err != nil {
			return err
		}
	}
	return tx.Commit()
}
