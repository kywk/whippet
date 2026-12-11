package assembly

import (
	"context"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/browser"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/run"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func (p *services) WithAuthor() *services {
	p.AuthorService = author.NewService(p.DB, author.Dependencies[run.Run]{
		Tests: authorTests{p.TestcaseService}, Runs: authorRuns{&p.RunService, p.enqueueValidation}, Workspaces: authorWorkspace{workspaceRef{&p.WorkspaceService}}, Gateway: authorGateway{p.Corgi}, Tokens: p.accessTokens,
		Plans: p.PlanService, Reports: authorReports{&p.customReports}, Browser: authorBrowserLeases{},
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
