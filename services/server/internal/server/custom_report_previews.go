package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/whippet/whippet/services/server/internal/run"
)

const previewReportPrefix = "custom-report-preview-"

type customReportPreviewRequest struct {
	customReportRevision
	RequestID       string  `json:"requestId"`
	SourcePreviewID *string `json:"sourcePreviewId"`
}

type customReportPreview struct {
	ID              string                `json:"id"`
	DraftRevision   int                   `json:"draftRevision"`
	EvidenceRunID   string                `json:"evidenceRunId"`
	Settings        *customReportSettings `json:"settings"`
	Status          string                `json:"status"`
	RunStatus       string                `json:"runStatus"`
	ReportURL       string                `json:"reportUrl,omitempty"`
	IndexURL        string                `json:"indexUrl,omitempty"`
	SourcePreviewID *string               `json:"sourcePreviewId,omitempty"`
	CreatedAt       time.Time             `json:"createdAt"`
	validationRunID string
	captureHash     string
	displayHash     string
	indexStatus     string
	attemptID       *string
}

func previewArtifactID(name string) (string, bool) {
	if !strings.HasPrefix(name, previewReportPrefix) || !strings.HasSuffix(name, ".html") {
		return "", false
	}
	id := strings.TrimSuffix(strings.TrimPrefix(name, previewReportPrefix), ".html")
	return id, ValidID(id)
}

const customReportPreviewSelect = `SELECT p.id,p.draft_revision,p.validation_run_id,p.evidence_run_id,p.source_preview_id,p.settings,p.capture_hash,p.display_hash,
 p.created_at,r.status,r.attempt_id,
 EXISTS(SELECT FROM artifacts a WHERE a.run_id=r.id AND a.attempt_id=r.attempt_id AND a.name='` + customReportHTML + `'),` + run.CustomReportIndexStatusSQL + `
 FROM custom_report_previews p JOIN runs r
 ON r.id=p.evidence_run_id AND r.editing_session_id=p.editing_session_id AND r.draft_revision=p.draft_revision AND r.custom_report IS NOT NULL`

func scanCustomReportPreview(row scanner) (customReportPreview, error) {
	var preview customReportPreview
	var raw []byte
	var hasHTML bool
	err := row.Scan(&preview.ID, &preview.DraftRevision, &preview.validationRunID, &preview.EvidenceRunID, &preview.SourcePreviewID,
		&raw, &preview.captureHash, &preview.displayHash, &preview.CreatedAt, &preview.RunStatus, &preview.attemptID, &hasHTML, &preview.indexStatus)
	if err != nil {
		return preview, dbError(err)
	}
	preview.Settings, err = decodeCustomReport(raw)
	if err != nil {
		return preview, err
	}
	preview.CreatedAt = preview.CreatedAt.UTC()
	run := Run{ID: preview.EvidenceRunID, Status: preview.RunStatus, CustomReportEnabled: true}
	render := preview.indexStatus != "" && (preview.SourcePreviewID != nil || !hasHTML)
	run.SetCustomReportStatus(hasHTML || render && preview.SourcePreviewID != nil, preview.indexStatus)
	preview.Status, preview.ReportURL = run.CustomReportStatus, run.CustomReportURL
	if preview.indexStatus != "" {
		preview.IndexURL = "/api/runs/" + preview.EvidenceRunID + "/artifacts/" + customReportIndex
	}
	if render {
		preview.ReportURL = "/api/runs/" + preview.EvidenceRunID + "/artifacts/" + previewReportPrefix + preview.ID + ".html"
	}
	return preview, nil
}

func readCustomReportPreview(ctx context.Context, q queryDB, testID, sessionID, previewID string) (customReportPreview, error) {
	return scanCustomReportPreview(q.QueryRowContext(ctx, customReportPreviewSelect+`
 WHERE p.id=$1 AND p.editing_session_id=$2 AND r.test_id=$3`, previewID, sessionID, testID))
}

