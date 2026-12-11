package testcase

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

// RunStore performs Run operations in the transaction opened by the caller.
type RunStore interface {
	BuildValidationBundle(context.Context, core.QueryDB, DraftState) (ValidationBundle, error)
	InsertValidationRun(context.Context, *sql.Tx, ValidationRun) error
	ReadValidationProof(context.Context, *sql.Tx, DraftState, bool) (PublicationProof, error)
	RunReclaimed(context.Context, core.QueryDB, string) bool
	PendingEditingRuns(context.Context, core.QueryDB, string) ([]string, bool, error)
	HasPendingEditingRuns(context.Context, core.QueryDB, string) (bool, error)
	CancelEditingRuns(context.Context, *sql.Tx, string) error
}

type ValidationBundle interface {
	Hash() (string, error)
	Entry() string
	Origin() string
	FilesJSON() string
	MetadataJSON() string
	HasModule() bool
}

type ValidationSource struct {
	AuthorRunID, PlanID string
	ReportPreview       json.RawMessage
}

type ValidationRun struct {
	ID, Script, Hash, Origin    string
	Draft                       DraftState
	AuthorizationRevision       *int64
	ScopeProposalID, BundleHash *string
	Files, Metadata, Report     any
}

// ValidationAdmission returns the write to perform once the Run exists.
// Both the admission read and dispatch write use the caller's transaction.
type ValidationAdmission func(context.Context, *sql.Tx, string, ValidationSource) (func(string) error, error)

type Authoring interface {
	ReplacementPrompt(context.Context, *sql.Tx, EditingSession, string, int) (string, error)
	CreateEditingConversation(context.Context, *sql.Tx, string, string, string) error
	StartReplacementAuthor(context.Context, *sql.Tx, DraftState, EditingSession, string) error
	ReadEditingSummary(context.Context, core.QueryDB, EditingSession, DraftState) (*EditingSummary, error)
	AcceptedSummary(context.Context, *sql.Tx, EditingSession, DraftState, string, PublicationProof) (PublicationSummary, error)
}

type PublicationSummary struct {
	Description, BackgroundSummary string
	Name                           *string
	SuggestedTags                  []string
}

type ModuleEvidenceReader func(context.Context, *sql.Tx, DraftState) (string, error)
type PublicationReportReader func(context.Context, *sql.Tx, DraftState) (any, *string, error)

type WorkspaceReader interface {
	CurrentWorkspace(context.Context, core.QueryDB, string, bool) (workspace.Workspace, error)
	ForTest(context.Context, core.QueryDB, string) (workspace.Workspace, error)
	ContextForTest(context.Context, core.QueryDB, string) (*workspace.WorkspaceContext, error)
	RequireActiveWorkspace(context.Context, *sql.Tx, string) error
}

type store struct {
	db *sql.DB
}

type Service struct {
	store             store
	workspaces        WorkspaceReader
	runs              RunStore
	admit             ValidationAdmission
	author            Authoring
	moduleEvidence    ModuleEvidenceReader
	publicationReport PublicationReportReader
	validateModule    ModuleArgumentValidator
}

func NewService(db *sql.DB, workspaces WorkspaceReader, runs RunStore, admit ValidationAdmission, author Authoring, moduleEvidence ModuleEvidenceReader, publicationReport PublicationReportReader, validateModule ModuleArgumentValidator) *Service {
	return &Service{
		store: store{db: db}, workspaces: workspaces, runs: runs, admit: admit, author: author,
		moduleEvidence: moduleEvidence, publicationReport: publicationReport, validateModule: validateModule,
	}
}

func (s *Service) executionForDraft(ctx context.Context, tx *sql.Tx, d DraftState) (*int64, *string, error) {
	w, err := s.workspaces.ForTest(ctx, tx, d.TestID)
	if err != nil {
		return nil, nil, err
	}
	return workspace.ExecutionBinding(w, d.ScriptOrigin, d.WorkspaceContext)
}

// RefreshWorkspaceDrafts runs inside the transaction that changed the Workspace.
func (s *Service) RefreshWorkspaceDrafts(ctx context.Context, tx *sql.Tx, id string, secrets bool) error {
	if err := lockWorkspaceTests(ctx, tx, id); err != nil {
		return err
	}
	w, err := s.workspaces.CurrentWorkspace(ctx, tx, id, secrets)
	if err != nil {
		return err
	}
	return refreshWorkspaceRevisions(ctx, tx, id, w)
}
