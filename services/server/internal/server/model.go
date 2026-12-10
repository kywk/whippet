package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"
)

var (
	ErrNotFound = errors.New("resource not found")
	ErrConflict = errors.New("state conflict")
	ErrInvalid  = errors.New("invalid input")
)

type Workspace struct {
	loginState      workspaceLoginState
	accountBindings []LoginBinding
	ID              string `json:"id"`
	Name            string `json:"name"`
	AuthorEngine    string `json:"authorEngine"`
	WorkspaceSettings
	Management            workspaceManagement   `json:"management"`
	Lifecycle             string                `json:"lifecycle"`
	AuthorizationRevision int64                 `json:"authorizationRevision"`
	ScopeStatus           string                `json:"scopeStatus"`
	Settings              *WorkspaceConfig      `json:"settings"`
	SiteReadiness         []SiteReadiness       `json:"siteReadiness"`
	ConversationID        string                `json:"conversationId"`
	ActiveRunID           *string               `json:"activeRunId"`
	CurrentProposal       *WorkspaceProposal    `json:"currentProposal"`
	Roles                 []RoleRef             `json:"roles"`
	SecretsAvailable      bool                  `json:"secretsAvailable"`
	ExecutionAvailable    bool                  `json:"executionAvailable"`
	UnavailableReason     *string               `json:"unavailableReason"`
	Capabilities          WorkspaceCapabilities `json:"capabilities"`
	Permissions           *workspacePermissions `json:"permissions,omitempty"`
}

type Test struct {
	Kind                 string                `json:"kind"`
	Slug                 *string               `json:"slug,omitempty"`
	ID                   string                `json:"id"`
	WorkspaceID          string                `json:"workspaceId"`
	Name                 string                `json:"name"`
	Description          string                `json:"description"`
	Tags                 []string              `json:"tags"`
	MetadataRevision     int                   `json:"metadataRevision"`
	PublishedVersionID   *string               `json:"publishedVersionId"`
	ActiveEditingSession *ActiveEditingSession `json:"activeEditingSession"`
	Deleted              bool                  `json:"deleted,omitempty"`
	Archived             bool                  `json:"archived,omitempty"`
}

type Run struct {
	Team                  *runTeam `json:"team,omitempty"`
	AgentID               *string  `json:"agentId,omitempty"`
	chainBudget           *authorChainBudget
	gatewayActor          string
	legacyDispatch        bool
	AuthorEngine          string         `json:"authorEngine"`
	AuthorPartial         *AuthorPartial `json:"authorPartial,omitempty"`
	AuthorPartialReason   string         `json:"authorPartialReason,omitempty"`
	ScriptOrigin          string         `json:"scriptOrigin"`
	authorizationRevision *int64
	scopeProposalID       *string
	WorkspaceID           string             `json:"workspaceId"`
	ID                    string             `json:"id"`
	TestID                *string            `json:"testId"`
	WorkspaceContext      *WorkspaceContext  `json:"workspaceContext,omitempty"`
	Status                string             `json:"status"`
	CreatedAt             time.Time          `json:"createdAt"`
	StartedAt             *time.Time         `json:"startedAt,omitempty"`
	FinishedAt            *time.Time         `json:"finishedAt,omitempty"`
	Error                 string             `json:"error,omitempty"`
	GatewayReasonCode     string             `json:"gatewayReasonCode,omitempty"`
	ReportURL             string             `json:"reportUrl,omitempty"`
	CustomReportEnabled   bool               `json:"customReportEnabled"`
	CustomReportURL       string             `json:"customReportUrl,omitempty"`
	CustomReportStatus    string             `json:"customReportStatus,omitempty"`
	FeedbackReportURL     string             `json:"feedbackReportUrl,omitempty"`
	Kind                  string             `json:"kind"`
	DraftRevision         *int               `json:"draftRevision,omitempty"`
	VersionID             *string            `json:"versionId,omitempty"`
	WorkspaceSettings     *WorkspaceSettings `json:"workspaceSettings,omitempty"`
	EditingSessionID      *string            `json:"editingSessionId"`
	AuthorMode            string             `json:"authorMode,omitempty"`
	AuthorRepliedOnly     bool               `json:"authorRepliedOnly,omitempty"`
	ProgressEvents        []string           `json:"progressEvents,omitempty"`
}

