package author

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/testcase"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

// RunReference lets authoring return the Run domain's public view directly
// from the transaction that created it.
type RunReference interface {
	AuthorRunID() string
	AuthorDraftRevision() *int
}

type RunStore[R RunReference] interface {
	ReadRun(context.Context, core.QueryDB, string) (R, error)
	ReadEditingRun(context.Context, core.QueryDB, string, string) (R, error)
	LockAttempt(context.Context, *sql.Tx, string, string, string) (string, error)
	EnqueueValidation(context.Context, *sql.Tx, testcase.DraftState, string) (string, error)
	ValidationProof(context.Context, *sql.Tx, testcase.DraftState) (testcase.PublicationProof, error)
	ReadArtifactBytes(context.Context, *sql.Tx, string, string, string, int64) ([]byte, error)
	ReadValidationResults(context.Context, *sql.Tx, string, string) ([]byte, error)
	RecordArchiveProgress(context.Context, *sql.Tx, string) error
	Reclaimed(context.Context, core.QueryDB, string) bool
}

type WorkspaceService interface {
	ReadCore(context.Context, core.QueryDB, string, bool) (workspace.Workspace, *string, error)
	FillWorkspace(context.Context, core.QueryDB, workspace.Workspace, *string, bool, ...bool) (workspace.Workspace, error)
	ForTest(context.Context, core.QueryDB, string) (workspace.Workspace, error)
	LockWorkStatus(context.Context, *sql.Tx, string) (workspace.ArchiveStatus, error)
	RequireActiveWorkspace(context.Context, *sql.Tx, string) error
	ReadConversation(context.Context, core.QueryDB, string) (workspace.WorkspaceConversation, error)
	RunScopeValid(context.Context, core.QueryDB, workspace.Workspace, string) bool
	FormalAccountBindingAllowed(context.Context, core.QueryDB, workspace.Workspace, workspace.LoginBinding) error
	OpenInterview(context.Context, *sql.Tx, string, int, int64) (workspace.Workspace, workspace.WorkspaceConversation, error)
	RecordInterviewRequest(context.Context, *sql.Tx, workspace.Workspace, workspace.WorkspaceConversation, string, string) error
	RecordInterviewOutput(context.Context, *sql.Tx, workspace.Workspace, workspace.WorkspaceConversation, string, *workspace.InterviewTurn, string, *string, *workspace.WorkspaceConfig) error
	RetireInterviewPrior(context.Context, *sql.Tx, *workspace.InterviewTurn) error
	InvalidateLoginProposal(context.Context, *sql.Tx, string, *string) error
	ReadyForWorkspaceLogin() bool
	CredentialTransportProtected() bool
	HasSecretVault() bool
}

type TokenStore interface {
	LockActiveAgentToken(context.Context, *sql.Tx, string, string) error
	LockScopedAgentToken(context.Context, *sql.Tx, core.AgentToken, bool) error
}

type PlanService interface {
	ForEditingSession(context.Context, *sql.Tx, string) (string, string, error)
	CheckBinding(context.Context, *sql.Tx, AuthorInput, string, string, string) error
	ReadForTool(context.Context, *sql.Tx, string, string) (any, error)
	Propose(context.Context, *sql.Tx, AuthorInput, string, string, string, string, []byte) (any, error)
	BatchEvidence(context.Context, *sql.Tx, testcase.DraftState) (ValidationEvidence, string, error)
	CompleteModule(context.Context, *sql.Tx, string, string, AuthorInput, testcase.DraftState, testcase.EditingSession, []byte) error
	CompletePlanner(context.Context, *sql.Tx, string, string, AuthorInput, testcase.DraftState, testcase.EditingSession, []byte) error
	CompleteSummary(context.Context, *sql.Tx, string, string, AuthorInput, testcase.DraftState, testcase.EditingSession, []byte) error
	ModuleSummarySnapshot(testcase.DraftState) (*ModuleSummarySnapshot, error)
	ModuleSummaryMatches(testcase.DraftState, AuthorInput) bool
}

