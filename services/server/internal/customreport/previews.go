package customreport

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

const previewReportPrefix = "custom-report-preview-"

type PreviewRequest struct {
	ExpectedRevision
	RequestID       string  `json:"requestId"`
	SourcePreviewID *string `json:"sourcePreviewId"`
}

type Preview struct {
	ID               string                    `json:"id"`
	DraftRevision    int                       `json:"draftRevision"`
	EvidenceRunID    string                    `json:"evidenceRunId"`
	Settings         *run.CustomReportSettings `json:"settings"`
	Status           string                    `json:"status"`
	RunStatus        string                    `json:"runStatus"`
	ReportURL        string                    `json:"reportUrl,omitempty"`
	IndexURL         string                    `json:"indexUrl,omitempty"`
	SourcePreviewID  *string                   `json:"sourcePreviewId,omitempty"`
	CreatedAt        time.Time                 `json:"createdAt"`
	editingSessionID string
	validationRunID  string
	captureHash      string
	displayHash      string
	indexStatus      string
	attemptID        *string
}

func PreviewArtifactID(name string) (string, bool) {
	if !strings.HasPrefix(name, previewReportPrefix) || !strings.HasSuffix(name, ".html") {
		return "", false
	}
	id := strings.TrimSuffix(strings.TrimPrefix(name, previewReportPrefix), ".html")
	return id, core.ValidID(id)
}

func (s *Service) ReadPreview(ctx context.Context, testID, sessionID, previewID string) (Preview, error) {
	return s.readPreview(ctx, s.store.db, testID, sessionID, previewID)
}

func (s *Service) readPreview(ctx context.Context, q core.QueryDB, testID, sessionID, previewID string) (Preview, error) {
	preview, raw, err := s.store.readPreview(ctx, q, sessionID, previewID)
	if err != nil {
		return preview, err
	}
	return s.resolvePreview(ctx, q, &testID, preview, raw)
}

func (s *Service) resolvePreview(ctx context.Context, q core.QueryDB, testID *string, preview Preview, raw []byte) (Preview, error) {
	evidence, err := s.evidence.ReadPreviewEvidence(ctx, q, preview.EvidenceRunID, testID, preview.editingSessionID, preview.DraftRevision)
	if err != nil {
		return preview, err
	}
	preview.RunStatus, preview.attemptID, preview.indexStatus = evidence.Status, evidence.AttemptID, evidence.IndexStatus
	preview.Settings, err = run.DecodeCustomReport(raw)
	if err != nil {
		return preview, err
	}
	preview.CreatedAt = preview.CreatedAt.UTC()
	summary := run.Run{ID: preview.EvidenceRunID, Status: preview.RunStatus, CustomReportEnabled: true}
	render := preview.indexStatus != "" && (preview.SourcePreviewID != nil || !evidence.HasHTML)
	summary.SetCustomReportStatus(evidence.HasHTML || render && preview.SourcePreviewID != nil, preview.indexStatus)
	preview.Status, preview.ReportURL = summary.CustomReportStatus, summary.CustomReportURL
	if preview.indexStatus != "" {
		preview.IndexURL = "/api/runs/" + preview.EvidenceRunID + "/artifacts/" + run.CustomReportIndex
	}
	if render {
		preview.ReportURL = "/api/runs/" + preview.EvidenceRunID + "/artifacts/" + previewReportPrefix + preview.ID + ".html"
	}
	return preview, nil
}

// The caller holds the active Test and draft locks. The receipt binds the settings
// CAS and optional source preview to the original request before any work is inserted.
func (s *Service) createPreview(ctx context.Context, tx *sql.Tx, draft testcase.DraftState, state SessionState, req PreviewRequest, authorRun string) (Preview, error) {
	if !core.ValidID(req.RequestID) || req.Revision < 1 || req.StateRevision < 0 {
		return Preview{}, core.ErrInvalid
	}
	req.RequestID = strings.ToLower(req.RequestID)
	if req.SourcePreviewID != nil {
		if !core.ValidID(*req.SourcePreviewID) {
			return Preview{}, core.ErrInvalid
		}
		source := strings.ToLower(*req.SourcePreviewID)
		req.SourcePreviewID = &source
	}
	hash := core.ScriptHash(core.JSONText(req))
	existing, previousHash, err := s.store.previewReceipt(ctx, tx, draft.EditingSessionID, req.RequestID)
	if err != nil {
		return Preview{}, err
	}
	if existing != "" {
		if previousHash != hash {
			return Preview{}, core.ErrConflict
		}
		return s.readPreview(ctx, tx, draft.TestID, draft.EditingSessionID, existing)
	}
	if err := checkCustomReportRevision(state, req.ExpectedRevision); err != nil {
		return Preview{}, err
	}
	if !state.BehaviorConfirmed || state.Decision != Configure || state.Candidate == nil ||
		(authorRun != "" && core.StringValue(state.PreviewRequestID) != req.RequestID) {
		return Preview{}, core.ErrConflict
	}
	if err := s.checkValidation(ctx, tx, draft); err != nil {
		return Preview{}, err
	}
	if err := checkCustomReportSteps(draft.Script, state.Candidate); err != nil {
		return Preview{}, err
	}
	digest := customReportCaptureHash(state.Candidate)
	var evidenceRunID string
	if req.SourcePreviewID == nil {
		evidenceID, err := s.enqueuePreview(ctx, tx, draft, state.Candidate, authorRun)
		if err != nil {
			return Preview{}, err
		}
		evidenceRunID = evidenceID
	} else {
		source, err := s.readPreview(ctx, tx, draft.TestID, draft.EditingSessionID, *req.SourcePreviewID)
		if err != nil {
			return Preview{}, err
		}
		if source.DraftRevision != draft.Revision || source.validationRunID != core.StringValue(draft.ValidationRunID) ||
			source.captureHash != digest || !core.Terminal(source.RunStatus) || source.indexStatus == "" {
			return Preview{}, fmt.Errorf("%w: capture settings changed or evidence is unavailable; run a new preview", core.ErrConflict)
		}
		evidenceRunID = source.EvidenceRunID
	}
	id, settings := core.NewID(), core.JSONText(state.Candidate)
	if err := s.store.savePreview(ctx, tx, draft, req, id, hash, evidenceRunID, settings, digest); err != nil {
		return Preview{}, err
	}
	state.LatestPreviewID, state.PreviewRequestID, state.AdoptedPreviewID = &id, nil, nil
	if err := s.store.saveSession(ctx, tx, draft, &state); err != nil {
		return Preview{}, err
	}
	return s.readPreview(ctx, tx, draft.TestID, draft.EditingSessionID, id)
}
