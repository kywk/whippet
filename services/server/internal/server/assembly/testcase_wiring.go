package assembly

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

func (p *services) WithTestcase() *services {
	p.TestcaseService = testcase.NewService(p.DB, testcaseWorkspace{}, testcaseRuns{&p.RunService}, p.admitTestcaseValidation, testcaseAuthor{&p.AuthorService}, p.modulePublicationEvidence, p.customReportForPublication, author.ValidateModuleArguments)
	return p
}

type testcaseWorkspace struct{}

func (testcaseWorkspace) ForTest(ctx context.Context, q core.QueryDB, id string) (workspace.Workspace, error) {
	return workspace.ForTest(ctx, q, id)
}

func (testcaseWorkspace) ContextForTest(ctx context.Context, q core.QueryDB, id string) (*workspace.WorkspaceContext, error) {
	return workspace.ContextForTest(ctx, q, id)
}

func (testcaseWorkspace) CurrentWorkspace(ctx context.Context, q core.QueryDB, id string, secrets bool) (workspace.Workspace, error) {
	w, proposal, err := workspace.ReadCore(ctx, q, id, false)
	if err != nil {
		return workspace.Workspace{}, err
	}
	return workspace.FillWorkspace(ctx, q, w, proposal, secrets)
}

func (testcaseWorkspace) RequireActiveWorkspace(ctx context.Context, tx *sql.Tx, id string) error {
	return workspace.RequireActiveWorkspace(ctx, tx, id)
}

type testcaseAuthor struct{ authoring **author.Service[run.Run] }

func (a testcaseAuthor) StartReplacementAuthor(ctx context.Context, tx *sql.Tx, draft testcase.DraftState, session testcase.EditingSession, prompt string) error {
	_, err := (*a.authoring).CreateAuthorInTx(ctx, tx, draft, session, prompt)
	return err
}

func (a testcaseAuthor) ReadEditingSummary(ctx context.Context, q core.QueryDB, session testcase.EditingSession, draft testcase.DraftState) (*testcase.EditingSummary, error) {
	return (*a.authoring).ReadEditingSummary(ctx, q, session, draft)
}

func (a testcaseAuthor) AcceptedSummary(ctx context.Context, tx *sql.Tx, session testcase.EditingSession, draft testcase.DraftState, id string, proof testcase.PublicationProof) (testcase.PublicationSummary, error) {
	output, err := (*a.authoring).AcceptedSummary(ctx, tx, session, draft, id, proof)
	return testcase.PublicationSummary{
		Description: output.Description, BackgroundSummary: output.BackgroundSummary,
		Name: output.Name, SuggestedTags: output.SuggestedTags,
	}, err
}

func (p *services) modulePublicationEvidence(ctx context.Context, tx *sql.Tx, d testcase.DraftState) (string, error) {
	_, hash, err := p.PlanService.BatchEvidence(ctx, tx, d)
	return hash, err
}

func validateModule(m *testcase.Module, slug string) error {
	return testcase.ValidateModule(m, slug, author.ValidateModuleArguments)
}

func readPinnedModule(ctx context.Context, q core.QueryDB, workspace, test, version, plan string) (testcase.PinnedModule, error) {
	return testcase.ReadPinnedModule(ctx, q, workspace, test, version, plan, author.ValidateModuleArguments, func(m testcase.PinnedModule) (string, error) {
		return run.ModuleBundleHash(&m.Module, m.Script, m.Origin, author.ValidateModuleArguments)
	})
}

func resolveModuleDependencies(ctx context.Context, q core.QueryDB, workspace string, stages []testcase.Stage, planIDs ...string) ([]testcase.VersionDependency, error) {
	return testcase.ResolveModuleDependencies(ctx, q, readPinnedModule, workspace, stages, planIDs...)
}

func (testcaseAuthor) ReplacementPrompt(ctx context.Context, tx *sql.Tx, session testcase.EditingSession, replyID string, revision int) (string, error) {
	return author.ReplacementPrompt(ctx, tx, session, replyID, revision)
}

func (testcaseAuthor) CreateEditingConversation(ctx context.Context, tx *sql.Tx, testID, sessionID, conversationID string) error {
	return author.CreateEditingConversation(ctx, tx, testID, sessionID, conversationID)
}
