package assembly

import (
	"context"
	"database/sql"
	"github.com/whippet/whippet/services/server/internal/mcp"
	"log/slog"

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/browser"
	"github.com/whippet/whippet/services/server/internal/corgi"
	"github.com/whippet/whippet/services/server/internal/customreport"
	"github.com/whippet/whippet/services/server/internal/modelchannel"
	"github.com/whippet/whippet/services/server/internal/node"
	"github.com/whippet/whippet/services/server/internal/plan"
	"github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/server"
	"github.com/whippet/whippet/services/server/internal/testcase"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

// services holds the named dependencies while the composition root wires their callbacks.
type services struct {
	DB                *sql.DB
	Artifacts         run.ArtifactStorage
	AccessService     *access.Service
	WorkspaceService  *workspace.Service
	TestcaseService   *testcase.Service
	AuthorService     *author.Service[run.Run]
	externalTools     *mcp.Service // claim-scoped tool core shared with Bridge
	PlanService       *plan.Service
	BrowserService    *browser.Service
	RunService        *run.Service
	AssignmentService *run.AssignmentService
	Corgi             *corgi.Service
	Subprojects       *corgi.Subprojects // SP6 parent/subproject manager (AA-12)
	AgentRouter       agentaccess.Router
	ManagedRelay      *modelchannel.Relay
	ManagedStore      *modelchannel.PGStore
	Nodes             *node.Service
	customReports     *customreport.Service

	accessRoles   workspaceRoleStore
	accessTokens  tokenStateStore
	accessAudits  transactionAuditAppender
	AuthorIntent  author.AuthorIntentGate
	NewTestReview author.NewTestReviewGate
}

func (s *services) engine(log *slog.Logger) *server.Engine {
	hooks := node.Hooks{
		LiveTarget: s.RunService.LiveTarget,
		Maintain: func(ctx context.Context) error {
			for _, step := range []func(context.Context) error{
				s.BrowserService.ExpireBrowserLeases, s.AuthorService.ExpireExternalClaims,
				s.Nodes.FinalizeManagers, s.WorkspaceService.FinalizeArchives,
				s.TestcaseService.FinalizeDiscardingSessions, s.cancelRevokedManaged, s.sweepBridge,
			} {
				if err := step(ctx); err != nil {
					return err
				}
			}
			return nil
		},
		RecoverPlans: func(ctx context.Context) { s.PlanService.RunRecovery(ctx, log) },
		ProgressPlans: func(ctx context.Context, runs []string) error {
			return s.PlanService.ProgressWork(ctx, runs, nil)
		},
	}
	return server.NewEngine(s.Nodes, s.managerWork(), s.BrowserService, hooks, log)
}

func (s *services) managerWork() managerWork {
	return managerWork{s.AssignmentService, s.RunService, s.Nodes, s.PlanService}
}
