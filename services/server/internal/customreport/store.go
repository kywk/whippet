package customreport

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

type store struct {
	db *sql.DB
}

func (store) readSession(ctx context.Context, q core.QueryDB, d testcase.DraftState) (SessionState, error) {
	state := SessionState{
		DraftRevision: d.Revision, ValidationReady: d.ValidationRunID != nil && d.ValidationStatus == "succeeded" && d.ReportURL != "",
		Decision: Undecided,
	}
	var revision int
	var decision, validation string
	var raw []byte
	var preview, adopted, request *string
	err := q.QueryRowContext(ctx, `SELECT state_revision,draft_revision,validation_run_id,decision,candidate,latest_preview_id,adopted_preview_id,preview_request_id
 FROM custom_report_sessions WHERE editing_session_id=$1`, d.EditingSessionID).
		Scan(&state.StateRevision, &revision, &validation, &decision, &raw, &preview, &adopted, &request)
	if errors.Is(err, sql.ErrNoRows) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	if state.ValidationReady && revision == d.Revision && validation == core.StringValue(d.ValidationRunID) {
		state.BehaviorConfirmed, state.Decision = true, decision
		state.LatestPreviewID, state.PreviewRequestID = preview, request
		state.AdoptedPreviewID = adopted
		state.Candidate, err = run.DecodeCustomReport(raw)
	}
	return state, err
}

func (store) saveSession(ctx context.Context, tx *sql.Tx, d testcase.DraftState, state *SessionState) error {
	var candidate any
	if state.Candidate != nil {
		candidate = core.JSONText(state.Candidate)
	}
	state.StateRevision++
	_, err := tx.ExecContext(ctx, `INSERT INTO custom_report_sessions(editing_session_id,state_revision,draft_revision,validation_run_id,decision,candidate,latest_preview_id,preview_request_id,adopted_preview_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT(editing_session_id) DO UPDATE SET
 state_revision=EXCLUDED.state_revision,draft_revision=EXCLUDED.draft_revision,validation_run_id=EXCLUDED.validation_run_id,
 decision=EXCLUDED.decision,candidate=EXCLUDED.candidate,latest_preview_id=EXCLUDED.latest_preview_id,preview_request_id=EXCLUDED.preview_request_id,
 adopted_preview_id=EXCLUDED.adopted_preview_id`,
		d.EditingSessionID, state.StateRevision, d.Revision, d.ValidationRunID, state.Decision, candidate, state.LatestPreviewID, state.PreviewRequestID, state.AdoptedPreviewID)
	return err
}

func (store) previewRequestConsumed(ctx context.Context, q core.QueryDB, sessionID string, requestID *string) (bool, error) {
	var consumed bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM custom_report_previews WHERE editing_session_id=$1 AND request_id=$2)`,
		sessionID, requestID).Scan(&consumed)
	return consumed, err
}

func (store) readAdoption(ctx context.Context, tx *sql.Tx, testID, sessionID, actorID, requestID, requestHash string) (*SessionState, error) {
	var raw []byte
	var storedHash string
	err := tx.QueryRowContext(ctx, `SELECT a.request_hash,a.response FROM custom_report_adoptions a
 JOIN editing_sessions e ON e.id=a.editing_session_id
 WHERE a.editing_session_id=$1 AND a.actor_id=$2 AND a.request_id=$3 AND e.test_id=$4`, sessionID, actorID, requestID, testID).Scan(&storedHash, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if storedHash != requestHash {
		return nil, core.ErrConflict
	}
	var state SessionState
	err = json.Unmarshal(raw, &state)
	return &state, err
}

func (store) saveAdoption(ctx context.Context, tx *sql.Tx, sessionID, actorID, requestID, hash, previewID string, state SessionState) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO custom_report_adoptions(editing_session_id,actor_id,request_id,request_hash,preview_id,response)
 VALUES($1,$2,$3,$4,$5,$6)`, sessionID, actorID, requestID, hash, previewID, core.JSONText(state))
	return err
}

const previewColumns = `id,editing_session_id,draft_revision,validation_run_id,evidence_run_id,source_preview_id,
 settings,capture_hash,display_hash,created_at`

func scanPreview(row core.Scanner) (Preview, []byte, error) {
	var preview Preview
	var raw []byte
	err := row.Scan(&preview.ID, &preview.editingSessionID, &preview.DraftRevision, &preview.validationRunID,
		&preview.EvidenceRunID, &preview.SourcePreviewID, &raw, &preview.captureHash, &preview.displayHash, &preview.CreatedAt)
	return preview, raw, core.DBError(err)
}

func (store) readPreview(ctx context.Context, q core.QueryDB, sessionID, previewID string) (Preview, []byte, error) {
	return scanPreview(q.QueryRowContext(ctx, `SELECT `+previewColumns+`
 FROM custom_report_previews WHERE id=$1 AND editing_session_id=$2`, previewID, sessionID))
}

func (s store) readPreviewForRun(ctx context.Context, runID, previewID string) (Preview, []byte, error) {
	return scanPreview(s.db.QueryRowContext(ctx, `SELECT `+previewColumns+`
 FROM custom_report_previews WHERE id=$1 AND evidence_run_id=$2`, previewID, runID))
}

func (store) previewReceipt(ctx context.Context, q core.QueryDB, sessionID, requestID string) (id, hash string, err error) {
	err = q.QueryRowContext(ctx, `SELECT id,request_hash FROM custom_report_previews WHERE editing_session_id=$1 AND request_id=$2`,
		sessionID, requestID).Scan(&id, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return id, hash, err
}

func (store) savePreview(ctx context.Context, tx *sql.Tx, draft testcase.DraftState, req PreviewRequest, id, hash, evidenceRunID, settings, captureHash string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO custom_report_previews
 (id,editing_session_id,request_id,request_hash,draft_revision,validation_run_id,evidence_run_id,source_preview_id,settings,capture_hash,display_hash)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, id, draft.EditingSessionID, req.RequestID, hash, draft.Revision,
		draft.ValidationRunID, evidenceRunID, req.SourcePreviewID, settings, captureHash, core.ScriptHash(settings))
	return err
}
