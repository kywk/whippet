package server

import (
	"context"
	"database/sql"
	"net/http"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/corgi"
	"github.com/whippet/whippet/services/server/internal/mcp"
	"github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

type mcpService interface {
	Handler(mcp.HTTPConfig) http.Handler
}

func (a *API) mcpHandler() http.Handler {
	if a.mcpService == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			writeError(w, http.StatusServiceUnavailable, "disabled", "MCP unavailable")
		})
	}
	return a.mcpService.Handler(mcp.HTTPConfig{AdminToken: a.adminToken, ManagerToken: a.token, PublicOrigin: a.publicOrigin})
}

func newMCPService(p *Postgres, engine *Engine) *mcp.Service {
	deps := mcp.Dependencies{
		Agents: p.Service, Tokens: p.accessTokens,
		Workspaces: mcpWorkspaces{p.WorkspaceService}, Tests: mcpTests{p.TestcaseService}, Plans: mcpPlanStore{plans: p.PlanService},
		Runs: mcpRuns{p}, Reports: p.customReports.authoring, Gateway: mcpGateway{},
		Author: mcpAuthor{p}, Browser: p.BrowserService,
	}
	if engine != nil {
		deps.Runtime = mcpBrowserRuntime{engine}
	}
	return mcp.NewService(p.DB, deps)
}

type mcpBrowserRuntime struct{ *Engine }

func (r mcpBrowserRuntime) WorkspaceBrowserEndpoint(ctx context.Context, id string) (string, string, bool) {
	return r.workspaceBrowserEndpoint(ctx, id)
}

type mcpWorkspaces struct{ *WorkspaceService }

func (mcpWorkspaces) LockWorkStatus(ctx context.Context, tx *sql.Tx, id string) (workspace.ArchiveStatus, error) {
	return workspace.LockWorkStatus(ctx, tx, id)
}

func (mcpWorkspaces) RequireConfirmedScope(ctx context.Context, tx *sql.Tx, id string) error {
	return workspace.RequireConfirmedScope(ctx, tx, id)
}

func (mcpWorkspaces) AuthorizationRevision(ctx context.Context, q core.QueryDB, id string) (int64, error) {
	return workspace.AuthorizationRevision(ctx, q, id)
}

type mcpTests struct{ *TestcaseService }

func (mcpTests) InsertPlatformTest(ctx context.Context, q core.QueryDB, workspace, name, description, kind string, slug *string) (testcase.Test, error) {
	return testcase.InsertPlatformTest(ctx, q, workspace, name, description, kind, slug)
}

func (mcpTests) RequireTestOwner(ctx context.Context, q core.QueryDB, id, workspace string) error {
	return testcase.RequireTestOwner(ctx, q, id, workspace)
}

func (mcpTests) RequireEditingDraft(ctx context.Context, tx *sql.Tx, test, session string, access ...testcase.WorkspaceEditingAccess) (testcase.DraftState, testcase.EditingSession, error) {
	return testcase.RequireEditingDraft(ctx, tx, test, session, access...)
}

func (mcpTests) TestKind(ctx context.Context, q core.QueryDB, id string) (string, error) {
	return testcase.TestKind(ctx, q, id)
}

func (mcpTests) ReadWorkspaceTest(ctx context.Context, q core.QueryDB, id, workspace string) (testcase.Test, error) {
	return testcase.ReadWorkspaceTest(ctx, q, id, workspace)
}

func (mcpTests) ReadDraftState(ctx context.Context, q core.QueryDB, id string) (testcase.DraftState, error) {
	return testcase.ReadDraftState(ctx, q, id)
}

func (mcpTests) ReadEditingStatus(ctx context.Context, q core.QueryDB, test, session string) (string, int64, error) {
	return testcase.ReadEditingStatus(ctx, q, test, session)
}

func (mcpTests) SearchToolCatalog(ctx context.Context, tx *sql.Tx, workspace string, args []byte) (any, error) {
	return author.SearchToolCatalog(ctx, tx, workspace, args)
}

type mcpRuns struct{ *Postgres }

func (r mcpRuns) EnqueueValidation(ctx context.Context, tx *sql.Tx, draft testcase.DraftState) (string, error) {
	job, err := r.enqueueValidation(ctx, tx, draft, validationSource{})
	return job.ID, err
}

func (mcpRuns) DraftValidationStatus(ctx context.Context, q core.QueryDB, id, test string, revision int) (string, error) {
	return run.DraftValidationStatus(ctx, q, id, test, revision)
}

func (mcpRuns) CheckValidationReplay(ctx context.Context, q core.QueryDB, id, workspace string) error {
	return run.CheckValidationReplay(ctx, q, id, workspace)
}

func (mcpRuns) CurrentDraftValidation(ctx context.Context, q core.QueryDB, id, test string, revision int, workspace string) (string, string, error) {
	return run.CurrentDraftValidation(ctx, q, id, test, revision, workspace)
}

type mcpGateway struct{}

func (mcpGateway) ExternalClaimPending(ctx context.Context, q core.QueryDB, token string) (bool, error) {
	return corgi.ExternalClaimPending(ctx, q, token)
}

func (mcpGateway) ReserveExternal(ctx context.Context, q core.Execer, run, token, request string) error {
	return corgi.ReserveExternal(ctx, q, run, token, request)
}

func (mcpGateway) HasActiveExternalReservation(ctx context.Context, q core.QueryDB, run, token string) (bool, error) {
	return corgi.HasActiveExternalReservation(ctx, q, run, token)
}

func (mcpGateway) ExternalRunAuthorizationRevision(ctx context.Context, q core.QueryDB, run, workspace string) (int64, error) {
	return corgi.ExternalRunAuthorizationRevision(ctx, q, run, workspace)
}

type mcpAuthor struct{ *Postgres }

func (a mcpAuthor) StartExternalAuthor(ctx context.Context, tx *sql.Tx, draft testcase.DraftState, session testcase.EditingSession, instruction string) (string, error) {
	submission, err := a.CreateAuthorInTxForEngine(ctx, tx, draft, session, instruction, "external")
	return submission.Run.ID, err
}

func (mcpAuthor) HasActiveExternalClaim(ctx context.Context, q core.QueryDB, token string) (bool, error) {
	return author.HasActiveExternalClaim(ctx, q, token)
}

func (mcpAuthor) ReadScopedExternalClaim(ctx context.Context, q core.QueryDB, run, token, workspace string) (author.ExternalClaim, error) {
	return author.ReadScopedExternalClaim(ctx, q, run, token, workspace)
}

func (a mcpAuthor) RenewExternalClaim(ctx context.Context, q core.QueryDB, claim author.ExternalClaim) error {
	dispatch, err := a.ExternalGatewayAuthority(ctx, q, claim, nil)
	if err != nil {
		return err
	}
	return a.Corgi.RenewExternal(ctx, dispatch)
}

func (a mcpAuthor) ReadExternalTask(ctx context.Context, claim author.ExternalClaim) (author.ExternalTask, error) {
	return a.ExternalTask(ctx, a.DB, claim)
}
