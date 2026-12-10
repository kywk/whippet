package server

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/plan"
	"github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

type (
	PlanService          = plan.Service
	Plan                 = plan.Plan
	PlannedModule        = plan.PlannedModule
	PlanStage            = plan.PlanStage
	PlanStageInput       = plan.PlanStageInput
	PlanPublication      = plan.PlanPublication
	PlanSummary          = plan.PlanSummary
	StageContinueRequest = plan.StageContinueRequest
	StageRetry           = plan.StageRetry
	StageRetryRequest    = plan.StageRetryRequest
	StageSplitRequest    = plan.StageSplitRequest
)

func (p *Postgres) WithPlan() *Postgres {
	p.PlanService = plan.NewService(p.DB, plan.Dependencies{
		Tests: planTests{Service: p.TestcaseService}, Versions: planVersions{},
		Runs: planRuns{store: p}, Authors: planAuthors{store: p}, Workspaces: planWorkspaces{},
	})
	return p
}

type planTests struct {
	*testcase.Service
	testcase.PlanStore
}

func (planTests) LockEditingTest(ctx context.Context, tx *sql.Tx, test string, access ...testcase.WorkspaceEditingAccess) (*workspace.WorkspaceSettings, error) {
	return testcase.LockEditingTest(ctx, tx, test, access...)
}

func (planTests) ReadEditing(ctx context.Context, q core.QueryDB, test, session string) (testcase.EditingSession, error) {
	return testcase.ReadEditing(ctx, q, test, session)
}

func (planTests) RequireEditingDraft(ctx context.Context, tx *sql.Tx, test, session string, access ...testcase.WorkspaceEditingAccess) (testcase.DraftState, testcase.EditingSession, error) {
	return testcase.RequireEditingDraft(ctx, tx, test, session, access...)
}

func (planTests) ReadDraftState(ctx context.Context, q core.QueryDB, test string) (testcase.DraftState, error) {
	return testcase.ReadDraftState(ctx, q, test)
}

func (planTests) SaveComposedRevision(ctx context.Context, tx *sql.Tx, d testcase.DraftState, script, origin string, stages []testcase.Stage) error {
	return testcase.SaveComposedRevision(ctx, tx, d, script, origin, stages)
}

func (planTests) SaveAuthoredModuleRevision(ctx context.Context, tx *sql.Tx, d testcase.DraftState, script string, module *testcase.Module) error {
	return testcase.SaveAuthoredModuleRevision(ctx, tx, d, script, module)
}

func (planTests) ClearDraftSummary(ctx context.Context, tx *sql.Tx, test string) error {
	return testcase.ClearDraftSummary(ctx, tx, test)
}

type planVersions struct{ testcase.PlanStore }

func (planVersions) ReadFrozenVersion(ctx context.Context, q core.QueryDB, test, version string) (testcase.Version, error) {
	return testcase.ReadFrozenVersion(ctx, q, test, version)
}

func (planVersions) ReadPinnedModule(ctx context.Context, q core.QueryDB, workspace, test, version, plan string) (testcase.PinnedModule, error) {
	return readPinnedModule(ctx, q, workspace, test, version, plan)
}

func (planVersions) ResolveModuleDependencies(ctx context.Context, q core.QueryDB, workspace string, stages []testcase.Stage, plans ...string) ([]testcase.VersionDependency, error) {
	return resolveModuleDependencies(ctx, q, workspace, stages, plans...)
}

func (planVersions) PublishBatchVersion(ctx context.Context, tx *sql.Tx, id string, d testcase.DraftState, s testcase.EditingSession, summary, batchHash, bundleHash, description, background, name string, suggestedTags []string) (testcase.Version, error) {
	return testcase.PublishBatchVersion(ctx, tx, id, d, s, summary, batchHash, bundleHash, description, background, name, suggestedTags)
}

type planRuns struct {
	store *Postgres
	run.PlanStore
}

func (planRuns) ReadRun(ctx context.Context, q core.QueryDB, id string) (Run, error) {
	return run.Read(ctx, q, id)
}

func (planRuns) RunReclaimed(ctx context.Context, q core.QueryDB, id string) bool {
	return run.RunReclaimed(ctx, q, id)
}

func (r planRuns) ReadValidationProof(ctx context.Context, tx *sql.Tx, draft testcase.DraftState, lock bool) (testcase.PublicationProof, error) {
	return r.store.RunService.ReadValidationProof(ctx, tx, draft, lock)
}

func (r planRuns) BuildValidationBundle(ctx context.Context, q core.QueryDB, draft testcase.DraftState) (testcase.ValidationBundle, error) {
	return r.store.RunService.BuildValidationBundle(ctx, q, draft)
}

func (r planRuns) ReadArtifactBytes(ctx context.Context, tx *sql.Tx, runID, attempt, name string, limit int64) ([]byte, error) {
	return r.store.RunService.ReadArtifactBytes(ctx, tx, runID, attempt, name, limit)
}

type planAuthors struct {
	store *Postgres
	author.PlanStore
}

func (a planAuthors) PrepareAuthor(ctx context.Context, q core.QueryDB, d testcase.DraftState, input *author.AuthorInput) (*int64, *string, error) {
	return a.store.AuthorService.PrepareAuthor(ctx, q, d, input)
}

func (a planAuthors) EnqueueAuthor(ctx context.Context, tx *sql.Tx, d testcase.DraftState, input author.AuthorInput, bindings ...author.EnqueueBinding) (Run, error) {
	return a.store.AuthorService.EnqueueAuthor(ctx, tx, d, input, bindings...)
}

func (a planAuthors) EnqueueAuthorSnapshot(ctx context.Context, tx *sql.Tx, d testcase.DraftState, input author.AuthorInput, bindings ...author.EnqueueBinding) (Run, error) {
	return a.store.AuthorService.EnqueueAuthorSnapshot(ctx, tx, d, input, bindings...)
}

type planWorkspaces struct{}

func (planWorkspaces) ForTest(ctx context.Context, q core.QueryDB, id string) (workspace.Workspace, error) {
	return workspace.ForTest(ctx, q, id)
}

func (planWorkspaces) LockWorkStatus(ctx context.Context, tx *sql.Tx, id string) (workspace.ArchiveStatus, error) {
	return workspace.LockWorkStatus(ctx, tx, id)
}

func (planWorkspaces) ContextForTest(ctx context.Context, q core.QueryDB, id string) (*workspace.WorkspaceContext, error) {
	return workspace.ContextForTest(ctx, q, id)
}
