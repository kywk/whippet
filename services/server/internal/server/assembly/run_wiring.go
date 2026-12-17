package assembly

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/whippet/whippet/services/server/internal/access/audit"
	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/browser"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/corgi"
	"github.com/whippet/whippet/services/server/internal/plan"
	"github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

func (p *services) WithRun(artifacts run.ArtifactStorage) *services {
	p.Artifacts = artifacts
	cancel := runCancellation{&p.accessAudits}
	complete := runCompletion{&p.Corgi, &p.AuthorService, &p.WorkspaceService, &p.PlanService}
	p.RunService = run.NewService(p.DB, artifacts, runTestcases{&p.TestcaseService}, runWorkspaces{&p.WorkspaceService}, cancel, complete, author.ValidateModuleArguments)
	p.RunService.WithReleaseDelegation(func(ctx context.Context, tx *sql.Tx, workspaceID, runID string) error {
		if p.AgentRouter == nil {
			return nil
		}
		dv := run.DelegatedValidation{Router: p.AgentRouter}
		instance, ok, err := dv.PickStage(ctx, tx, workspaceID, "release_run")
		if err != nil || !ok {
			return err
		}
		return dv.Issue(ctx, tx, runID, instance)
	})
	p.withCustomReport()
	return p
}

type runTestcases struct{ tests **testcase.Service }

func (s runTestcases) Test(ctx context.Context, id string) (testcase.Test, error) {
	return (*s.tests).Test(ctx, id)
}

func (s runTestcases) RequireHistoryTest(ctx context.Context, id string) error {
	return (*s.tests).RequireHistoryTest(ctx, id)
}

func (s runTestcases) CheckHistoryEditingSession(ctx context.Context, testID, sessionID string) error {
	return (*s.tests).CheckHistoryEditingSession(ctx, testID, sessionID)
}

func (runTestcases) LockForRun(ctx context.Context, tx *sql.Tx, id string) (*workspace.WorkspaceSettings, error) {
	return testcase.LockEditingTest(ctx, tx, id)
}

func (runTestcases) VersionForRun(ctx context.Context, q core.QueryDB, testID, versionID string) (testcase.Version, error) {
	return testcase.ReadVersionForRun(ctx, q, testID, versionID)
}

func (runTestcases) PublishedBundleHash(ctx context.Context, q core.QueryDB, id string) (*string, error) {
	return testcase.ReadPublishedBundleHash(ctx, q, id)
}

func (runTestcases) PublishedTestKind(ctx context.Context, q core.QueryDB, id string) (string, error) {
	return testcase.ReadPublishedTestKind(ctx, q, id)
}

type runWorkspaces struct{ workspaces **workspace.Service }

func (s runWorkspaces) LockSettings(ctx context.Context, tx *sql.Tx, id string) (workspace.Workspace, *string, error) {
	return (*s.workspaces).LockSettings(ctx, tx, id)
}

func (runWorkspaces) ForTest(ctx context.Context, q core.QueryDB, id string) (workspace.Workspace, error) {
	return workspace.ForTest(ctx, q, id)
}

func (runWorkspaces) LockWorkStatus(ctx context.Context, tx *sql.Tx, id string) (workspace.ArchiveStatus, error) {
	return workspace.LockWorkStatus(ctx, tx, id)
}

type runCancellation struct{ audits *transactionAuditAppender }

func (runCancellation) CancelExternalClaim(ctx context.Context, tx *sql.Tx, id string) error {
	return (author.ClaimCancellationStore{}).CancelRunClaim(ctx, tx, id)
}

func (runCancellation) CloseRunBrowserLeases(ctx context.Context, tx *sql.Tx, id string) error {
	return (browser.LifecycleStore{}).CloseForAuthorRun(ctx, tx, id)
}

func (h runCancellation) Append(ctx context.Context, exec core.Execer, entry audit.Entry, outcome string, code *string) error {
	return (*h.audits).Append(ctx, exec, entry, outcome, code)
}

type runCompletion struct {
	gateway    **corgi.Service
	authoring  **author.Service[run.Run]
	workspaces **workspace.Service
	plans      **plan.Service
}

func (h runCompletion) StageGatewayWorkerResult(ctx context.Context, managerID, runID, attemptID string, result run.Result) (bool, error) {
	return (*h.gateway).StageWorkerResult(ctx, managerID, runID, attemptID, result.Status, len(result.LoginVerification) > 0, core.JSONText(result))
}

func (h runCompletion) CompleteAuthor(ctx context.Context, testID, managerID, runID, attemptID string, result run.Result) error {
	return (*h.authoring).CompleteAuthor(ctx, testID, managerID, runID, attemptID, author.CompletionResult{Status: result.Status, Error: result.Error})
}

func (h runCompletion) CompleteWorkspaceAuthor(ctx context.Context, workspaceID, managerID, runID, attemptID string, result run.Result) error {
	return (*h.authoring).CompleteWorkspaceAuthor(ctx, workspaceID, managerID, runID, attemptID, author.CompletionResult{Status: result.Status, Error: result.Error})
}

func (h runCompletion) CompleteWorkspaceLogin(ctx context.Context, workspaceID, managerID, runID, attemptID string, incoming run.Result) error {
	result := workspace.LoginResult{
		LoginVerification: incoming.LoginVerification, ShapeInvalid: incoming.LoginShapeInvalid,
		TargetOrigin: incoming.TargetOrigin, Assertion: incoming.Assertion, Status: incoming.Status, Error: incoming.Error,
	}
	if incoming.Retest != nil {
		result.Retest, _ = json.Marshal(incoming.Retest)
	}
	return (*h.workspaces).CompleteWorkspaceLogin(ctx, workspaceID, managerID, runID, attemptID, result)
}

func (h runCompletion) RefreshPlanOutcomes(ctx context.Context, testID string) error {
	return (*h.plans).RefreshOutcomes(ctx, testID)
}
