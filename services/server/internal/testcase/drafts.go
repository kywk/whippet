package testcase

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/whippet/whippet/services/server/internal/core"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

const MaxScriptBytes = 2 << 20

type DraftState struct {
	Draft
	Hash                 string
	TimeoutMS            int
	SummaryRunID         *string
	SummaryDescription   *string
	SummaryBackground    *string
	SummaryName          *string
	SummarySuggestedTags []string
}

type PublicationProof struct {
	Bundle                   ValidationBundle
	ExpectedBundle           ValidationBundle
	ID, TestID, Kind, Status string
	Revision                 int
	Script, Hash             string
	TimeoutMS                int
	ReportReady              bool
	Settings                 *workspacedomain.WorkspaceSettings
	SessionID                *string
	AttemptID                string
	WorkspaceContext         *workspacedomain.WorkspaceContext
	ScriptOrigin             string
}

func CheckPublication(revision int, confirmed bool, d DraftState, v PublicationProof) error {
	if !confirmed {
		return fmt.Errorf("%w: confirmed must be true", core.ErrInvalid)
	}
	if err := core.CheckRevision(revision, d.Revision); err != nil {
		return err
	}
	expectedScript, expectedOrigin := d.Script, d.ScriptOrigin
	if v.ExpectedBundle != nil {
		if v.Bundle == nil {
			return core.ErrConflict
		}
		actual, err := v.Bundle.Hash()
		if err != nil {
			return core.ErrConflict
		}
		expected, err := v.ExpectedBundle.Hash()
		if err != nil || actual != expected {
			return core.ErrConflict
		}
		expectedScript, expectedOrigin = v.ExpectedBundle.Entry(), v.ExpectedBundle.Origin()
	} else if v.Bundle != nil {
		return core.ErrConflict
	}
	if d.ValidationRunID == nil || *d.ValidationRunID != v.ID || v.TestID != d.TestID ||
		v.Kind != "validation" || v.Revision != d.Revision || v.Script != expectedScript ||
		v.Hash != core.ScriptHash(expectedScript) || d.Hash != core.ScriptHash(d.Script) || v.TimeoutMS != d.TimeoutMS ||
		d.WorkspaceSettings == nil || v.Settings == nil || d.WorkspaceSettings.TimeoutMS != d.TimeoutMS ||
		expectedOrigin != v.ScriptOrigin || !workspacedomain.SameSettings(d.WorkspaceSettings, v.Settings) || !workspacedomain.SameContext(d.WorkspaceContext, v.WorkspaceContext) || (d.EditingSessionID != "" && (v.SessionID == nil || *v.SessionID != d.EditingSessionID)) {
		return fmt.Errorf("%w: validation must match the current draft snapshot", core.ErrConflict)
	}
	if v.Status != "succeeded" {
		return fmt.Errorf("%w: current revision has not passed validation", core.ErrConflict)
	}
	if !v.ReportReady {
		return fmt.Errorf("%w: validation report is not saved or readable", core.ErrConflict)
	}
	return nil
}

func (s *Service) CreateTest(ctx context.Context, workspaceID, name, description string) (Test, error) {
	return s.CreatePlatformTest(ctx, workspaceID, name, description, "test", nil)
}

func (s *Service) SaveDraft(ctx context.Context, testID, sessionID string, revision int, script string) (Draft, error) {
	if len(script) > MaxScriptBytes {
		return Draft{}, fmt.Errorf("%w: script exceeds 2 MiB", core.ErrInvalid)
	}
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return Draft{}, err
	}
	defer tx.Rollback()
	d, _, err := RequireEditingDraft(ctx, tx, testID, sessionID)
	if err != nil {
		return Draft{}, err
	}
	if err := core.CheckRevision(revision, d.Revision); err != nil {
		return Draft{}, err
	}
	kind, err := TestKind(ctx, tx, testID)
	if err != nil {
		return Draft{}, err
	}
	if kind == "usecase" {
		return Draft{}, fmt.Errorf("%w: Use Case editing requires Compose", core.ErrConflict)
	}
	d, err = SaveDraftScript(ctx, tx, d, script, "manual")
	if err != nil {
		return Draft{}, err
	}
	if err := tx.Commit(); err != nil {
		return Draft{}, err
	}
	return d.Draft, nil
}

func (s *Service) ValidateDraft(ctx context.Context, testID, sessionID string, revision int, readRun func(string, *sql.Tx) error) error {
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	d, _, err := RequireEditingDraft(ctx, tx, testID, sessionID)
	if err != nil {
		return err
	}
	if err := core.CheckRevision(revision, d.Revision); err != nil {
		return err
	}
	if strings.TrimSpace(d.Script) == "" {
		return fmt.Errorf("%w: save a non-empty script before validation", core.ErrInvalid)
	}
	if _, _, err := s.executionForDraft(ctx, tx, d); err != nil {
		return err
	}
	id, err := s.EnqueueValidation(ctx, tx, d, ValidationSource{})
	if err != nil {
		return err
	}
	if err := readRun(id, tx); err != nil {
		return err
	}
	return tx.Commit()
}

// EnqueueValidation is reused by author completion within the caller's transaction.
func (s *Service) EnqueueValidation(ctx context.Context, tx *sql.Tx, d DraftState, source ValidationSource) (string, error) {
	kind, err := TestKind(ctx, tx, d.TestID)
	if err != nil {
		return "", err
	}
	if kind == "usecase" {
		return "", fmt.Errorf("%w: Use Case validation requires Compose", core.ErrConflict)
	}
	bundle, err := s.runs.BuildValidationBundle(ctx, tx, d)
	if err != nil {
		return "", err
	}
	return s.EnqueueValidationSnapshot(ctx, tx, d, bundle, source)
}

