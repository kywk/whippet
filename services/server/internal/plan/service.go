package plan

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/notice"
	"github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

// Testcases supplies draft and editing operations in the Plan transaction.
type Testcases interface {
	TestKind(context.Context, core.QueryDB, string) (string, error)
	LockEditingTest(context.Context, *sql.Tx, string, ...testcase.WorkspaceEditingAccess) (*workspace.WorkspaceSettings, error)
	ReadEditing(context.Context, core.QueryDB, string, string) (testcase.EditingSession, error)
	RequireEditingDraft(context.Context, *sql.Tx, string, string, ...testcase.WorkspaceEditingAccess) (testcase.DraftState, testcase.EditingSession, error)
	ReadDraftState(context.Context, core.QueryDB, string) (testcase.DraftState, error)
	SaveComposedRevision(context.Context, *sql.Tx, testcase.DraftState, string, string, []testcase.Stage) error
	SaveAuthoredModuleRevision(context.Context, *sql.Tx, testcase.DraftState, string, *testcase.Module) error
	ClearDraftSummary(context.Context, *sql.Tx, string) error
	EnqueueValidation(context.Context, *sql.Tx, testcase.DraftState, testcase.ValidationSource) (string, error)
	EnqueueValidationSnapshot(context.Context, *sql.Tx, testcase.DraftState, testcase.ValidationBundle, testcase.ValidationSource) (string, error)
	ReadPlanTestKind(ctx context.Context, q core.QueryDB, test string) (kind, slug string, err error)
	FindPlannableModule(ctx context.Context, q core.QueryDB, version, workspace, action string) (test string, err error)
	ReadPlanEditingStatus(ctx context.Context, q core.QueryDB, test, session string) (kind, status string, err error)
	AdvancePlanContext(ctx context.Context, q core.Execer, session string) error
	ReadPlanTestMetadata(ctx context.Context, q core.QueryDB, test string) (name string, description *string, err error)
	ReadPlanWorkspace(ctx context.Context, q core.QueryDB, test string) (workspace string, err error)
	InsertPlannedModule(ctx context.Context, q core.Execer, test, workspace, slug, description string) error
	ReadPlanModuleVersion(ctx context.Context, q core.QueryDB, version, workspace string) (test, script string, module []byte, err error)
	InsertPlannedEditingSession(ctx context.Context, q core.Execer, session, test string, source *string, conversation string) error
	InsertPlannedRevision(ctx context.Context, q core.QueryDB, test, script, hash string, timeout int, settings, scope, module string) (revision int, err error)
	InsertPlannedDraft(ctx context.Context, q core.Execer, test string, revision int, session string) error
	SetPlanContext(ctx context.Context, q core.Execer, session string, revision int64) error
	ReadPlanTestName(ctx context.Context, q core.QueryDB, test string) (name string, err error)
	ReadUseCaseEditingWorkspace(ctx context.Context, q core.QueryDB, test, session string) (workspace string, err error)
	HasPlannedModuleSlug(ctx context.Context, q core.QueryDB, workspace, slug string) (exists bool, err error)
}

// Versions writes a batch using the transaction owned by the Plan service.
type Versions interface {
	ReadFrozenVersion(context.Context, core.QueryDB, string, string) (testcase.Version, error)
	ReadPinnedModule(context.Context, core.QueryDB, string, string, string, string) (testcase.PinnedModule, error)
	ResolveModuleDependencies(context.Context, core.QueryDB, string, []testcase.Stage, ...string) ([]testcase.VersionDependency, error)
	ReadPlanModuleMetadata(context.Context, core.QueryDB, string, string, string) ([]byte, error)
	PublishBatchVersion(context.Context, *sql.Tx, string, testcase.DraftState, testcase.EditingSession, string, string, string, string, string, string, []string) (testcase.Version, error)
	ReadBatchTiming(ctx context.Context, q core.QueryDB, version string) (contextRevision int64, timeout int, err error)
	ReadBatchMetadata(ctx context.Context, q core.QueryDB, version string) (name string, description *string, err error)
	InsertVersionDependency(ctx context.Context, q core.Execer, version, module string) error
}

