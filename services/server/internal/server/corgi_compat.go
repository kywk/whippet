package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"

	"github.com/whippet/whippet/services/server/internal/agentgateway"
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

func (p *Postgres) gatewayAuthorAdmission(ctx context.Context, tx *sql.Tx, workspace, actorID string) (*gatewayAdmission, error) {
	return p.Corgi.AdmitAuthor(ctx, tx, workspace, actorID)
}

func (p *Postgres) saveGatewayAuthor(ctx context.Context, tx *sql.Tx, admission *gatewayAdmission, runID, workspace string, input AuthorInput) error {
	if admission == nil {
		return errGatewayUnavailable
	}
	if input.Budget == nil || admission.UsesAuthorRuntime() && !validAuthorRuntime(input.Runtime) {
		return ErrSkillUnavailable
	}
	return p.Corgi.SaveDispatch(ctx, tx, *admission, runID, workspace)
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
	var author, scope []byte
	if err := q.QueryRowContext(ctx, `SELECT author_payload,workspace_context,scope_proposal_id,script_origin FROM runs WHERE id=$1`, active.ID).
		Scan(&author, &scope, &assignment.scopeProposalID, &assignment.ScriptOrigin); err != nil {
		return corgi.ToolPolicy{}, err
	}
	if err := decodeAssignmentAuthor(&assignment, string(author)); err != nil {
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
	policy := corgiToolBudget(assignment.Author.Budget)
	policy.AllowedTools = assignment.Author.AllowedTools
	return policy, nil
}

func corgiToolBudget(budget *AuthorBudget) corgi.ToolPolicy {
	if budget == nil {
		return corgi.ToolPolicy{}
	}
	return corgi.ToolPolicy{HasBudget: true, MaxToolCalls: budget.MaxToolCalls, MaxOutputTokens: budget.effectiveMaxOutputTokens()}
}

func (a corgiAuthorCallbacks) CompleteManaged(ctx context.Context, c corgi.Completion, status string, lock func(*sql.Tx) (string, error), finish func(*sql.Tx) error) error {
	if c.TestID == nil {
		return a.store.completeWorkspaceAuthorWith(ctx, c.WorkspaceID, c.RunID, c.AttemptID, Result{Status: status}, lock, nil, finish)
	}
	return a.store.completeAuthorWith(ctx, *c.TestID, c.RunID, c.AttemptID, Result{Status: status}, lock, nil, finish)
}

func (a corgiAuthorCallbacks) BindExternal(ctx context.Context, tx *sql.Tx, token core.AgentToken, request, run string, raw []byte) error {
	_, err := a.store.claimExternalRunInTx(ctx, tx, token, request, run, raw, true)
	return err
}

func (a corgiAuthorCallbacks) ReadExternalClaim(ctx context.Context, q core.QueryDB, run, token string) (corgi.ExternalClaim, error) {
	if token == "" {
		claim, err := scanExternalClaim(q.QueryRowContext(ctx, `SELECT `+externalClaimColumns+` FROM external_author_claims WHERE run_id=$1`, run))
		return corgiClaim(claim), err
	}
	claim, err := scanExternalClaim(q.QueryRowContext(ctx, `SELECT `+externalClaimColumns+` FROM external_author_claims WHERE run_id=$1 AND token_id=$2`, run, token))
	return corgiClaim(claim), err
}

func (a corgiAuthorCallbacks) LockExternalClaim(ctx context.Context, tx *sql.Tx, token core.AgentToken, run, attempt, lease string) (corgi.ExternalClaim, error) {
	claim, err := a.store.lockExternalClaim(ctx, tx, token, run, attempt, lease)
	return corgiClaim(claim), err
}

func (a corgiAuthorCallbacks) CheckExternalLive(ctx context.Context, tx *sql.Tx, claim corgi.ExternalClaim) error {
	return a.store.externalLive(ctx, tx, externalClaim{
		RunID: claim.RunID, WorkspaceID: claim.WorkspaceID, AttemptID: claim.AttemptID,
		LeaseID: claim.LeaseID, TokenID: claim.TokenID, State: claim.State,
		ExpiresAt: claim.ExpiresAt, DeadlineAt: claim.DeadlineAt, ContextRevision: claim.ContextRevision,
	})
}

func (a corgiAuthorCallbacks) CompleteExternal(ctx context.Context, token core.AgentToken, run, attempt, lease, submit string, raw []byte) error {
	_, err := a.store.completeExternalAuthor(ctx, token, run, attempt, lease, submit, raw, true)
	return err
}

func corgiClaim(c externalClaim) corgi.ExternalClaim {
	return corgi.ExternalClaim{
		RunID: c.RunID, WorkspaceID: c.WorkspaceID, AttemptID: c.AttemptID, LeaseID: c.LeaseID, TokenID: c.TokenID, State: c.State,
		AllowedTools: c.AllowedTools, ExpiresAt: c.ExpiresAt, DeadlineAt: c.DeadlineAt, ContextRevision: c.ContextRevision,
	}
}

func (p *Postgres) externalGatewayAuthority(ctx context.Context, q queryDB, claim externalClaim, budget *AuthorBudget) (*gatewayDispatch, error) {
	return p.Corgi.ExternalAuthority(ctx, q, corgiClaim(claim), corgiToolBudget(budget))
}

func (p *Postgres) renewExternalGateway(ctx context.Context, d *gatewayDispatch) error {
	return p.Corgi.RenewExternal(ctx, d)
}

func (p *Postgres) claimExternalGatewayAuthor(ctx context.Context, token AgentToken, run, reservedRequest, request string) (*ExternalTask, error) {
	task, err := p.claimExternalGateway(ctx, token, reservedRequest, run)
	if err != nil || task == nil {
		return task, err
	}
	if err := corgi.RecordExternalClaimReceipt(ctx, p.DB, run, token.ID, request); err != nil {
		return nil, err
	}
	return task, nil
}

func (p *Postgres) claimExternalGateway(ctx context.Context, token AgentToken, request, run string) (*ExternalTask, error) {
	ctx, cancel := corgi.CallContext(ctx)
	defer cancel()
	bound, err := p.Corgi.ClaimExternal(ctx, token, request, run)
	if err != nil || !bound {
		return nil, err
	}
	claim, err := scanExternalClaim(p.DB.QueryRowContext(ctx, `SELECT `+externalClaimColumns+` FROM external_author_claims WHERE run_id=$1 AND token_id=$2 AND request_id=$3`, run, token.ID, request))
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	task, err := p.externalTask(ctx, p.DB, claim)
	return &task, err
}

func (p *Postgres) stageExternalGateway(ctx context.Context, token AgentToken, run, attempt, lease, submit string, raw []byte) (ExternalSubmitResult, error) {
	if _, err := p.validateExternalAuthorSubmission(ctx, token, run, raw); err != nil {
		return ExternalSubmitResult{}, err
	}
	hash, err := externalOutputHash(raw)
	if err != nil {
		return ExternalSubmitResult{}, err
	}
	if err := p.Corgi.StageExternal(ctx, token, run, attempt, lease, submit, raw, hash); err != nil {
		return ExternalSubmitResult{}, err
	}
	return p.completeExternalAuthor(ctx, token, run, attempt, lease, submit, raw, true)
}