// The caller holds the active Test and draft locks. The receipt binds the settings
// CAS and optional source preview to the original request before any work is inserted.
func (p *Postgres) createCustomReportPreview(ctx context.Context, tx *sql.Tx, draft draftState, state customReportSession, req customReportPreviewRequest, authorRun string) (customReportPreview, error) {
	if !ValidID(req.RequestID) || req.Revision < 1 || req.StateRevision < 0 {
		return customReportPreview{}, ErrInvalid
	}
	req.RequestID = strings.ToLower(req.RequestID)
	if req.SourcePreviewID != nil {
		if !ValidID(*req.SourcePreviewID) {
			return customReportPreview{}, ErrInvalid
		}
		source := strings.ToLower(*req.SourcePreviewID)
		req.SourcePreviewID = &source
	}
	hash := scriptHash(jsonText(req))
	var existing, previousHash string
	err := tx.QueryRowContext(ctx, `SELECT id,request_hash FROM custom_report_previews WHERE editing_session_id=$1 AND request_id=$2`,
		draft.EditingSessionID, req.RequestID).Scan(&existing, &previousHash)
	if err == nil {
		if previousHash != hash {
			return customReportPreview{}, ErrConflict
		}
		return readCustomReportPreview(ctx, tx, draft.TestID, draft.EditingSessionID, existing)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return customReportPreview{}, err
	}
	if err := checkCustomReportRevision(state, req.customReportRevision); err != nil {
		return customReportPreview{}, err
	}
	if !state.BehaviorConfirmed || state.Decision != reportConfigure || state.Candidate == nil ||
		(authorRun != "" && stringValue(state.PreviewRequestID) != req.RequestID) {
		return customReportPreview{}, ErrConflict
	}
	if err := p.checkCustomReportValidation(ctx, tx, draft); err != nil {
		return customReportPreview{}, err
	}
	if err := checkCustomReportSteps(draft.Script, state.Candidate); err != nil {
		return customReportPreview{}, err
	}
	digest := customReportCaptureHash(state.Candidate)
	var evidenceRunID string
	if req.SourcePreviewID == nil {
		run, err := p.enqueueValidation(ctx, tx, draft, validationSource{authorRunID: authorRun, reportPreview: state.Candidate})
		if err != nil {
			return customReportPreview{}, err
		}
		evidenceRunID = run.ID
	} else {
		source, err := readCustomReportPreview(ctx, tx, draft.TestID, draft.EditingSessionID, *req.SourcePreviewID)
		if err != nil {
			return customReportPreview{}, err
		}
		if source.DraftRevision != draft.Revision || source.validationRunID != stringValue(draft.ValidationRunID) ||
			source.captureHash != digest || !Terminal(source.RunStatus) || source.indexStatus == "" {
			return customReportPreview{}, fmt.Errorf("%w: capture settings changed or evidence is unavailable; run a new preview", ErrConflict)
		}
		evidenceRunID = source.EvidenceRunID
	}
	id, settings := NewID(), jsonText(state.Candidate)
	if _, err = tx.ExecContext(ctx, `INSERT INTO custom_report_previews
 (id,editing_session_id,request_id,request_hash,draft_revision,validation_run_id,evidence_run_id,source_preview_id,settings,capture_hash,display_hash)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, id, draft.EditingSessionID, req.RequestID, hash, draft.Revision,
		draft.ValidationRunID, evidenceRunID, req.SourcePreviewID, settings, digest, scriptHash(settings)); err != nil {
		return customReportPreview{}, err
	}
	state.LatestPreviewID, state.PreviewRequestID, state.AdoptedPreviewID = &id, nil, nil
	if err := saveCustomReportSession(ctx, tx, draft, &state); err != nil {
		return customReportPreview{}, err
	}
	return readCustomReportPreview(ctx, tx, draft.TestID, draft.EditingSessionID, id)
}
