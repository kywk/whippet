package server

import (
	"context"

	"github.com/whippet/whippet/services/server/internal/testcase"
)

type Assignment struct {
	Gateway           bool
	LoginVerification *LoginVerification
	archiveStatus     workspaceArchiveStatus
	Retest            *retestTarget
	Files             []RunFile
	ModuleABI         *ModuleABI
	CustomReport      *customReportSettings
	Run
	ManagerID string
	AttemptID string
	Script    string
	TimeoutMS int
	Acked     bool
	Author    *AuthorInput
}

// Store is the persistent business boundary; PostgreSQL owns queue order and attempts.
type Store interface {
	Ping(context.Context) error
	Workspaces(context.Context) ([]Workspace, error)
	Workspace(context.Context, string) (Workspace, error)
	PatchWorkspace(context.Context, string, WorkspacePatch) (Workspace, error)
	CreateWorkspace(context.Context, string) (Workspace, error)
	WorkspaceConversation(context.Context, string) (WorkspaceConversation, error)
	CreateWorkspaceAuthor(context.Context, string, string, int, int64) (AuthorSubmission, error)
	WorkspaceProposal(context.Context, string, string) (WorkspaceProposal, error)
	ActWorkspaceProposal(context.Context, string, string, string, int) (Workspace, WorkspaceProposal, error)
	SaveWorkspaceCredentials(context.Context, string, string, int, credentialValues) (RoleRef, error)
	RevokeWorkspaceCredentials(context.Context, string, string, int) (RoleRef, error)
	ResolveWorkspaceCredentials(context.Context, string, string, string, CredentialRequest) (CredentialResolution, error)

	Tests(context.Context, string) ([]Test, error)
	Test(context.Context, string) (Test, error)
	PatchTestMetadata(context.Context, string, TestMetadataPatch) (Test, error)
	CreateTest(context.Context, string, string, string) (Test, error)
	Draft(context.Context, string) (Draft, error)
	SaveDraft(context.Context, string, string, int, string) (Draft, error)
	ValidateDraft(context.Context, string, string, int) (Run, error)
	Publish(context.Context, string, string, int, string, bool) (Version, error)
	Versions(context.Context, string) ([]Version, error)
	VersionSummaries(context.Context, string, testcase.HistoryQuery) (testcase.HistoryPage[testcase.VersionSummary], error)
	Version(context.Context, string, string) (Version, error)
	VersionConversation(context.Context, string, string, int64) (VersionConversationPage, error)
	Conversation(context.Context, string, string) (Conversation, error)
	CreateAuthor(context.Context, string, string, string, int) (AuthorSubmission, error)
	DecideSimilarTest(context.Context, string, string, string, int, string) (SimilarTestDecision, error)
	StartEditingSession(context.Context, string) (EditingSession, bool, error)
	EditingSession(context.Context, string, string) (*EditingSession, error)
	DiscardEditingSession(context.Context, string, string, int) (EditingSession, error)
	ReplaceDraftWithNewTest(context.Context, string, string, int, string) (TestReplacement, error)
	CreateSummary(context.Context, string, string, int, string) (Run, error)
	runAPI
	LiveTarget(context.Context, string) (LiveTarget, error)
	RegisterManager(context.Context, string, int) error
	AssignmentStates(context.Context, string) ([]assignmentState, error)
	DispatchAssignment(context.Context, string, assignmentState) (*Assignment, error)
	Claim(context.Context, string, int) (*Assignment, error)
	Acknowledge(context.Context, string, string, string) error
	AddEvent(context.Context, string, string, string, Event) error
	Complete(context.Context, string, string, string, Result) error
	ReleaseSlots(context.Context, string, []ActiveAttempt) error
}
