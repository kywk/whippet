package mcp

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/browser"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/customreport"
	"github.com/whippet/whippet/services/server/internal/node"
	"github.com/whippet/whippet/services/server/internal/testcase"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

type agentAccess interface {
	AuthorizeAgentToken(context.Context, string) (core.AgentToken, error)
	RecordAgentToolAudit(context.Context, core.AgentToken, string, string) error
}

type tokenState interface {
	LockActiveAgentToken(context.Context, *sql.Tx, string, string) error
}

type workspaces interface {
	ReadyForWorkspaceLogin() bool
	Workspace(context.Context, string) (workspace.Workspace, error)
	ReadWorkStatus(context.Context, string) (workspace.ArchiveStatus, error)
	LockWorkStatus(context.Context, *sql.Tx, string) (workspace.ArchiveStatus, error)
	RequireConfirmedScope(context.Context, *sql.Tx, string) error
	AuthorizationRevision(context.Context, core.QueryDB, string) (int64, error)
}

type tests interface {
	InsertPlatformTest(context.Context, core.QueryDB, string, string, string, string, *string) (testcase.Test, error)
	StartEditingSessionInTx(context.Context, *sql.Tx, string, ...string) (testcase.EditingSession, bool, error)
	RequireTestOwner(context.Context, core.QueryDB, string, string) error
	RequireEditingDraft(context.Context, *sql.Tx, string, string, ...testcase.WorkspaceEditingAccess) (testcase.DraftState, testcase.EditingSession, error)
	TestKind(context.Context, core.QueryDB, string) (string, error)
	ReadWorkspaceTest(context.Context, core.QueryDB, string, string) (testcase.Test, error)
	ReadDraftState(context.Context, core.QueryDB, string) (testcase.DraftState, error)
	ReadEditingStatus(context.Context, core.QueryDB, string, string) (string, int64, error)
	ReadPublishedCatalogVersion(context.Context, string, string) (testcase.CatalogVersion, error)
	SearchToolCatalog(context.Context, *sql.Tx, string, []byte) (any, error)
}

type plans interface {
	ReadPlan(context.Context, *sql.Tx, string, string, bool) (PlanState, error)
	ModuleValidationPending(context.Context, core.QueryDB, string, int) (bool, error)
	ResolveModuleValidation(context.Context, core.Execer, string, int, string) error
}

type PlanState struct {
	ID, Status             string
	Revision, BaseRevision int
	ContextRevision        int64
	Stages                 any
	ValidationRunID        *string
}

type validationRuns interface {
	EnqueueValidation(context.Context, *sql.Tx, testcase.DraftState) (string, error)
	DraftValidationStatus(context.Context, core.QueryDB, string, string, int) (string, error)
	CheckValidationReplay(context.Context, core.QueryDB, string, string) error
	CurrentDraftValidation(context.Context, core.QueryDB, string, string, int, string) (string, string, error)
	ReadArtifactBytes(context.Context, *sql.Tx, string, string, string, int64) ([]byte, error)
}

type reportApproval interface {
	ReadSession(context.Context, core.QueryDB, testcase.DraftState) (customreport.SessionState, error)
}

type externalGateway interface {
	ExternalClaimPending(context.Context, core.QueryDB, string) (bool, error)
	ReserveExternal(context.Context, core.Execer, string, string, string) error
	HasActiveExternalReservation(context.Context, core.QueryDB, string, string) (bool, error)
	ExternalRunAuthorizationRevision(context.Context, core.QueryDB, string, string) (int64, error)
}

