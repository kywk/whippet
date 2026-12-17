package run

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/access/audit"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/testcase"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

type Testcases interface {
	Test(context.Context, string) (testcase.Test, error)
	RequireHistoryTest(context.Context, string) error
	CheckHistoryEditingSession(context.Context, string, string) error
	LockForRun(context.Context, *sql.Tx, string) (*workspace.WorkspaceSettings, error)
	VersionForRun(context.Context, core.QueryDB, string, string) (testcase.Version, error)
	PublishedBundleHash(context.Context, core.QueryDB, string) (*string, error)
	PublishedTestKind(context.Context, core.QueryDB, string) (string, error)
}

type Workspaces interface {
	ForTest(context.Context, core.QueryDB, string) (workspace.Workspace, error)
	LockSettings(context.Context, *sql.Tx, string) (workspace.Workspace, *string, error)
	LockWorkStatus(context.Context, *sql.Tx, string) (workspace.ArchiveStatus, error)
}

type CancelHooks interface {
	CancelExternalClaim(context.Context, *sql.Tx, string) error
	CloseRunBrowserLeases(context.Context, *sql.Tx, string) error
	Append(context.Context, core.Execer, audit.Entry, string, *string) error
}

type CompletionHooks interface {
	StageGatewayWorkerResult(context.Context, string, string, string, Result) (bool, error)
	CompleteAuthor(context.Context, string, string, string, string, Result) error
	CompleteWorkspaceAuthor(context.Context, string, string, string, string, Result) error
	CompleteWorkspaceLogin(context.Context, string, string, string, string, Result) error
	RefreshPlanOutcomes(context.Context, string) error
}

type store struct {
	db *sql.DB
}

type Service struct {
	store
	artifacts      ArtifactStorage
	tests          Testcases
	workspaces     Workspaces
	cancel         CancelHooks
	completion     CompletionHooks
	validateModule testcase.ModuleArgumentValidator
	// delegateRelease seals a queued published-version Run for the workspace's Agent when its policy lists release_run.
	delegateRelease func(ctx context.Context, tx *sql.Tx, workspaceID, runID string) error
}

// WithReleaseDelegation installs the release_run delegation hook (AA-11b).
func (p *Service) WithReleaseDelegation(f func(ctx context.Context, tx *sql.Tx, workspaceID, runID string) error) *Service {
	p.delegateRelease = f
	return p
}

func NewService(db *sql.DB, artifacts ArtifactStorage, tests Testcases, workspaces Workspaces, cancel CancelHooks, completion CompletionHooks, validateModule testcase.ModuleArgumentValidator) *Service {
	return &Service{store: store{db: db}, artifacts: artifacts, tests: tests, workspaces: workspaces, cancel: cancel, completion: completion, validateModule: validateModule}
}

func (s *Service) Runs(ctx context.Context, testID string) ([]Run, error) {
	if _, err := s.tests.Test(ctx, testID); err != nil {
		return nil, err
	}
	return s.listRuns(ctx, testID)
}

func (s *Service) Run(ctx context.Context, id string) (Run, error) {
	return Read(ctx, s.db, id)
}

func (s *Service) RunSummaries(ctx context.Context, testID string, options SummaryQuery) (HistoryPage[Run], error) {
	if err := s.tests.RequireHistoryTest(ctx, testID); err != nil {
		return HistoryPage[Run]{}, err
	}
	if options.EditingSessionID != "" {
		if err := s.tests.CheckHistoryEditingSession(ctx, testID, options.EditingSessionID); err != nil {
			return HistoryPage[Run]{}, err
		}
	}
	return s.runSummaries(ctx, testID, options)
}

func (s *Service) BuildValidationBundle(ctx context.Context, q core.QueryDB, d testcase.DraftState) (testcase.ValidationBundle, error) {
	bundle, err := BuildBundle(ctx, q, d, s.validateModule)
	if bundle == nil {
		return nil, err
	}
	return bundle, err
}
