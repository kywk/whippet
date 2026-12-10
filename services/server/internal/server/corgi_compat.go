package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"

	"github.com/whippet/whippet/services/server/internal/agentgateway"
	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/corgi"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

type (
	AgentGatewayConfig           = corgi.AgentGatewayConfig
	GatewayWorkspaceTarget       = corgi.GatewayWorkspaceTarget
	GatewayWorkspaceRouting      = corgi.GatewayWorkspaceRouting
	GatewayWorkspaceConfig       = corgi.GatewayWorkspaceConfig
	GatewayWorkspaceConfigUpdate = corgi.GatewayWorkspaceConfigUpdate
	CompanyAuthorSettings        = corgi.CompanyAuthorSettings
	gatewayDispatch              = corgi.Dispatch
	gatewayAdmission             = corgi.Admission
)

const (
	gatewayAuthorCapability   = corgi.AuthorCapability
	gatewayExternalCapability = corgi.ExternalCapability
)

var (
	errGatewayUnavailable     = corgi.ErrUnavailable
	errGatewayExternalPending = corgi.ErrExternalPending
)

type validationSource struct {
	authorRunID, planID string
	reportPreview       *customReportSettings
}

func (p *Postgres) WithCorgi() *Postgres {
	p.Corgi = corgi.NewService(p.DB, corgi.Dependencies{
		LockWorkspace: func(ctx context.Context, tx *sql.Tx, workspace string) error {
			_, err := workspacedomain.LockWorkStatus(ctx, tx, workspace)
			return err
		},
		RequireActiveWorkspace: workspacedomain.RequireActiveWorkspace,
		Roles:                  p.accessRoles, Tokens: p.accessTokens, Audits: p.accessAudits, Nodes: p.Nodes,
		Vault:  func() *workspacedomain.SecretVault { return p.SecretVault() },
		Author: corgiAuthorCallbacks{p}, Runs: corgiRunCallbacks{p},
	})
	return p
}

func (p *Postgres) ConfigureAgentGateway(config AgentGatewayConfig) error {
	return p.Corgi.Configure(config)
}

func (p *Postgres) RunAgentGateway(ctx context.Context, engine *Engine, log *slog.Logger) {
	p.Corgi.Run(ctx, p.CorgiRuntime(engine), log)
}

func (p *Postgres) CorgiRuntime(engine *Engine) corgi.Runtime {
	if engine == nil {
		return corgi.Runtime{}
	}
	return corgi.Runtime{
		Wake: engine.Wake,
		OpenBrowser: func(ctx context.Context, session string) error {
			lease, err := p.BrowserLeaseBySession(ctx, session)
			if err != nil {
				return err
			}
			return engine.SendBrowserOpen(ctx, lease)
		},
	}
}

func (p *Postgres) ReadCorgiRoute(ctx context.Context, workspace string) (corgi.Route, error) {
	return p.Corgi.ReadRoute(ctx, workspace)
}

func (p *Postgres) ChangeCorgiRoute(ctx context.Context, actor core.Actor, workspace string, args corgi.RouteUpdate) (corgi.Route, error) {
	return p.Corgi.ChangeRoute(ctx, actor, workspace, args)
}

func (p *Postgres) CorgiManagerID() string { return p.Corgi.ManagerID() }

func (p *Postgres) CallCorgiWorker(ctx context.Context, run, attempt, manager, operation string, request corgi.WorkerRequest) (json.RawMessage, error) {
	return p.Corgi.CallWorker(ctx, run, attempt, manager, operation, request, platformServerTool)
}

func (p *Postgres) CheckCorgiWorker(ctx context.Context, run, attempt, manager string) error {
	return p.Corgi.CheckWorker(ctx, run, attempt, manager)
}

func (p *Postgres) gatewayValidationAdmission(ctx context.Context, tx *sql.Tx, workspace string, source validationSource) (*gatewayAdmission, error) {
	return p.Corgi.AdmitValidation(ctx, tx, workspace, corgi.ValidationSource{AuthorRunID: source.authorRunID, PlanID: source.planID})
}

func (p *Postgres) saveGatewayDispatch(ctx context.Context, tx *sql.Tx, admission gatewayAdmission, run, workspace string) error {
	return p.Corgi.SaveDispatch(ctx, tx, admission, run, workspace)
}

func (p *Postgres) saveGatewayBrowser(ctx context.Context, tx *sql.Tx, lease BrowserLease) error {
	return p.Corgi.ReserveBrowser(ctx, tx, lease.SessionID, lease.WorkspaceID, lease.ManagerID, lease.AuthorRunID)
}

func (p *Postgres) gatewayBrowserAction(ctx context.Context, lease BrowserLease) error {
	return p.Corgi.RenewBrowser(ctx, lease.SessionID, lease.WorkspaceID, lease.TokenID)
}

func (p *Postgres) stageGatewayWorkerResult(ctx context.Context, manager, run, attempt string, result Result) (bool, error) {
	return p.Corgi.StageWorkerResult(ctx, manager, run, attempt, result.Status, len(result.LoginVerification) > 0, jsonText(result))
}

