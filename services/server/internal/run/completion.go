package run

import (
	"context"
	"database/sql"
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
