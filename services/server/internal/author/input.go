package author

import (
	"encoding/json"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/notice"
	"github.com/whippet/whippet/services/server/internal/testcase"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

type Conversation struct {
	MessageRequest   *MessageReceipt           `json:"messageRequest,omitempty"`
	EditingSessionID string                    `json:"editingSessionId"`
	ID               string                    `json:"id"`
	TestID           string                    `json:"testId"`
	Messages         []workspacedomain.Message `json:"messages"`
	ActiveRunID      *string                   `json:"activeRunId,omitempty"`
	SimilarTest      *SimilarTestSuggestion    `json:"similarTest,omitempty"`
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
	// Notices are the platform sentences inside Content, in order.
	Notices notice.List `json:"notices,omitempty"`
}

type AuthorInput struct {
	workspaceProposalPresent bool
	CompanyAgent             *CompanyAuthorSettings                      `json:"companyAgent,omitempty"`
	CustomReport             *CustomReportSession                        `json:"customReport,omitempty"`
	WorkspaceProposal        *workspacedomain.WorkspaceInterviewProposal `json:"workspaceProposal,omitempty"`
	SkillFiles               SkillFileSnapshot                           `json:"skillFiles,omitempty"`
	ModuleSummary            *ModuleSummarySnapshot                      `json:"moduleSummary,omitempty"`
	Batch                    *AuthorBatch                                `json:"batch,omitempty"`
	Platform                 *AuthorPlatform                             `json:"platform,omitempty"`
	Skills                   []SkillSnapshot                             `json:"skills,omitempty"`
	Budget                   *AuthorBudget                               `json:"budget,omitempty"`
	Model                    *AuthorModel                                `json:"model,omitempty"`
	Runtime                  *AuthorRuntime                              `json:"runtime,omitempty"`
	ToolRegistryVersion      string                                      `json:"toolRegistryVersion,omitempty"`
	ToolRegistrySHA256       string                                      `json:"toolRegistrySha256,omitempty"`
	SkillID                  string                                      `json:"skillId,omitempty"`
	SkillVersion             string                                      `json:"skillVersion,omitempty"`
	AllowedTools             []string                                    `json:"allowedTools"`
	EditingSessionID         string                                      `json:"editingSessionId,omitempty"`
	ContextRevision          int64                                       `json:"contextRevision"`
	TestName                 string                                      `json:"testName,omitempty"`
	SourceVersion            *core.SourceVersion                         `json:"sourceVersion"`
	ConversationSummary      *string                                     `json:"conversationSummary"`
	ValidationEvidence       *ValidationEvidence                         `json:"validationEvidence,omitempty"`
	ConversationID           string                                      `json:"conversationId"`
	BaseRevision             int                                         `json:"baseRevision"`
	Messages                 []core.ChatMessage                          `json:"messages"`
	Validation               *AuthorValidation                           `json:"validation,omitempty"`
	History                  *AuthorHistory                              `json:"history,omitempty"`
}

type AuthorValidation struct {
	RunID  string `json:"runId"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

type AuthorSubmission[R RunReference] struct {
	Run            R                      `json:"run"`
	ConversationID string                 `json:"conversationId"`
	SimilarTest    *SimilarTestSuggestion `json:"-"`
}

func (a AuthorInput) MarshalJSON() ([]byte, error) {
	type wire AuthorInput
	if a.SkillID == "workspace-author" {
		var proposal **workspacedomain.WorkspaceInterviewProposal
		if a.workspaceProposalPresent || a.WorkspaceProposal != nil {
			proposal = &a.WorkspaceProposal
		}
		return json.Marshal(struct {
			wire
			EditingSessionID  *string                                      `json:"editingSessionId"`
			WorkspaceProposal **workspacedomain.WorkspaceInterviewProposal `json:"workspaceProposal,omitempty"`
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

type BatchModuleMetadata struct {
	Slug           string `json:"slug"`
	ModuleKind     string `json:"moduleKind"`
	ExportName     string `json:"exportName"`
	Signature      string `json:"signature"`
	Inputs         string `json:"inputs"`
	Returns        string `json:"returns"`
	Preconditions  string `json:"preconditions"`
	Postconditions string `json:"postconditions"`
}
type BatchUseCase struct {
	TestID             string             `json:"testId"`
	EditingSessionID   string             `json:"editingSessionId"`
	Revision           int                `json:"revision"`
	ContextRevision    int64              `json:"contextRevision"`
	BundleHash         string             `json:"bundleHash"`
	ValidationEvidence ValidationEvidence `json:"validationEvidence"`
}
type BatchModule struct {
	TestID             string              `json:"testId"`
	VersionID          string              `json:"versionId"`
	Mode               string              `json:"mode"`
	EditingSessionID   *string             `json:"editingSessionId"`
	Revision           int                 `json:"revision"`
	ContextRevision    int64               `json:"contextRevision"`
	BundleHash         string              `json:"bundleHash"`
	Name               string              `json:"name"`
	Description        *string             `json:"description"`
	Module             BatchModuleMetadata `json:"module"`
	HarnessHash        string              `json:"harnessHash"`
	ValidationEvidence ValidationEvidence  `json:"validationEvidence"`
}
type AuthorBatch struct {
	SchemaVersion int           `json:"schemaVersion"`
	PlanID        string        `json:"planId"`
	PlanRevision  int           `json:"planRevision"`
	BatchHash     string        `json:"batchHash"`
	UseCase       BatchUseCase  `json:"usecase"`
	Modules       []BatchModule `json:"modules"`
}

func (b AuthorBatch) Hash() (string, error) {
	payload := struct {
		SchemaVersion int           `json:"schemaVersion"`
		PlanID        string        `json:"planId"`
		PlanRevision  int           `json:"planRevision"`
		UseCase       BatchUseCase  `json:"usecase"`
		Modules       []BatchModule `json:"modules"`
	}{b.SchemaVersion, b.PlanID, b.PlanRevision, b.UseCase, b.Modules}
	raw, err := json.Marshal(payload)
	if err != nil || len(raw) > 4<<20 {
		return "", core.ErrInvalid
	}
	return core.ScriptHash(string(raw)), nil
}

type ModuleSummarySnapshot struct {
	SchemaVersion int             `json:"schemaVersion"`
	Module        testcase.Module `json:"module"`
	BundleHash    string          `json:"bundleHash"`
	BodyHash      string          `json:"bodyHash"`
	HarnessHash   string          `json:"harnessHash"`
}

type CustomReportSession struct {
	DraftRevision     int                   `json:"draftRevision"`
	StateRevision     int64                 `json:"stateRevision"`
	ValidationReady   bool                  `json:"validationReady"`
	BehaviorConfirmed bool                  `json:"behaviorConfirmed"`
	Decision          string                `json:"decision"`
	Candidate         *CustomReportSettings `json:"candidate,omitempty"`
	LatestPreviewID   *string               `json:"latestPreviewId,omitempty"`
	AdoptedPreviewID  *string               `json:"adoptedPreviewId,omitempty"`
	PreviewRequestID  *string               `json:"previewRequestId,omitempty"`
}

type CustomReportSettings struct {
	SchemaVersion int                `json:"schemaVersion"`
	Items         []CustomReportItem `json:"items"`
}

type CustomReportItem struct {
	ID          string `json:"id"`
	StepID      string `json:"stepId"`
	Timing      string `json:"timing"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Capture     string `json:"capture,omitempty"`
	Target      string `json:"target,omitempty"`
	Highlight   string `json:"highlight,omitempty"`
}
