package server

import (
	"context"
	"encoding/json"
	"time"

	"github.com/whippet/whippet/services/server/internal/testcase"
)

type Conversation struct {
	EditingSessionID string                 `json:"editingSessionId"`
	ID               string                 `json:"id"`
	TestID           string                 `json:"testId"`
	Messages         []Message              `json:"messages"`
	ActiveRunID      *string                `json:"activeRunId,omitempty"`
	SimilarTest      *SimilarTestSuggestion `json:"similarTest,omitempty"`
}

type VersionConversationPage struct {
	TestID     string                       `json:"testId"`
	VersionID  string                       `json:"versionId"`
	Messages   []VersionConversationMessage `json:"messages"`
	NextCursor *string                      `json:"nextCursor"`
}

type VersionConversationMessage struct {
	ID        string    `json:"id"`
	Role      string    `json:"role"`
	Content   string    `json:"content"`
	CreatedAt time.Time `json:"createdAt"`
}

type AuthorInput struct {
	workspaceProposalPresent bool
	CompanyAgent             *CompanyAuthorSettings      `json:"companyAgent,omitempty"`
	CustomReport             *customReportSession        `json:"customReport,omitempty"`
	WorkspaceProposal        *WorkspaceInterviewProposal `json:"workspaceProposal,omitempty"`
	SkillFiles               SkillFileSnapshot           `json:"skillFiles,omitempty"`
	ModuleSummary            *ModuleSummarySnapshot      `json:"moduleSummary,omitempty"`
	Batch                    *AuthorBatch                `json:"batch,omitempty"`
	Platform                 *AuthorPlatform             `json:"platform,omitempty"`
	Skills                   []SkillSnapshot             `json:"skills,omitempty"`
	Budget                   *AuthorBudget               `json:"budget,omitempty"`
	Model                    *AuthorModel                `json:"model,omitempty"`
	Runtime                  *AuthorRuntime              `json:"runtime,omitempty"`
	ToolRegistryVersion      string                      `json:"toolRegistryVersion,omitempty"`
	ToolRegistrySHA256       string                      `json:"toolRegistrySha256,omitempty"`
	SkillID                  string                      `json:"skillId,omitempty"`
	SkillVersion             string                      `json:"skillVersion,omitempty"`
	AllowedTools             []string                    `json:"allowedTools"`
	EditingSessionID         string                      `json:"editingSessionId,omitempty"`
	ContextRevision          int64                       `json:"contextRevision"`
	TestName                 string                      `json:"testName,omitempty"`
	SourceVersion            *SourceVersion              `json:"sourceVersion"`
	ConversationSummary      *string                     `json:"conversationSummary"`
	ValidationEvidence       *ValidationEvidence         `json:"validationEvidence,omitempty"`
	ConversationID           string                      `json:"conversationId"`
	BaseRevision             int                         `json:"baseRevision"`
	Messages                 []ChatMessage               `json:"messages"`
	Validation               *AuthorValidation           `json:"validation,omitempty"`
	History                  *AuthorHistory              `json:"history,omitempty"`
}

type AuthorValidation struct {
	RunID  string `json:"runId"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

type AuthorSubmission struct {
	Run            Run                    `json:"run"`
	ConversationID string                 `json:"conversationId"`
	SimilarTest    *SimilarTestSuggestion `json:"-"`
}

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

func (a AuthorInput) MarshalJSON() ([]byte, error) {
	type wire AuthorInput
	if a.SkillID == "workspace-author" {
		var proposal **WorkspaceInterviewProposal
		if a.workspaceProposalPresent || a.WorkspaceProposal != nil {
			proposal = &a.WorkspaceProposal
		}
		return json.Marshal(struct {
			wire
			EditingSessionID  *string                      `json:"editingSessionId"`
			WorkspaceProposal **WorkspaceInterviewProposal `json:"workspaceProposal,omitempty"`
		}{wire(a), nil, proposal})
	}
	return json.Marshal(wire(a))
}

func (a *AuthorInput) UnmarshalJSON(data []byte) error {
	type wire AuthorInput
	var fields wire
	body := struct {
		*wire
		Proposal json.RawMessage `json:"workspaceProposal"`
	}{wire: &fields}
	if err := json.Unmarshal(data, &body); err != nil {
		return err
	}
	if body.Proposal != nil {
		fields.workspaceProposalPresent = true
		if err := json.Unmarshal(body.Proposal, &fields.WorkspaceProposal); err != nil {
			return err
		}
	}
	*a = AuthorInput(fields)
	return nil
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