func (p *Postgres) gatewayCredentialAllowed(ctx context.Context, tx *sql.Tx, run, attempt, manager string) error {
	return p.Corgi.CheckCredential(ctx, tx, run, attempt, manager)
}

func (p *Postgres) gatewayCallback(ctx context.Context, q queryDB, run, attempt, manager string) (*gatewayDispatch, error) {
	return p.Corgi.Callback(ctx, q, run, attempt, manager)
}

func (p *Postgres) authorizeGatewayTool(ctx context.Context, tx *sql.Tx, d *gatewayDispatch, id, name, digest string, replay bool) error {
	return p.Corgi.AuthorizeTool(ctx, tx, d, id, name, digest, replay)
}

type corgiAuthorCallbacks struct{ store *Postgres }

func (a corgiAuthorCallbacks) FreezeAssignment(assignment agentgateway.Assignment, raw, source string) (any, error) {
	var input *AuthorInput
	if assignment.Harness != "" || assignment.DomainInstructions != "" || assignment.Skills != nil {
		run := Assignment{Run: Run{Kind: "author"}}
		if decodeAssignmentAuthor(&run, raw) == nil {
			input = run.Author
		}
	}
	frozen, err := freezeGatewayAuthor(assignment, input)
	if frozen == nil {
		return nil, err
	}
	frozen.SourceSHA256 = source
	return jsonText(frozen), err
}

func (a corgiAuthorCallbacks) AssignmentPolicy(ctx context.Context, q core.QueryDB, active corgi.ActiveRun) (corgi.ToolPolicy, error) {
	var assignment Assignment
	assignment.ID, assignment.Kind, assignment.WorkspaceID, assignment.Status = active.ID, active.Kind, active.WorkspaceID, active.Status
	var rawAuthor, scope []byte
	if err := q.QueryRowContext(ctx, `SELECT author_payload,workspace_context,scope_proposal_id,script_origin FROM runs WHERE id=$1`, active.ID).
		Scan(&rawAuthor, &scope, &assignment.scopeProposalID, &assignment.ScriptOrigin); err != nil {
		return corgi.ToolPolicy{}, err
	}
	if err := decodeAssignmentAuthor(&assignment, string(rawAuthor)); err != nil {
		return corgi.ToolPolicy{}, err
	}
	workspaceContext, err := workspacedomain.DecodeContext(scope)
	if err != nil {
		return corgi.ToolPolicy{}, err
	}
	assignment.WorkspaceContext = workspaceContext
	if err = a.store.assignmentAllowed(ctx, q, &assignment); err != nil {
		return corgi.ToolPolicy{}, err
	}
	if assignment.Author == nil {
		return corgi.ToolPolicy{}, nil
	}
	policy := author.CorgiToolBudget(assignment.Author.Budget)
	policy.AllowedTools = assignment.Author.AllowedTools
	return policy, nil
}

func (a corgiAuthorCallbacks) CompleteManaged(ctx context.Context, c corgi.Completion, status string, lock func(*sql.Tx) (string, error), finish func(*sql.Tx) error) error {
	if c.TestID == nil {
		return a.store.CompleteWorkspaceAuthorWith(ctx, c.WorkspaceID, c.RunID, c.AttemptID, author.CompletionResult{Status: status}, lock, nil, finish)
	}
	return a.store.CompleteAuthorWith(ctx, *c.TestID, c.RunID, c.AttemptID, author.CompletionResult{Status: status}, lock, nil, finish)
}

func (a corgiAuthorCallbacks) BindExternal(ctx context.Context, tx *sql.Tx, token core.AgentToken, request, run string, raw []byte) error {
	_, err := a.store.ClaimExternalRunInTx(ctx, tx, token, request, run, raw, true)
	return err
}

func (a corgiAuthorCallbacks) ReadExternalClaim(ctx context.Context, q core.QueryDB, run, token string) (corgi.ExternalClaim, error) {
	claim, err := author.ReadExternalClaim(ctx, q, run, token)
	return author.CorgiClaim(claim), err
}

func (a corgiAuthorCallbacks) LockExternalClaim(ctx context.Context, tx *sql.Tx, token core.AgentToken, run, attempt, lease string) (corgi.ExternalClaim, error) {
	claim, err := a.store.LockExternalClaim(ctx, tx, token, run, attempt, lease)
	return author.CorgiClaim(claim), err
}

func (a corgiAuthorCallbacks) CheckExternalLive(ctx context.Context, tx *sql.Tx, claim corgi.ExternalClaim) error {
	return a.store.ExternalLive(ctx, tx, externalClaim{
		RunID: claim.RunID, WorkspaceID: claim.WorkspaceID, AttemptID: claim.AttemptID,
		LeaseID: claim.LeaseID, TokenID: claim.TokenID, State: claim.State,
		ExpiresAt: claim.ExpiresAt, DeadlineAt: claim.DeadlineAt, ContextRevision: claim.ContextRevision,
	})
}

func (a corgiAuthorCallbacks) CompleteExternal(ctx context.Context, token core.AgentToken, run, attempt, lease, submit string, raw []byte) error {
	_, err := a.store.CompleteExternalAuthor(ctx, token, run, attempt, lease, submit, raw, true)
	return err
}
