package assembly

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/browser"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/run"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func (p *services) WithAuthor() *services {
	p.AuthorService = author.NewService(p.DB, author.Dependencies[run.Run]{
		Tests: authorTests{p.TestcaseService}, Runs: authorRuns{&p.RunService, p.enqueueValidation}, Workspaces: authorWorkspace{workspaceRef{&p.WorkspaceService}}, Gateway: authorGateway{p.Corgi}, Managed: p.managedAuthorDep(), Tokens: p.accessTokens,
		Plans: p.PlanService, Reports: authorReports{&p.customReports}, Browser: authorBrowserLeases{},
		MessageActor:  messageActor,
		AuthorIntent:  func() author.AuthorIntentGate { return p.AuthorIntent },
		NewTestReview: func() author.NewTestReviewGate { return p.NewTestReview },
	})
	p.AssignmentService = run.NewAssignmentService(p.DB, workspaceRef{&p.WorkspaceService}, p.AuthorService)
	return p
}

type authorWorkspace struct{ workspaceRef }

type authorBrowserLeases struct{ browser.LifecycleStore }

func (authorBrowserLeases) Snapshot(ctx context.Context, q core.QueryDB, workspace workspacedomain.Workspace, token, run string, session *string) (*workspacedomain.WorkspaceContext, error) {
	return browser.ExternalBrowserSnapshot(ctx, q, workspace, token, run, session)
}

func messageActor(ctx context.Context, tx *sql.Tx, w, id string, settings bool) (context.Context, error) {
	actor := core.Actor{User: core.PlatformUser{ID: id}}
	roles := access.RoleStore{}
	role, err := roles.LockActorSiteRole(ctx, tx, actor)
	if err != nil {
		return ctx, err
	}
	actor.User.Role = role
	lock := "FOR SHARE"
	if settings {
		lock = "FOR UPDATE"
	}
	if _, err = tx.ExecContext(ctx, "SELECT id FROM workspaces WHERE id=$1 "+lock, w); err != nil {
		return ctx, err
	}
	member, err := roles.ReadMemberRole(ctx, tx, w, id)
	if err != nil {
		return ctx, err
	}
	permissions := access.PermissionsForWorkspace(role, member)
	op := core.UseTests
	if settings {
		op = core.ManageSettings
	}
	if !access.AllowsWorkspace(permissions, op) {
		return ctx, core.ErrForbidden
	}
	return core.WithWorkspaceGrant(core.WithActor(ctx, actor), core.WorkspaceGrant{WorkspaceID: w, Operation: op, Permissions: permissions}), nil
}