type Draft struct {
	Module            *Module            `json:"module,omitempty"`
	Stages            []Stage            `json:"stages,omitempty"`
	ScriptOrigin      string             `json:"scriptOrigin"`
	WorkspaceContext  *WorkspaceContext  `json:"workspaceContext,omitempty"`
	EditingSessionID  string             `json:"editingSessionId"`
	TestID            string             `json:"testId"`
	Revision          int                `json:"revision"`
	Script            string             `json:"script"`
	UpdatedAt         time.Time          `json:"updatedAt"`
	ValidationRunID   *string            `json:"validationRunId,omitempty"`
	ValidationStatus  string             `json:"validationStatus,omitempty"`
	ReportURL         string             `json:"reportUrl,omitempty"`
	WorkspaceSettings *WorkspaceSettings `json:"workspaceSettings,omitempty"`
}

type Version struct {
	customReport          []byte
	HasCustomReport       bool               `json:"hasCustomReport"`
	CustomReportPreviewID *string            `json:"customReportPreviewId,omitempty"`
	Module                *Module            `json:"module,omitempty"`
	Stages                []Stage            `json:"stages,omitempty"`
	ScriptOrigin          string             `json:"scriptOrigin"`
	WorkspaceContext      *WorkspaceContext  `json:"workspaceContext,omitempty"`
	Description           *string            `json:"description"`
	BackgroundSummary     *string            `json:"backgroundSummary"`
	SuggestedTags         []string           `json:"suggestedTags,omitempty"`
	SummaryRunID          *string            `json:"summaryRunId"`
	EditingSessionID      *string            `json:"editingSessionId"`
	ID                    string             `json:"id"`
	TestID                string             `json:"testId"`
	Revision              int                `json:"revision"`
	Script                string             `json:"script"`
	CreatedAt             time.Time          `json:"createdAt"`
	ValidationRunID       *string            `json:"validationRunId"`
	WorkspaceSettings     *WorkspaceSettings `json:"workspaceSettings,omitempty"`
}

// Run, Draft and Version are public status views. Dispatch serializes the
// immutable WorkspaceContext directly for the trusted Manager.
func (r Run) MarshalJSON() ([]byte, error) {
	type publicRun Run
	r.WorkspaceContext = publicWorkspaceAccountContext(r.WorkspaceContext)
	return json.Marshal(publicRun(r))
}

func (d Draft) MarshalJSON() ([]byte, error) {
	type publicDraft Draft
	d.WorkspaceContext = publicWorkspaceAccountContext(d.WorkspaceContext)
	return json.Marshal(publicDraft(d))
}

func (v Version) MarshalJSON() ([]byte, error) {
	type publicVersion Version
	v.WorkspaceContext = publicWorkspaceAccountContext(v.WorkspaceContext)
	return json.Marshal(publicVersion(v))
}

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

type Message struct {
	ID              string    `json:"id"`
	Role            string    `json:"role"`
	Content         string    `json:"content"`
	CreatedAt       time.Time `json:"createdAt"`
	RunID           *string   `json:"runId,omitempty"`
	BaseRevision    *int      `json:"baseRevision,omitempty"`
	BaseScript      *string   `json:"baseScript,omitempty"`
	AppliedRevision *int      `json:"appliedRevision,omitempty"`
	ProposedScript  *string   `json:"proposedScript,omitempty"`
	ValidationRunID *string   `json:"validationRunId,omitempty"`
	NewTestNeeded   bool      `json:"newTestNeeded,omitempty"`
}

type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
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

func Terminal(status string) bool {
	switch status {
	case "succeeded", "failed", "cancelled", "timed_out", "interrupted":
		return true
	}
	return false
}