type ReportService interface {
	ReadSession(context.Context, core.QueryDB, testcase.DraftState) (CustomReportSession, error)
	ApplyTool(context.Context, *sql.Tx, testcase.DraftState, *CustomReportSession, string, string, []byte) (any, error)
}

type BrowserLeases interface {
	Snapshot(context.Context, core.QueryDB, workspace.Workspace, string, string, *string) (*workspace.WorkspaceContext, error)
	IsReclaimed(context.Context, core.QueryDB, string) (bool, error)
	CloseUnreclaimed(context.Context, core.Execer, string) error
}

type EditingService interface {
	LockEditingTest(context.Context, *sql.Tx, string, ...testcase.WorkspaceEditingAccess) (*workspace.WorkspaceSettings, error)
	ReadEditing(context.Context, core.QueryDB, string, string) (testcase.EditingSession, error)
	RequireEditingDraft(context.Context, *sql.Tx, string, string, ...testcase.WorkspaceEditingAccess) (testcase.DraftState, testcase.EditingSession, error)
	LockDraftState(context.Context, *sql.Tx, string) (testcase.DraftState, error)
	SaveDraftScript(context.Context, *sql.Tx, testcase.DraftState, string, string) (testcase.DraftState, error)
	ReadTest(context.Context, core.QueryDB, string) (testcase.Test, error)
	SummaryTargetKind(context.Context, core.QueryDB, string) (string, error)
	BindDraftSummary(context.Context, *sql.Tx, string, string) error
	ClearDraftSummary(context.Context, *sql.Tx, string) error
	SaveDraftSummary(context.Context, *sql.Tx, string, string, testcase.PublicationSummary) error
	StartEditingSessionInTx(context.Context, *sql.Tx, string, ...string) (testcase.EditingSession, bool, error)
}

type Dependencies[R RunReference] struct {
	Tests      EditingService
	Runs       RunStore[R]
	Workspaces WorkspaceService
	// Managed is optional; nil keeps every route on Gateway.
	Managed       ManagedAuthor
	Tokens        TokenStore
	Plans         PlanService
	Reports       ReportService
	MessageActor  MessageActor
	AuthorIntent  func() AuthorIntentGate
	NewTestReview func() NewTestReviewGate
	Browser       BrowserLeases
}

type store struct{ db *sql.DB }

type Service[R RunReference] struct {
	tests         EditingService
	store         store
	runs          RunStore[R]
	workspaces    WorkspaceService
	managed       ManagedAuthor
	tokens        TokenStore
	plans         PlanService
	reports       ReportService
	messageActor  MessageActor
	authorIntent  func() AuthorIntentGate
	newTestReview func() NewTestReviewGate
	browser       BrowserLeases
}

func NewService[R RunReference](db *sql.DB, deps Dependencies[R]) *Service[R] {
	return &Service[R]{
		messageActor: deps.MessageActor, tests: deps.Tests, store: store{db}, runs: deps.Runs, workspaces: deps.Workspaces, managed: deps.Managed,
		tokens: deps.Tokens, plans: deps.Plans, reports: deps.Reports, authorIntent: deps.AuthorIntent, newTestReview: deps.NewTestReview, browser: deps.Browser,
	}
}

type CompletionResult struct {
	Status string
	Error  string
}

type EnqueueBinding struct {
	AuthorizationRevision *int64
	ScopeProposalID       *string
	ChainBudget           *ChainBudget
}

type summaryRun struct {
	ID, Status, ScriptOrigin string
	TestID                   *string
	WorkspaceContext         *workspace.WorkspaceContext
}

func zero[R any]() R {
	var value R
	return value
}

const (
	ReportConfigure                    = "configure"
	MaxModuleAuthorArtifactBytes int64 = 25 << 20
)