type Runs interface {
	RecoveryState(context.Context, core.QueryDB, string) (run.RecoveryState, error)
	PendingEditingRuns(context.Context, core.QueryDB, string) ([]string, bool, error)
	ReadRun(context.Context, core.QueryDB, string) (run.Run, error)
	RunReclaimed(context.Context, core.QueryDB, string) bool
	ReadValidationProof(context.Context, *sql.Tx, testcase.DraftState, bool) (testcase.PublicationProof, error)
	BuildValidationBundle(context.Context, core.QueryDB, testcase.DraftState) (testcase.ValidationBundle, error)
	ReadArtifactBytes(context.Context, *sql.Tx, string, string, string, int64) ([]byte, error)
	RecordArchiveProgress(context.Context, *sql.Tx, string) error
	RecordPlanArchiveProgress(context.Context, *sql.Tx, string) error
	PlanSlotReleased(ctx context.Context, q core.QueryDB, run string) (released bool, err error)
	HasPlanContinuationWork(ctx context.Context, q core.QueryDB, module, session, plan string) (active bool, err error)
	ReadPlanComposeFailure(ctx context.Context, q core.QueryDB, run, test, session, workspace string, revision int) (id, status, detail string, err error)
	CancelPlanRun(ctx context.Context, q core.Execer, run string) error
	ReadPlanAuthorProgress(ctx context.Context, q core.QueryDB, run string) (progress run.PlanAuthorProgress, err error)
	ReadPlanValidationProgress(ctx context.Context, q core.QueryDB, run string) (status string, released bool, session string, err error)
	HasPlanComposeFailure(ctx context.Context, q core.QueryDB, run, test, session, workspace string, revision int) (failed bool, err error)
	ReadPlanRetrySource(ctx context.Context, q core.QueryDB, run string) (source run.PlanRetrySource, err error)
	HasPlanRetryWork(ctx context.Context, q core.QueryDB, module, session string) (pending bool, err error)
	HasPlanWork(ctx context.Context, q core.QueryDB, session, plan string) (active bool, err error)
	HasPlanSummaryWork(ctx context.Context, q core.QueryDB, session string) (active bool, err error)
}

type Authoring interface {
	ReadEditingSummary(context.Context, core.QueryDB, testcase.EditingSession, testcase.DraftState) (*testcase.EditingSummary, error)
	PrepareAuthor(context.Context, core.QueryDB, testcase.DraftState, *author.AuthorInput) (*int64, *string, error)
	EnqueueAuthor(context.Context, *sql.Tx, testcase.DraftState, author.AuthorInput, ...author.EnqueueBinding) (run.Run, error)
	EnqueueAuthorSnapshot(context.Context, *sql.Tx, testcase.DraftState, author.AuthorInput, ...author.EnqueueBinding) (run.Run, error)
	AppendPlanReply(context.Context, core.Execer, string, string, string, int, *int) error
	AdvancePlanRecap(context.Context, core.Execer, string, *string) error
	SavePlanPartial(ctx context.Context, q core.Execer, run, partial string, contextRevision int64) error
	LockPlanContinuationSource(ctx context.Context, q *sql.Tx, run, workspace string) (source author.PlanContinuationSource, err error)
	AppendPlanRequest(ctx context.Context, q core.Execer, id, conversation, message, run string, revision int, notices ...notice.Text) error
	RecordPlanContinuation(ctx context.Context, q core.Execer, source, run, session string, revision int) error
	CreatePlanConversation(ctx context.Context, q core.Execer, conversation, test, session, workspace string) error
}

type Workspaces interface {
	ForTest(context.Context, core.QueryDB, string) (workspace.Workspace, error)
	LockWorkStatus(context.Context, *sql.Tx, string) (workspace.ArchiveStatus, error)
	ContextForTest(context.Context, core.QueryDB, string) (*workspace.WorkspaceContext, error)
}

type Dependencies struct {
	Tests      Testcases
	Versions   Versions
	Runs       Runs
	Authors    Authoring
	Workspaces Workspaces
}

type Service struct {
	db         *sql.DB
	tests      Testcases
	versions   Versions
	runs       Runs
	authors    Authoring
	workspaces Workspaces
}

func NewService(db *sql.DB, deps Dependencies) *Service {
	return &Service{
		db: db, tests: deps.Tests, versions: deps.Versions,
		runs: deps.Runs, authors: deps.Authors, workspaces: deps.Workspaces,
	}
}

func (p *Service) checkExecutionScope(ctx context.Context, q core.QueryDB, d testcase.DraftState) error {
	w, err := p.workspaces.ForTest(ctx, q, d.TestID)
	if err != nil {
		return err
	}
	_, _, err = workspace.ExecutionBinding(w, d.ScriptOrigin, d.WorkspaceContext)
	return err
}