// Compose calls this only after its own Plan and candidate checks.
func (s *Service) EnqueueValidationSnapshot(ctx context.Context, tx *sql.Tx, d DraftState, bundle ValidationBundle, source ValidationSource) (string, error) {
	// A pending external candidate cannot be dispatched by another draft endpoint.
	if d.Module != nil {
		var held bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM plan_module_candidates c
 JOIN interactive_execution e ON e.candidate_id=c.id AND e.plan_id=c.plan_id
 WHERE c.test_id=$1 AND c.editing_session_id=$2 AND c.revision=$3 AND e.state IN ('waiting_approval','cancelled')
 AND c.source_run_id::text<>$4)`, d.TestID, d.EditingSessionID, d.Revision, source.AuthorRunID).Scan(&held); err != nil {
			return "", err
		}
		if held {
			return "", core.ErrConflict
		}
	}
	run := ValidationRun{Draft: d, Script: d.Script, Hash: d.Hash, Origin: d.ScriptOrigin}
	if bundle != nil {
		digest, err := bundle.Hash()
		if err != nil {
			return "", err
		}
		run.Script, run.Hash, run.Origin = bundle.Entry(), core.ScriptHash(bundle.Entry()), bundle.Origin()
		run.Files, run.Metadata, run.BundleHash = bundle.FilesJSON(), bundle.MetadataJSON(), &digest
	}
	w, err := s.workspaces.ForTest(ctx, tx, d.TestID)
	if err != nil {
		return "", err
	}
	if err := s.workspaces.RequireActiveWorkspace(ctx, tx, w.ID); err != nil {
		return "", err
	}
	run.AuthorizationRevision, run.ScopeProposalID, err = workspacedomain.ExecutionBinding(w, run.Origin, d.WorkspaceContext)
	if err != nil {
		return "", err
	}
	var dispatch func(string) error
	if source.ReportPreview == nil {
		dispatch, err = s.admit(ctx, tx, w.ID, source)
		if err != nil {
			return "", err
		}
	}
	if bundle != nil && bundle.HasModule() {
		if _, err := reserveModuleVersion(ctx, tx, d, *run.BundleHash); err != nil {
			return "", err
		}
	}
	run.ID = core.NewID()
	if source.ReportPreview != nil {
		run.Report = string(source.ReportPreview)
	}
	if err := s.runs.InsertValidationRun(ctx, tx, run); err != nil {
		return "", err
	}
	if dispatch != nil {
		if err := dispatch(run.ID); err != nil {
			return "", err
		}
	}
	if source.ReportPreview == nil {
		if err := bindDraftValidation(ctx, tx, d.TestID, run.ID); err != nil {
			return "", err
		}
	}
	return run.ID, nil
}

func (s *Service) Publish(ctx context.Context, testID, sessionID string, revision int, summaryID string, confirmed bool) (Version, error) {
	if !confirmed || !core.ValidID(sessionID) || !core.ValidID(summaryID) {
		return Version{}, core.ErrInvalid
	}
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return Version{}, err
	}
	defer tx.Rollback()
	if _, err = LockEditingTest(ctx, tx, testID); err != nil {
		return Version{}, err
	}
	session, err := ReadEditing(ctx, tx, testID, sessionID)
	if err != nil {
		return Version{}, err
	}
	if session.Status == "published" {
		return readPublishedSessionVersion(ctx, tx, sessionID, revision, summaryID)
	}
	if session.Status != "active" {
		return Version{}, core.ErrConflict
	}
	d, err := LockDraftState(ctx, tx, testID)
	if err != nil {
		return Version{}, err
	}
	if d.EditingSessionID != sessionID {
		return Version{}, core.ErrConflict
	}
	if _, _, err := s.executionForDraft(ctx, tx, d); err != nil {
		return Version{}, err
	}
	kind, err := SummaryTargetKind(ctx, tx, testID)
	if err != nil {
		return Version{}, err
	}
	proof, err := s.runs.ReadValidationProof(ctx, tx, d, true)
	if err != nil {
		return Version{}, err
	}
	if err = CheckPublication(revision, confirmed, d, proof); err != nil {
		return Version{}, err
	}
	output, err := s.author.AcceptedSummary(ctx, tx, session, d, summaryID, proof)
	if err != nil {
		return Version{}, err
	}
	if kind == "module" {
		if !s.runs.RunReclaimed(ctx, tx, proof.ID) || !s.runs.RunReclaimed(ctx, tx, summaryID) {
			return Version{}, core.ErrConflict
		}
		hash, err := s.moduleEvidence(ctx, tx, d)
		if err != nil {
			return Version{}, err
		}
		id, err := moduleVersionCandidate(ctx, tx, d, hash)
		if err != nil {
			return Version{}, core.ErrConflict
		}
		name := output.Name
		if name == nil {
			value, err := testName(ctx, tx, testID)
			if err != nil {
				return Version{}, err
			}
			name = &value
		}
		published, err := PublishBatchVersion(ctx, tx, id, d, session, summaryID, "", hash, output.Description, output.BackgroundSummary, *name, output.SuggestedTags)
		if err != nil {
			return Version{}, err
		}
		return published, tx.Commit()
	}
	report, reportPreviewID, err := s.publicationReport(ctx, tx, d)
	if err != nil {
		return Version{}, err
	}
	published, err := publishTestVersion(ctx, tx, d, proof.ID, summaryID, output, report, reportPreviewID)
	if err != nil {
		return Version{}, err
	}
	if err = tx.Commit(); err != nil {
		return Version{}, err
	}
	return published, nil
}
