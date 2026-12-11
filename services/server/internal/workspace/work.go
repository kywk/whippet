package workspace

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/core"
)

type workspaceBrowserLifecycle interface {
	CloseForWorkspace(context.Context, core.Execer, string) error
	CloseForAuthorRuns(context.Context, core.Execer, []string) error
}

type workspacePlanWork interface {
	StopWorkspaceFollowups(context.Context, *sql.Tx, string) error
}

type workspaceClaims interface {
	CancelWorkspaceClaims(context.Context, core.Execer, string) error
	CancelRunClaims(context.Context, core.Execer, []string) error
}

type workspaceRuns interface {
	CancelWorkspaceRuns(context.Context, *sql.Tx, string, bool) error
	CancelRoleRuns(context.Context, *sql.Tx, string, string) error
	CancelScopedRuns(context.Context, *sql.Tx, string, string, *string) error
	AccountConsumerIDs(context.Context, *sql.Tx, string, string, string, bool) ([]string, error)
	CancelAccountRuns(context.Context, *sql.Tx, []string) error
	CancelProposalLoginRuns(context.Context, *sql.Tx, string, string, string) error
}

type WorkService struct {
	workspaceRuns
	workspacePlanWork
	browser workspaceBrowserLifecycle
	claims  workspaceClaims
}

func NewWorkService(runs workspaceRuns, claims workspaceClaims, browser workspaceBrowserLifecycle, plans workspacePlanWork) WorkService {
	return WorkService{workspaceRuns: runs, workspacePlanWork: plans, browser: browser, claims: claims}
}

func (s WorkService) CancelWorkspaceWork(ctx context.Context, tx *sql.Tx, id string, cancelActive bool) error {
	if cancelActive {
		// External tools, heartbeats and submissions lock the claim before the Run.
		if err := s.claims.CancelWorkspaceClaims(ctx, tx, id); err != nil {
			return err
		}
	}
	if err := s.CancelWorkspaceRuns(ctx, tx, id, cancelActive); err != nil {
		return err
	}
	if cancelActive {
		return s.browser.CloseForWorkspace(ctx, tx, id)
	}
	return nil
}

func (s WorkService) CancelAccountConsumers(ctx context.Context, tx *sql.Tx, workspace, account, target string, includeVerification bool) error {
	affected, err := s.AccountConsumerIDs(ctx, tx, workspace, account, target, includeVerification)
	if err != nil || len(affected) == 0 {
		return err
	}
	// External calls reserve the claim before locking its Run.
	if err := s.claims.CancelRunClaims(ctx, tx, affected); err != nil {
		return err
	}
	if err := s.CancelAccountRuns(ctx, tx, affected); err != nil {
		return err
	}
	return s.browser.CloseForAuthorRuns(ctx, tx, affected)
}
