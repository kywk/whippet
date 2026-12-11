package assembly

import (
	"context"
	"log/slog"
	"time"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/httpapi"
	"github.com/whippet/whippet/services/server/internal/node"
	"github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/server"
	"github.com/whippet/whippet/services/server/internal/testcase"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

func newFixtureAPI(fixture any, artifacts run.ArtifactStorage, engine *server.Engine, token string, log *slog.Logger) *httpapi.API {
	if s, ok := fixture.(*services); ok {
		return s.httpAPI(artifacts, engine, token, log)
	}
	var deps httpapi.Dependencies
	assignFixture(&deps.Workspace, fixture)
	assignFixture(&deps.WorkspaceAuthor, fixture)
	assignFixture(&deps.Tests, fixture)
	assignFixture(&deps.Author, fixture)
	assignFixture(&deps.Runs, fixture)
	assignFixture(&deps.Users, fixture)
	assignFixture(&deps.WorkspaceScope, fixture)
	assignFixture(&deps.WorkspaceRoles, fixture)
	assignFixture(&deps.Directory, fixture)
	assignFixture(&deps.ResourceOwners, fixture)
	assignFixture(&deps.ArtifactLimits, fixture)
	assignFixture(&deps.Catalog, fixture)
	assignFixture(&deps.AuthorContinuation, fixture)
	assignFixture(&deps.ConversationPages, fixture)
	assignFixture(&deps.AccountCredentials, fixture)
	assignFixture(&deps.WorkspaceLogin, fixture)
	assignFixture(&deps.BrowserLiveTargets, fixture)
	assignFixture(&deps.RunActivity, fixture)
	assignFixture(&deps.Inspection, fixture)
	assignFixture(&deps.Retests, fixture)
	if s, ok := fixture.(interface{ Ping(context.Context) error }); ok {
		deps.Ready = s.Ping
	}
	if engine == nil {
		return httpapi.New(deps, artifacts, nil, token, log)
	}
	return httpapi.New(deps, artifacts, engine, token, log)
}

func assignFixture[T any](destination *T, source any) {
	*destination, _ = source.(T)
}

func newFixtureEngine(fixture any, log *slog.Logger) *server.Engine {
	if s, ok := fixture.(*services); ok {
		return s.engine(log)
	}
	work, _ := fixture.(server.ManagerWork)
	return timedFixtureEngine(work, log, nil)
}

func timedFixtureEngine(work server.ManagerWork, log *slog.Logger, now func() time.Time) *server.Engine {
	hooks := node.Hooks{Now: now}
	if live, ok := work.(interface {
		LiveTarget(context.Context, string) (run.LiveTarget, error)
	}); ok {
		hooks.LiveTarget = live.LiveTarget
	}
	if finisher, ok := work.(interface{ FinalizeDiscardingSessions(context.Context) error }); ok {
		hooks.Maintain = finisher.FinalizeDiscardingSessions
	}
	return server.NewEngine(nil, work, nil, hooks, log)
}

type fixtureWorkspace interface {
	Workspaces(context.Context) ([]workspace.Workspace, error)
	Workspace(context.Context, string) (workspace.Workspace, error)
	PatchWorkspace(context.Context, string, workspace.WorkspacePatch) (workspace.Workspace, error)
	CreateWorkspace(context.Context, string) (workspace.Workspace, error)
	WorkspaceProposal(context.Context, string, string) (workspace.WorkspaceProposal, error)
	ActWorkspaceProposal(context.Context, string, string, string, int) (workspace.Workspace, workspace.WorkspaceProposal, error)
	SaveWorkspaceCredentials(context.Context, string, string, int, workspace.CredentialValues) (workspace.RoleRef, error)
	RevokeWorkspaceCredentials(context.Context, string, string, int) (workspace.RoleRef, error)
	ResolveWorkspaceCredentials(context.Context, string, string, string, workspace.CredentialRequest) (workspace.CredentialResolution, error)
}

type fixtureWorkspaceAuthor interface {
	WorkspaceConversation(context.Context, string) (workspace.WorkspaceConversation, error)
	CreateWorkspaceAuthor(context.Context, string, string, int, int64) (author.AuthorSubmission[run.Run], error)
}

type fixtureTests interface {
	Tests(context.Context, string) ([]testcase.Test, error)
	Test(context.Context, string) (testcase.Test, error)
	PatchTestMetadata(context.Context, string, testcase.TestMetadataPatch) (testcase.Test, error)
	CreateTest(context.Context, string, string, string) (testcase.Test, error)
	Draft(context.Context, string) (testcase.Draft, error)
	SaveDraft(context.Context, string, string, int, string) (testcase.Draft, error)
	ValidateDraft(context.Context, string, string, int) (run.Run, error)
	Publish(context.Context, string, string, int, string, bool) (testcase.Version, error)
	Versions(context.Context, string) ([]testcase.Version, error)
	VersionSummaries(context.Context, string, testcase.HistoryQuery) (testcase.HistoryPage[testcase.VersionSummary], error)
	Version(context.Context, string, string) (testcase.Version, error)
	StartEditingSession(context.Context, string) (testcase.EditingSession, bool, error)
	EditingSession(context.Context, string, string) (*testcase.EditingSession, error)
	DiscardEditingSession(context.Context, string, string, int) (testcase.EditingSession, error)
	ReplaceDraftWithNewTest(context.Context, string, string, int, string) (testcase.TestReplacement, error)
}

type fixtureAuthor interface {
	VersionConversation(context.Context, string, string, int64) (author.VersionConversationPage, error)
	Conversation(context.Context, string, string) (author.Conversation, error)
	CreateAuthor(context.Context, string, string, string, int) (author.AuthorSubmission[run.Run], error)
	DecideSimilarTest(context.Context, string, string, string, int, string) (author.SimilarTestDecision[run.Run], error)
	CreateSummary(context.Context, string, string, int, string) (run.Run, error)
}
type fixtureRuns interface {
	CreateRunWithOptions(context.Context, string, run.RunOptions) (run.Run, error)
	Runs(context.Context, string) ([]run.Run, error)
	RunSummaries(context.Context, string, run.SummaryQuery) (run.HistoryPage[run.Run], error)
	Run(context.Context, string) (run.Run, error)
	Cancel(context.Context, string) (run.Run, error)
	UploadAllowed(context.Context, string, string, string) error
	SaveArtifact(context.Context, run.Artifact) error
	Artifact(context.Context, string, string) (run.Artifact, error)
	ListArtifacts(context.Context, string) ([]run.ArtifactInfo, error)
}
