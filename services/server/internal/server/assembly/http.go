package assembly

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/corgi"
	"github.com/whippet/whippet/services/server/internal/httpapi"
	"github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/server"
	"github.com/whippet/whippet/services/server/internal/testcase"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

func (s *services) httpDependencies(engine *server.Engine) httpapi.Dependencies {
	deps := httpapi.Dependencies{
		Workspace:           s.WorkspaceService,
		WorkspaceAuthor:     workspaceAuthorHTTP{s.WorkspaceService, s.AuthorService},
		Tests:               testcaseHTTP{s.TestcaseService},
		Author:              s.AuthorService,
		Runs:                s.RunService,
		Nodes:               s.Nodes,
		ManagerAuth:         s.Nodes,
		MCP:                 newMCPService(s, engine),
		CustomReports:       s.customReports,
		BrowserSessions:     s.BrowserService,
		BrowserLiveTargets:  s.BrowserService,
		MemberWorkspaces:    s.WorkspaceService,
		AgentTokens:         s.AccessService,
		Users:               s.AccessService,
		WorkspaceScope:      s.AccessService,
		WorkspaceRoles:      s.AccessService,
		Directory:           s.AccessService,
		ManagementAudits:    s.AccessService,
		AgentAudit:          s.AccessService,
		WorkspaceManagement: s.WorkspaceService,
		WorkspaceLogin:      workspaceLoginHTTP{s.WorkspaceService},
		AccountCredentials:  s.WorkspaceService,
		Plans:               s.PlanService,
		PlanRetry:           s.PlanService,
		PlanSplit:           s.PlanService,
		PlanPartialConfirm:  s.PlanService,
		PlanPublish:         s.PlanService,
		PlanSummaryCreate:   s.PlanService,
		PlanSummaryRead:     s.PlanService,
		PlanContinue:        s.PlanService,
		AuthorContinuation:  s.AuthorService,
		Harness:             s.AuthorService,
		HarnessPlatform:     s.AuthorService,
		AuthorRuntime:       s.AuthorService,
		ConversationPages:   s.AuthorService,
		CorgiRoutes:         s.Corgi,
		CorgiWorker:         corgiWorkerHTTP{s.Corgi},
		ArchivedTests:       s.TestcaseService,
		Catalog:             s.TestcaseService,
		Inspection:          s.RunService,
		Retests:             s.RunService,
		RunActivity:         s.RunService,
		ArtifactLimits:      s.RunService,
	}
	if s.DB != nil {
		deps.Ready = s.DB.PingContext
	}
	return deps
}

func (s *services) httpAPI(artifacts run.ArtifactStorage, engine *server.Engine, token string, log *slog.Logger) *httpapi.API {
	deps := s.httpDependencies(engine)
	if engine == nil {
		return httpapi.New(deps, artifacts, nil, token, log)
	}
	return httpapi.New(deps, artifacts, engine, token, log)
}

type workspaceAuthorHTTP struct {
	*workspace.Service
	authoring *author.Service[run.Run]
}

func (a workspaceAuthorHTTP) CreateWorkspaceAuthor(ctx context.Context, id, content string, revision int, contextRevision int64) (author.AuthorSubmission[run.Run], error) {
	return a.authoring.CreateWorkspaceAuthor(ctx, id, content, revision, contextRevision)
}

type testcaseHTTP struct{ *testcase.Service }

func (s testcaseHTTP) ValidateDraft(ctx context.Context, testID, sessionID string, revision int) (run.Run, error) {
	var result run.Run
	err := s.Service.ValidateDraft(ctx, testID, sessionID, revision, func(id string, tx *sql.Tx) error {
		var err error
		result, err = run.Read(ctx, tx, id)
		return err
	})
	if err != nil {
		return run.Run{}, err
	}
	return result, nil
}

type workspaceLoginHTTP struct{ *workspace.Service }

func (s workspaceLoginHTTP) QueueWorkspaceLogin(ctx context.Context, workspaceID, proposalID string, request workspace.WorkspaceLoginRequest) (run.Run, error) {
	var result run.Run
	err := s.Service.QueueWorkspaceLogin(ctx, workspaceID, proposalID, request, func(tx *sql.Tx, id string) error {
		var err error
		result, err = run.Read(ctx, tx, id)
		return err
	})
	return result, err
}

type corgiWorkerHTTP struct{ *corgi.Service }

func (c corgiWorkerHTTP) CallWorker(ctx context.Context, runID, attempt, manager, operation string, request corgi.WorkerRequest) (json.RawMessage, error) {
	return c.Service.CallWorker(ctx, runID, attempt, manager, operation, request, author.PlatformServerTool)
}
