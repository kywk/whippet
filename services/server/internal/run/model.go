package run

import (
	"encoding/json"
	"time"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

type Run struct {
	AuthorEngine          string                       `json:"authorEngine"`
	AuthorPartial         *author.AuthorPartial        `json:"authorPartial,omitempty"`
	AuthorPartialReason   string                       `json:"authorPartialReason,omitempty"`
	ScriptOrigin          string                       `json:"scriptOrigin"`
	AuthorizationRevision *int64                       `json:"-"`
	ScopeProposalID       *string                      `json:"-"`
	WorkspaceID           string                       `json:"workspaceId"`
	ID                    string                       `json:"id"`
	TestID                *string                      `json:"testId"`
	WorkspaceContext      *workspace.WorkspaceContext  `json:"workspaceContext,omitempty"`
	Status                string                       `json:"status"`
	CreatedAt             time.Time                    `json:"createdAt"`
	StartedAt             *time.Time                   `json:"startedAt,omitempty"`
	FinishedAt            *time.Time                   `json:"finishedAt,omitempty"`
	Error                 string                       `json:"error,omitempty"`
	GatewayReasonCode     string                       `json:"gatewayReasonCode,omitempty"`
	ReportURL             string                       `json:"reportUrl,omitempty"`
	CustomReportEnabled   bool                         `json:"customReportEnabled"`
	CustomReportURL       string                       `json:"customReportUrl,omitempty"`
	CustomReportStatus    string                       `json:"customReportStatus,omitempty"`
	FeedbackReportURL     string                       `json:"feedbackReportUrl,omitempty"`
	Kind                  string                       `json:"kind"`
	DraftRevision         *int                         `json:"draftRevision,omitempty"`
	VersionID             *string                      `json:"versionId,omitempty"`
	WorkspaceSettings     *workspace.WorkspaceSettings `json:"workspaceSettings,omitempty"`
	EditingSessionID      *string                      `json:"editingSessionId"`
	AuthorMode            string                       `json:"authorMode,omitempty"`
	AuthorRepliedOnly     bool                         `json:"authorRepliedOnly,omitempty"`
	ProgressEvents        []string                     `json:"progressEvents,omitempty"`
}

// Run, Draft and Version are public status views. Dispatch serializes the
// immutable WorkspaceContext directly for the trusted Manager.
func (r Run) MarshalJSON() ([]byte, error) {
	type publicRun Run
	r.WorkspaceContext = workspace.PublicAccountContext(r.WorkspaceContext)
	return json.Marshal(publicRun(r))
}

func (r Run) AuthorRunID() string       { return r.ID }
func (r Run) AuthorDraftRevision() *int { return r.DraftRevision }

type Result struct {
	LoginVerification json.RawMessage    `json:"loginVerification,omitempty"`
	LoginShapeInvalid bool               `json:"-"`
	Retest            *RetestObservation `json:"retest,omitempty"`
	TargetOrigin      string             `json:"targetOrigin,omitempty"`
	Assertion         string             `json:"assertion,omitempty"`
	Status            string             `json:"status"`
	Error             string             `json:"error,omitempty"`
}

func (r Result) Valid() bool {
	return r.Status == "succeeded" || r.Status == "failed" || r.Status == "timed_out" || r.Status == "cancelled"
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

type RunOptions struct {
	VersionID    string `json:"versionId"`
	CustomReport *bool  `json:"customReport"`
}
