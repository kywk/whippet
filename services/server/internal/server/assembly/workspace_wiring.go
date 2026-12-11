package assembly

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/browser"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/corgi"
	"github.com/whippet/whippet/services/server/internal/plan"
	"github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

func (p *services) WithWorkspace(config workspace.Config) *services {
	p.WorkspaceService = workspace.NewService(p.DB, config, p.accessRoles, p.accessAudits, workspaceRunAccess{&p.RunService, &p.Corgi}, p.TestcaseService, workspace.NewWorkService(run.WorkspaceRunStore{}, author.ClaimCancellationStore{}, browser.LifecycleStore{}, workspacePlanWork{&p.PlanService}))
	return p
}

type workspaceRunAccess struct {
	runs    **run.Service
	gateway **corgi.Service
}

func (p workspaceRunAccess) LockWorkspaceRunAttempt(ctx context.Context, tx *sql.Tx, manager, runID, attempt string) (string, error) {
	return run.LockAttempt(ctx, tx, manager, runID, attempt)
}

func (p workspaceRunAccess) CheckWorkspaceCredentialAuthority(ctx context.Context, tx *sql.Tx, run, attempt, manager string) error {
	return (*p.gateway).CheckCredential(ctx, tx, run, attempt, manager)
}

// workspacePlanWork resolves the Plan callback after its service is wired.
type workspacePlanWork struct{ plans **plan.Service }

func (p workspacePlanWork) StopWorkspaceFollowups(ctx context.Context, tx *sql.Tx, id string) error {
	return (*p.plans).StopWorkspaceFollowups(ctx, tx, id)
}

func (p workspaceRunAccess) EnqueueWorkspaceLogin(ctx context.Context, tx *sql.Tx, input workspace.LoginRun) error {
	return (*p.runs).EnqueueWorkspaceLogin(ctx, tx, input)
}

// Workspace ports resolve the service after wiring and share its credential configuration.
type workspaceRef struct{ target **workspace.Service }

func (r workspaceRef) ReadyForWorkspaceLogin() bool {
	return (*r.target).ReadyForWorkspaceLogin()
}

func (r workspaceRef) CredentialTransportProtected() bool {
	return (*r.target).CredentialTransportProtected()
}

func (r workspaceRef) HasSecretVault() bool {
	return (*r.target).SecretVault() != nil
}

func (r workspaceRef) CheckAssignment(ctx context.Context, q core.QueryDB, input workspace.AssignmentScope) (*workspace.LoginVerification, error) {
	return (*r.target).CheckAssignment(ctx, q, input)
}

func (r workspaceRef) Workspace(ctx context.Context, id string) (workspace.Workspace, error) {
	return (*r.target).Workspace(ctx, id)
}

func (r workspaceRef) ResolveBrowserRole(ctx context.Context, tx *sql.Tx, item workspace.Workspace, snapshot *workspace.WorkspaceContext, input workspace.CredentialRequest) (workspace.CredentialValues, string, error) {
	return (*r.target).ResolveBrowserRole(ctx, tx, item, snapshot, input)
}

func (r workspaceRef) OpenAccountSecret(ctx context.Context, q core.QueryDB, id string, binding workspace.LoginBinding) (workspace.CredentialValues, error) {
	return (*r.target).OpenAccountSecret(ctx, q, id, binding)
}

func (r workspaceRef) OpenInterview(ctx context.Context, tx *sql.Tx, id string, revision int, contextRevision int64) (workspace.Workspace, workspace.WorkspaceConversation, error) {
	return (*r.target).OpenInterview(ctx, tx, id, revision, contextRevision)
}

func (r workspaceRef) RecordInterviewRequest(ctx context.Context, tx *sql.Tx, item workspace.Workspace, conversation workspace.WorkspaceConversation, content, id string) error {
	return (*r.target).RecordInterviewRequest(ctx, tx, item, conversation, content, id)
}

func (r workspaceRef) RecordInterviewOutput(ctx context.Context, tx *sql.Tx, item workspace.Workspace, conversation workspace.WorkspaceConversation, runID string, turn *workspace.InterviewTurn, content string, proposal *string, config *workspace.WorkspaceConfig) error {
	return (*r.target).RecordInterviewOutput(ctx, tx, item, conversation, runID, turn, content, proposal, config)
}

func (r workspaceRef) RetireInterviewPrior(ctx context.Context, tx *sql.Tx, turn *workspace.InterviewTurn) error {
	return (*r.target).RetireInterviewPrior(ctx, tx, turn)
}

func (r workspaceRef) InvalidateLoginProposal(ctx context.Context, tx *sql.Tx, id string, proposal *string) error {
	return (*r.target).InvalidateLoginProposal(ctx, tx, id, proposal)
}
