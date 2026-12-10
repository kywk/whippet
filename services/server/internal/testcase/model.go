package testcase

import (
	"encoding/json"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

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

type Draft struct {
	Module            *Module                            `json:"module,omitempty"`
	Stages            []Stage                            `json:"stages,omitempty"`
	ScriptOrigin      string                             `json:"scriptOrigin"`
	WorkspaceContext  *workspacedomain.WorkspaceContext  `json:"workspaceContext,omitempty"`
	EditingSessionID  string                             `json:"editingSessionId"`
	TestID            string                             `json:"testId"`
	Revision          int                                `json:"revision"`
	Script            string                             `json:"script"`
	UpdatedAt         time.Time                          `json:"updatedAt"`
	ValidationRunID   *string                            `json:"validationRunId,omitempty"`
	ValidationStatus  string                             `json:"validationStatus,omitempty"`
	ReportURL         string                             `json:"reportUrl,omitempty"`
	WorkspaceSettings *workspacedomain.WorkspaceSettings `json:"workspaceSettings,omitempty"`
}

type Version struct {
	customReport          []byte
	HasCustomReport       bool                               `json:"hasCustomReport"`
	CustomReportPreviewID *string                            `json:"customReportPreviewId,omitempty"`
	Module                *Module                            `json:"module,omitempty"`
	Stages                []Stage                            `json:"stages,omitempty"`
	ScriptOrigin          string                             `json:"scriptOrigin"`
	WorkspaceContext      *workspacedomain.WorkspaceContext  `json:"workspaceContext,omitempty"`
	Description           string                             `json:"description"`
	BackgroundSummary     string                             `json:"backgroundSummary"`
	SuggestedTags         []string                           `json:"suggestedTags,omitempty"`
	SummaryRunID          *string                            `json:"summaryRunId"`
	EditingSessionID      *string                            `json:"editingSessionId"`
	ID                    string                             `json:"id"`
	TestID                string                             `json:"testId"`
	Revision              int                                `json:"revision"`
	Script                string                             `json:"script"`
	CreatedAt             time.Time                          `json:"createdAt"`
	ValidationRunID       *string                            `json:"validationRunId"`
	WorkspaceSettings     *workspacedomain.WorkspaceSettings `json:"workspaceSettings,omitempty"`
}

// CustomReportSnapshot returns the stored report configuration for execution.
func (v Version) CustomReportSnapshot() []byte { return v.customReport }

func (d Draft) MarshalJSON() ([]byte, error) {
	type publicDraft Draft
	d.WorkspaceContext = workspacedomain.PublicAccountContext(d.WorkspaceContext)
	return json.Marshal(publicDraft(d))
}

func (v Version) MarshalJSON() ([]byte, error) {
	type publicVersion Version
	v.WorkspaceContext = workspacedomain.PublicAccountContext(v.WorkspaceContext)
	return json.Marshal(publicVersion(v))
}

type ActiveEditingSession struct {
	ID            string    `json:"id"`
	Status        string    `json:"status"`
	DraftRevision int       `json:"draftRevision"`
	UpdatedAt     time.Time `json:"updatedAt"`
}

type EditingSummary struct {
	RunID                string   `json:"runId"`
	Status               string   `json:"status"`
	Revision             int      `json:"revision"`
	ValidationRunID      string   `json:"validationRunId"`
	Description          *string  `json:"description,omitempty"`
	BackgroundSummary    *string  `json:"backgroundSummary,omitempty"`
	Name                 *string  `json:"name,omitempty"`
	SuggestedTags        []string `json:"suggestedTags,omitempty"`
	ValidForCurrentDraft bool     `json:"validForCurrentDraft"`
}

type EditingSession struct {
	ID                  string              `json:"id"`
	TestID              string              `json:"testId"`
	WorkspaceID         string              `json:"workspaceId"`
	Status              string              `json:"status"`
	SourceVersionID     *string             `json:"sourceVersionId"`
	SourceVersion       *core.SourceVersion `json:"sourceVersion"`
	ConversationID      string              `json:"conversationId"`
	ConversationSummary *string             `json:"conversationSummary"`
	ContextRevision     int64               `json:"contextRevision"`
	Draft               *Draft              `json:"draft"`
	Summary             *EditingSummary     `json:"summary"`
	PendingRunIDs       []string            `json:"pendingRunIds"`
	ReclaimPending      bool                `json:"reclaimPending"`
	PublishedVersionID  *string             `json:"publishedVersionId"`
	CreatedAt           time.Time           `json:"createdAt"`
	ClosedAt            *time.Time          `json:"closedAt"`
	TestDeleted         bool                `json:"testDeleted,omitempty"`
}

type Module struct {
	Slug           string `json:"slug"`
	ModuleKind     string `json:"moduleKind"`
	ExportName     string `json:"exportName"`
	Signature      string `json:"signature"`
	Inputs         string `json:"inputs"`
	Returns        string `json:"returns"`
	Preconditions  string `json:"preconditions"`
	Postconditions string `json:"postconditions"`
	Harness        string `json:"harness"`
}

type StageArgument struct {
	Kind    string          `json:"kind"`
	Value   json.RawMessage `json:"value,omitempty"`
	StageID string          `json:"stageId,omitempty"`
	Path    []string        `json:"path,omitempty"`
}
type Stage struct {
	ID              string                   `json:"id"`
	Title           string                   `json:"title"`
	Kind            string                   `json:"kind"`
	ModuleTestID    string                   `json:"moduleTestId,omitempty"`
	ModuleVersionID string                   `json:"moduleVersionId,omitempty"`
	Args            map[string]StageArgument `json:"args,omitempty"`
	Bind            string                   `json:"bind,omitempty"`
	Script          string                   `json:"script,omitempty"`
}
type VersionDependency struct {
	ModuleTestID    string `json:"moduleTestId"`
	ModuleVersionID string `json:"moduleVersionId"`
}

func (a StageArgument) MarshalJSON() ([]byte, error) {
	if a.Kind == "binding" {
		path := a.Path
		if path == nil {
			path = []string{}
		}
		return json.Marshal(struct {
			Kind    string   `json:"kind"`
			StageID string   `json:"stageId"`
			Path    []string `json:"path"`
		}{a.Kind, a.StageID, path})
	}
	var value any
	if err := json.Unmarshal(a.Value, &value); err != nil {
		return nil, err
	}
	return json.Marshal(struct {
		Kind  string `json:"kind"`
		Value any    `json:"value"`
	}{a.Kind, value})
}

type TestMetadataPatch struct {
	MetadataRevision  int       `json:"metadataRevision"`
	Description       *string   `json:"description"`
	BackgroundSummary *string   `json:"backgroundSummary"`
	Tags              *[]string `json:"tags"`
}

type CatalogReference struct {
	TestID    string `json:"testId"`
	VersionID string `json:"versionId"`
}
type CatalogModule struct {
	TestID           string             `json:"testId"`
	VersionID        string             `json:"versionId"`
	Name             string             `json:"name"`
	Description      string             `json:"description"`
	Module           Module             `json:"module"`
	ValidationRunID  *string            `json:"validationRunId"`
	ValidationStatus string             `json:"validationStatus"`
	ReferencedBy     []CatalogReference `json:"referencedBy"`
}

type TestReplacement struct {
	SourceTest Test `json:"sourceTest"`
	Test       Test `json:"test"`
}

type HistoryQuery struct {
	Limit int
	After string
}

type HistoryPage[T any] struct {
	Items     []T     `json:"items"`
	NextAfter *string `json:"nextAfter"`
}

type VersionSummary struct {
	ID                string    `json:"id"`
	TestID            string    `json:"testId"`
	Revision          int       `json:"revision"`
	CreatedAt         time.Time `json:"createdAt"`
	ValidationRunID   *string   `json:"validationRunId"`
	ScriptOrigin      string    `json:"scriptOrigin"`
	Description       string    `json:"description"`
	PreviousVersionID *string   `json:"previousVersionId"`
	HasCustomReport   bool      `json:"hasCustomReport"`
}