type authorTasks interface {
	StartExternalAuthor(context.Context, *sql.Tx, testcase.DraftState, testcase.EditingSession, string) (string, error)
	HasActiveExternalClaim(context.Context, core.QueryDB, string) (bool, error)
	ReadScopedExternalClaim(context.Context, core.QueryDB, string, string, string) (author.ExternalClaim, error)
	RenewExternalClaim(context.Context, core.QueryDB, author.ExternalClaim) error
	ExternalTask(context.Context, core.QueryDB, author.ExternalClaim) (author.ExternalTask, error)
	ReadExternalTask(context.Context, author.ExternalClaim) (author.ExternalTask, error)
	ClaimExternalGateway(context.Context, core.AgentToken, string, string) (*author.ExternalTask, error)
	ExpireExternalClaims(context.Context) error
	ClaimExternalAuthor(context.Context, core.AgentToken, string) (*author.ExternalTask, error)
	HeartbeatExternalAuthor(context.Context, core.AgentToken, string, string, string) (map[string]any, error)
	ValidateExternalAuthorSubmission(context.Context, core.AgentToken, string, []byte) (string, error)
	SubmitExternalAuthor(context.Context, core.AgentToken, string, string, string, string, []byte) (author.ExternalSubmitResult, error)
	ExternalBrowser(context.Context, core.AgentToken, string, string, string) (*string, error)
	ReserveExternalToolCall(context.Context, core.AgentToken, string, string, string, string, string, []byte, *toolregistry.ToolRegistry) (author.ExternalClaim, author.ExternalToolReceipt, bool, error)
	CompleteExternalToolCall(context.Context, string, string, author.ExternalToolReceipt) error
	HarnessPlatformExternal(context.Context, core.AgentToken, author.ExternalClaim, author.HarnessToolRequest, *toolregistry.ToolRegistry) (any, error)
	ExternalConversationHistory(context.Context, author.ExternalClaim, *string) (author.HistoryPage, error)
	ExternalReadTool(context.Context, author.ExternalClaim, string, []byte) (author.ExternalToolReceipt, bool)
}

type browserLeases interface {
	BrowserLeaseByRequest(context.Context, string, string) (browser.BrowserLease, error)
	BrowserLeaseBySession(context.Context, string) (browser.BrowserLease, error)
	RequireBrowserTarget(context.Context, string) error
	WorkspaceBrowserEndpoint(context.Context, string) (string, string, bool)
	OpenBrowserLease(context.Context, core.AgentToken, string, string, string, browser.RegistryPin, workspace.Workspace) (browser.BrowserLease, bool, error)
	OpenExternalBrowserLease(context.Context, core.AgentToken, browser.ClaimKey, string, string, browser.RegistryPin) (browser.BrowserLease, bool, error)
	BrowserLeaseOwned(context.Context, core.AgentToken, string, string) (browser.BrowserLease, error)
	CloseBrowserLease(context.Context, core.AgentToken, string, string) (browser.BrowserLease, error)
	MarkBrowserLeaseReclaimPending(context.Context, string) error
	WithTestAccounts(context.Context, browser.BrowserLease) (browser.BrowserLease, error)
	RenewBrowser(context.Context, browser.BrowserLease) error
	ReserveBrowserCall(context.Context, core.AgentToken, browser.BrowserLease, string, string, []byte, *string) (bool, error)
	UnknownBrowserCall(context.Context, string, string) error
}

type browserRuntime interface {
	Wake()
	WorkspaceBrowserEndpoint(context.Context, string) (string, string, bool)
	SendBrowserOpen(context.Context, browser.BrowserLease) error
	EndLiveBrowserSession(string)
	BrowserCachedCall(string, string) (json.RawMessage, string, bool, bool)
	SendBrowserCall(browser.BrowserLease, string, string, json.RawMessage) (*node.BrowserCall, error)
	AwaitBrowserCall(context.Context, *node.BrowserCall) (json.RawMessage, string)
}

type Dependencies struct {
	Agents     agentAccess
	Tokens     tokenState
	Workspaces workspaces
	Tests      tests
	Plans      plans
	Runs       validationRuns
	Reports    reportApproval
	Gateway    externalGateway
	Author     authorTasks
	Browser    browserLeases
	Runtime    browserRuntime
}

type Service struct {
	store   store
	deps    Dependencies
	limiter *agentRateLimiter
}

func NewService(db *sql.DB, deps Dependencies) *Service {
	return &Service{store: store{db: db}, deps: deps, limiter: newAgentRateLimiter()}
}
