package httpapi

import (
	"context"

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/author"
	browserdomain "github.com/whippet/whippet/services/server/internal/browser"
	plandomain "github.com/whippet/whippet/services/server/internal/plan"
	"github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

type transport interface {
	ReadyManager(string) (string, string, bool)
	WorkspaceBrowserEndpoint(context.Context, string) (string, string, bool)
	RefreshLive(context.Context)
	EndLiveRun(string)
	Wake()
}

// Dependencies supplies domain operations to the HTTP routes.
type Dependencies struct {
	Messages interface {
		AcceptMessage(context.Context, string, author.MessageInput) (author.MessageReceipt, error)
		MessageStatus(context.Context, string, bool) (author.MessageReceipt, error)
		LatestMessage(context.Context, string, string) (*author.MessageReceipt, error)
	}
	Ready            func(context.Context) error
	Sessions         *access.Sessions
	Runs             runAPI
	Nodes            nodeManagement
	ManagerAuth      managerAuthorization
	MCP              mcpService
	CustomReports    customReportAPI
	BrowserSessions  browserSessionService
	MemberWorkspaces interface {
		MemberWorkspaces(context.Context, string) ([]workspacedomain.Workspace, error)
	}
	Workspace interface {
		Workspaces(context.Context) ([]workspacedomain.Workspace, error)
		Workspace(context.Context, string) (workspacedomain.Workspace, error)
		PatchWorkspace(context.Context, string, workspacedomain.WorkspacePatch) (workspacedomain.Workspace, error)
		CreateWorkspace(context.Context, string) (workspacedomain.Workspace, error)
		WorkspaceProposal(context.Context, string, string) (workspacedomain.WorkspaceProposal, error)
		ActWorkspaceProposal(context.Context, string, string, string, int) (workspacedomain.Workspace, workspacedomain.WorkspaceProposal, error)
		SaveWorkspaceCredentials(context.Context, string, string, int, workspacedomain.CredentialValues) (workspacedomain.RoleRef, error)
		RevokeWorkspaceCredentials(context.Context, string, string, int) (workspacedomain.RoleRef, error)
		ResolveWorkspaceCredentials(context.Context, string, string, string, workspacedomain.CredentialRequest) (workspacedomain.CredentialResolution, error)
	}
	WorkspaceAuthor interface {
		WorkspaceConversation(context.Context, string) (workspacedomain.WorkspaceConversation, error)
	}
	Tests interface {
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
	Author interface {
		VersionConversation(context.Context, string, string, int64) (author.VersionConversationPage, error)
		Conversation(context.Context, string, string) (author.Conversation, error)
		DecideSimilarTest(context.Context, string, string, string, int, string) (author.SimilarTestDecision[run.Run], error)
		CreateSummary(context.Context, string, string, int, string) (run.Run, error)
	}
	AgentTokens         agentTokenService
	Users               platformUserLookup
	WorkspaceScope      workspaceScopeResolver
	WorkspaceRoles      workspaceAccessReader
	Directory           accessDirectory
	WorkspaceManagement workspaceManagementService
	WorkspaceLogin      workspaceLoginService
	Plans               planStore
	PlanRetry           stageRetryStore
	AuthorContinuation  authorContinuationStore
	Harness             harnessStore
	ConversationPages   conversationPageStore
	CorgiRoutes         corgiRoutes
	CorgiWorker         corgiWorker
	ManagedWorker       managedWorker
	ArchivedTests       testArchiveStore
	Catalog             platformStore
	ManagementAudits    managementAuditAppender
	Inspection          inspectionService
	Retests             retestService
	RunActivity         runActivityStore
	PlanSplit           interface {
		SplitPlanStage(context.Context, string, string, plandomain.StageSplitRequest) (*plandomain.Plan, error)
	}
	AuthorRuntime interface {
		AgentRuntime(context.Context, string) (any, error)
		SetAgentRuntime(context.Context, string, int, author.RuntimeSelection) (any, error)
	}
	HarnessPlatform interface {
		HarnessPlatform(context.Context, string, string, string, author.HarnessToolRequest, *toolregistry.ToolRegistry, func() bool) (any, error)
	}
	AccountCredentials interface {
		ResolveRunAccountCredentials(context.Context, string, string, string, workspacedomain.AccountCredentialRequest) (workspacedomain.AccountCredentialResolution, error)
	}
	PlanPartialConfirm interface {
		ConfirmPlanThrough(context.Context, string, int, string) (*plandomain.Plan, error)
	}
	PlanPublish interface {
		PublishPlan(context.Context, string, int, string) (plandomain.PlanPublication, error)
	}
	PlanSummaryCreate interface {
		CreatePlanSummary(context.Context, string, int, string) (run.Run, error)
	}
	PlanSummaryRead interface {
		PlanSummary(context.Context, string) (*plandomain.PlanSummary, error)
	}
	ArtifactLimits interface {
		AuthorArtifactLimit(context.Context, string, string) (int64, error)
	}
	PlanContinue interface {
		ContinuePlanStage(context.Context, string, string, plandomain.StageContinueRequest) (*plandomain.Plan, error)
	}
	BrowserLiveTargets interface {
		BrowserSessionLiveTarget(context.Context, string, string) (browserdomain.BrowserSessionTarget, error)
	}
	ResourceOwners interface {
		ResourceWorkspace(context.Context, string, string) (string, error)
	}
	AgentAudit interface {
		AgentToolAudits(context.Context, string, int, string) ([]access.AgentToolAudit, *string, error)
	}
}
