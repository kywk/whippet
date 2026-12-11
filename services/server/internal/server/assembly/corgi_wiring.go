package assembly

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/agentgateway"
	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/browser"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/corgi"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/server"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

type validationSource struct {
	authorRunID, planID string
	reportPreview       *rundomain.CustomReportSettings
}

func (p *services) WithCorgi() *services {
	p.Corgi = corgi.NewService(p.DB, corgi.Dependencies{
		Browser: browser.LifecycleStore{},
		LockWorkspace: func(ctx context.Context, tx *sql.Tx, workspace string) error {
			_, err := workspacedomain.LockWorkStatus(ctx, tx, workspace)
			return err
		},
		RequireActiveWorkspace: workspacedomain.RequireActiveWorkspace,
		Roles:                  p.accessRoles, Tokens: p.accessTokens, Audits: p.accessAudits, Nodes: p.Nodes,
		Vault:  func() *workspacedomain.SecretVault { return p.WorkspaceService.SecretVault() },
		Author: corgiAuthorCallbacks{&p.AuthorService, &p.AssignmentService}, Runs: corgiRunCallbacks{&p.RunService, &p.PlanService},
	})
	return p
}

type corgiBrowserLeases interface {
	BrowserLeaseBySession(context.Context, string) (browser.BrowserLease, error)
}

func corgiRuntime(leases corgiBrowserLeases, engine *server.Engine) corgi.Runtime {
	if engine == nil {
		return corgi.Runtime{}
	}
	return corgi.Runtime{
		Wake: engine.Wake,
		OpenBrowser: func(ctx context.Context, session string) error {
			lease, err := leases.BrowserLeaseBySession(ctx, session)
			if err != nil {
				return err
			}
			return engine.SendBrowserOpen(ctx, lease)
		},
	}
}

func (p *services) gatewayValidationAdmission(ctx context.Context, tx *sql.Tx, workspace string, source validationSource) (*corgi.Admission, error) {
	return p.Corgi.AdmitValidation(ctx, tx, workspace, corgi.ValidationSource{AuthorRunID: source.authorRunID, PlanID: source.planID})
}

type corgiAuthorCallbacks struct {
	authoring   **author.Service[rundomain.Run]
	assignments **rundomain.AssignmentService
}

func (a corgiAuthorCallbacks) FreezeAssignment(assignment agentgateway.Assignment, raw, source string) (any, error) {
	var input *author.AuthorInput
	if assignment.Harness != "" || assignment.DomainInstructions != "" || assignment.Skills != nil {
		candidate := rundomain.Assignment{Run: rundomain.Run{Kind: "author"}}
		if rundomain.DecodeAssignmentAuthor(&candidate, raw) == nil {
			input = candidate.Author
		}
	}
	frozen, err := author.FreezeGatewayAuthor(assignment, input)
	if frozen == nil {
		return nil, err
	}
	frozen.SourceSHA256 = source
	return core.JSONText(frozen), err
}

func (a corgiAuthorCallbacks) AssignmentPolicy(ctx context.Context, q core.QueryDB, active corgi.ActiveRun) (corgi.ToolPolicy, error) {
	var assignment rundomain.Assignment
	assignment.ID, assignment.Kind, assignment.WorkspaceID, assignment.Status = active.ID, active.Kind, active.WorkspaceID, active.Status
	rawAuthor, scope, proposal, origin, err := author.LoadDispatchInput(ctx, q, active.ID)
	if err != nil {
		return corgi.ToolPolicy{}, err
	}
	assignment.ScopeProposalID, assignment.ScriptOrigin = proposal, origin
	if err := rundomain.DecodeAssignmentAuthor(&assignment, string(rawAuthor)); err != nil {
		return corgi.ToolPolicy{}, err
	}
	workspaceContext, err := workspacedomain.DecodeContext(scope)
	if err != nil {
		return corgi.ToolPolicy{}, err
	}
	assignment.WorkspaceContext = workspaceContext
	if err = (*a.assignments).CheckAssignment(ctx, q, &assignment); err != nil {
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
		return (*a.authoring).CompleteWorkspaceAuthorWith(ctx, c.WorkspaceID, c.RunID, c.AttemptID, author.CompletionResult{Status: status}, lock, nil, finish)
	}
	return (*a.authoring).CompleteAuthorWith(ctx, *c.TestID, c.RunID, c.AttemptID, author.CompletionResult{Status: status}, lock, nil, finish)
}

func (a corgiAuthorCallbacks) BindExternal(ctx context.Context, tx *sql.Tx, token core.AgentToken, request, run string, raw []byte) error {
	_, err := (*a.authoring).ClaimExternalRunInTx(ctx, tx, token, request, run, raw, true)
	return err
}

func (a corgiAuthorCallbacks) ReadExternalClaim(ctx context.Context, q core.QueryDB, run, token string) (corgi.ExternalClaim, error) {
	claim, err := author.ReadExternalClaim(ctx, q, run, token)
	return author.CorgiClaim(claim), err
}

func (a corgiAuthorCallbacks) LockExternalClaim(ctx context.Context, tx *sql.Tx, token core.AgentToken, run, attempt, lease string) (corgi.ExternalClaim, error) {
	claim, err := (*a.authoring).LockExternalClaim(ctx, tx, token, run, attempt, lease)
	return author.CorgiClaim(claim), err
}

func (a corgiAuthorCallbacks) CheckExternalLive(ctx context.Context, tx *sql.Tx, claim corgi.ExternalClaim) error {
	return (*a.authoring).ExternalLive(ctx, tx, author.ExternalClaim{
		RunID: claim.RunID, WorkspaceID: claim.WorkspaceID, AttemptID: claim.AttemptID,
		LeaseID: claim.LeaseID, TokenID: claim.TokenID, State: claim.State,
		ExpiresAt: claim.ExpiresAt, DeadlineAt: claim.DeadlineAt, ContextRevision: claim.ContextRevision,
	})
}

func (a corgiAuthorCallbacks) CompleteExternal(ctx context.Context, token core.AgentToken, run, attempt, lease, submit string, raw []byte) error {
	_, err := (*a.authoring).CompleteExternalAuthor(ctx, token, run, attempt, lease, submit, raw, true)
	return err
}