type Assignment struct {
	Gateway           bool
	Team              *TeamAssignment
	LoginVerification *LoginVerification
	modelCredential   *siteAIModelCredential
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

type assignmentState struct {
	ActiveAttempt
	Status  string
	Acked   bool
	Managed bool
}

type ModuleABI struct {
	Slug       string `json:"slug"`
	ExportName string `json:"exportName"`
}

func stringPointer(value string) *string { return &value }
func stringValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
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

type ActiveAttempt struct {
	RunID     string `json:"runId"`
	AttemptID string `json:"attemptId"`
}

type Event struct {
	EventID string `json:"eventId"`
	Kind    string `json:"kind"`
	Message string `json:"message,omitempty"`
}

type Result struct {
	LoginVerification json.RawMessage `json:"loginVerification,omitempty"`
	loginShapeInvalid bool
	Retest            *retestObservation `json:"retest,omitempty"`
	TargetOrigin      string             `json:"targetOrigin,omitempty"`
	Assertion         string             `json:"assertion,omitempty"`
	Status            string             `json:"status"`
	Error             string             `json:"error,omitempty"`
}

func (r Result) Valid() bool {
	return r.Status == "succeeded" || r.Status == "failed" || r.Status == "timed_out" || r.Status == "cancelled"
}

type Envelope struct {
	ProtocolVersion int             `json:"protocolVersion"`
	MessageID       string          `json:"messageId"`
	Type            string          `json:"type"`
	ManagerID       string          `json:"managerId"`
	RunID           string          `json:"runId,omitempty"`
	AttemptID       string          `json:"attemptId,omitempty"`
	Payload         json.RawMessage `json:"payload"`
}

func NewEnvelope(kind, managerID, runID, attemptID string, payload any) Envelope {
	data, _ := json.Marshal(payload)
	return Envelope{1, NewID(), kind, managerID, runID, attemptID, data}
}

type ManagerHello struct {
	Capacity                  int             `json:"capacity"`
	AuthorIntent              bool            `json:"authorIntent"`
	GatewayAuthor             bool            `json:"agentGateway"`
	CustomReportSchemaVersion int             `json:"customReportSchemaVersion"`
	Admin                     json.RawMessage `json:"admin"`
	Team                      json.RawMessage `json:"team"`
}

type Artifact struct {
	RunID             string
	AttemptID         string
	Name              string
	StorageKey        string
	Size              int64
	SHA256            string
	customReportIndex *customReportIndexMetadata
}

type ArtifactInfo struct {
	Name        string `json:"name"`
	Kind        string `json:"kind,omitempty"`
	Size        int64  `json:"size"`
	ContentType string `json:"contentType"`
	URL         string `json:"url"`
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
	ConversationHistory(context.Context, string, string, string, *string) (HistoryPage, error)
	Tests(context.Context, string) ([]Test, error)
	Test(context.Context, string) (Test, error)
	PatchTestMetadata(context.Context, string, TestMetadataPatch) (Test, error)
	CreateTest(context.Context, string, string, string) (Test, error)
	Draft(context.Context, string) (Draft, error)
	SaveDraft(context.Context, string, string, int, string) (Draft, error)
	ValidateDraft(context.Context, string, string, int) (Run, error)
	Publish(context.Context, string, string, int, string, bool) (Version, error)
	Versions(context.Context, string) ([]Version, error)
	VersionSummaries(context.Context, string, historyPageQuery) (historyPage[versionSummary], error)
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
	CreateRunWithOptions(context.Context, string, RunOptions) (Run, error)
	Runs(context.Context, string) ([]Run, error)
	RunSummaries(context.Context, string, runSummaryQuery) (historyPage[Run], error)
	Run(context.Context, string) (Run, error)
	LiveTarget(context.Context, string) (LiveTarget, error)
	Cancel(context.Context, string) (Run, error)
	RegisterManager(context.Context, string, int) error
	AssignmentStates(context.Context, string) ([]assignmentState, error)
	DispatchAssignment(context.Context, string, assignmentState) (*Assignment, error)
	Claim(context.Context, string, int) (*Assignment, error)
	Acknowledge(context.Context, string, string, string) error
	AddEvent(context.Context, string, string, string, Event) error
	Complete(context.Context, string, string, string, Result) error
	ReleaseSlots(context.Context, string, []ActiveAttempt) error
	UploadAllowed(context.Context, string, string, string) error
	SaveArtifact(context.Context, Artifact) error
	Artifact(context.Context, string, string) (Artifact, error)
	ListArtifacts(context.Context, string) ([]ArtifactInfo, error)
}

func NewID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(fmt.Errorf("generate UUID: %w", err))
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func ValidID(id string) bool {
	if len(id) != 36 || id[8] != '-' || id[13] != '-' || id[18] != '-' || id[23] != '-' {
		return false
	}
	raw := id[:8] + id[9:13] + id[14:18] + id[19:23] + id[24:]
	_, err := hex.DecodeString(raw)
	return err == nil
}

func validArtifact(name string) bool {
	return name == "report.html" || name == "results.json" || name == "author.json" || customReportArtifactKind(name) != "" || isScreenshotArtifact(name) || isEvidenceArtifact(name)
}

var screenshotNamePattern = regexp.MustCompile(`^data/[0-9a-f]{40}[.]png$`)
var evidenceNamePattern = regexp.MustCompile(`^data/[0-9a-f]{40}[.](zip|md)$`)

func isScreenshotArtifact(name string) bool { return screenshotNamePattern.MatchString(name) }
func isEvidenceArtifact(name string) bool   { return evidenceNamePattern.MatchString(name) }

func artifactAllowed(kind, name string) bool {
	if kind == "author" {
		return name == "author.json"
	}
	return (kind == "run" || kind == "validation") && (name == "report.html" || name == "results.json" || isScreenshotArtifact(name) || isEvidenceArtifact(name))
}
