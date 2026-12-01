package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

var (
	errCustomReportPreviewStale      = errors.New("custom report preview is stale")
	errCustomReportPreviewIncomplete = errors.New("custom report preview is incomplete")
)

type customReportAdoptRequest struct {
	customReportRevision
	PreviewID string `json:"previewId"`
	RequestID string `json:"requestId"`
}

func readCustomReportAdoption(ctx context.Context, tx *sql.Tx, testID, sessionID, actorID, requestID, requestHash string) (*customReportSession, error) {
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
		return nil, ErrConflict
	}
	var state customReportSession
	err = json.Unmarshal(raw, &state)
	return &state, err
}

func (p *Postgres) adoptCustomReport(ctx context.Context, testID, sessionID string, req customReportAdoptRequest) (customReportSession, error) {
	actor := actorFromContext(ctx)
	if actor.bootstrap || actor.user.ID == "" {
		return customReportSession{}, errForbidden
	}
	if !ValidID(req.PreviewID) || !ValidID(req.RequestID) || req.Revision < 1 || req.StateRevision < 0 {
		return customReportSession{}, ErrInvalid
	}
	req.PreviewID, req.RequestID = strings.ToLower(req.PreviewID), strings.ToLower(req.RequestID)
	hash := scriptHash(jsonText(req))
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return customReportSession{}, err
	}
	defer tx.Rollback()
	prior, err := readCustomReportAdoption(ctx, tx, testID, sessionID, actor.user.ID, req.RequestID, hash)
	if err != nil {
		return customReportSession{}, err
	}
	if prior != nil {
		return *prior, tx.Commit()
	}
	draft, _, err := requireEditingDraft(ctx, tx, testID, sessionID)
	if errors.Is(err, ErrConflict) {
		// Publication can close the session after the initial receipt lookup.
		prior, replayErr := readCustomReportAdoption(ctx, tx, testID, sessionID, actor.user.ID, req.RequestID, hash)
		if replayErr != nil {
			return customReportSession{}, replayErr
		}
		if prior != nil {
			return *prior, tx.Commit()
		}
		return customReportSession{}, errCustomReportPreviewStale
	}
	if err != nil {
		return customReportSession{}, err
	}
	// The Test lock serializes publication and concurrent adoption retries.
	prior, err = readCustomReportAdoption(ctx, tx, testID, sessionID, actor.user.ID, req.RequestID, hash)
	if err != nil {
		return customReportSession{}, err
	}
	if prior != nil {
		return *prior, tx.Commit()
	}
	state, err := readCustomReportSession(ctx, tx, draft)
	if err != nil {
		return state, err
	}
	preview, err := readCustomReportPreview(ctx, tx, testID, sessionID, req.PreviewID)
	if err != nil {
		return state, err
	}
	if checkCustomReportRevision(state, req.customReportRevision) != nil || !customReportPreviewMatches(draft, state, preview) {
		return state, errCustomReportPreviewStale
	}
	if err := p.checkCustomReportValidation(ctx, tx, draft); err != nil {
		if errors.Is(err, ErrConflict) {
			return state, errCustomReportPreviewIncomplete
		}
		return state, err
	}
	if err := p.checkCustomReportEvidence(ctx, tx, preview); err != nil {
		return state, err
	}
	state.AdoptedPreviewID = &preview.ID
	state.PreviewRequestID = nil
	if err := saveCustomReportSession(ctx, tx, draft, &state); err != nil {
		return state, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO custom_report_adoptions(editing_session_id,actor_id,request_id,request_hash,preview_id,response)
 VALUES($1,$2,$3,$4,$5,$6)`, sessionID, actor.user.ID, req.RequestID, hash, preview.ID, jsonText(state)); err != nil {
		return state, err
	}
	return state, tx.Commit()
}

func customReportPreviewMatches(draft draftState, state customReportSession, preview customReportPreview) bool {
	return state.BehaviorConfirmed && state.Decision == reportConfigure && state.Candidate != nil &&
		stringValue(state.LatestPreviewID) == preview.ID && preview.DraftRevision == draft.Revision &&
		preview.validationRunID == stringValue(draft.ValidationRunID) && preview.displayHash == scriptHash(jsonText(state.Candidate))
}

func (p *Postgres) checkCustomReportEvidence(ctx context.Context, tx *sql.Tx, preview customReportPreview) error {
	if preview.RunStatus != "succeeded" || preview.Status != "ready" || preview.attemptID == nil {
		return errCustomReportPreviewIncomplete
	}
	attempt := *preview.attemptID
	raw, err := p.readArtifactBytes(ctx, tx, preview.EvidenceRunID, attempt, customReportIndex, maxCustomReportIndexBytes)
	if err != nil {
		return errCustomReportPreviewIncomplete
	}
	type itemEvidence struct {
		ID       string `json:"id"`
		StepID   string `json:"stepId"`
		Timing   string `json:"timing"`
		Status   string `json:"status"`
		Artifact string `json:"artifact"`
	}
	var index struct {
		Items []itemEvidence `json:"items"`
	}
	if json.Unmarshal(raw, &index) != nil || index.Items == nil || len(index.Items) != len(preview.Settings.Items) {
		return errCustomReportPreviewIncomplete
	}
	items := make(map[string]itemEvidence, len(index.Items))
	for _, proof := range index.Items {
		items[proof.ID] = proof
	}
	for _, item := range preview.Settings.Items {
		proof, ok := items[item.ID]
		if !ok || proof.StepID != item.StepID || proof.Timing != item.Timing || proof.Status != "complete" {
			return errCustomReportPreviewIncomplete
		}
		if item.Capture == "" {
			continue
		}
		if !isScreenshotArtifact(proof.Artifact) {
			return errCustomReportPreviewIncomplete
		}
		var key sql.NullString
		var size sql.NullInt64
		err := tx.QueryRowContext(ctx, `SELECT storage_key,size_bytes FROM artifacts
 WHERE run_id=$1 AND attempt_id=$2 AND name=$3`, preview.EvidenceRunID, attempt, proof.Artifact).Scan(&key, &size)
		if errors.Is(err, sql.ErrNoRows) || err == nil && !p.reportReady(key, size) {
			return errCustomReportPreviewIncomplete
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (p *Postgres) customReportForPublication(ctx context.Context, tx *sql.Tx, draft draftState) (any, *string, error) {
	state, err := readCustomReportSession(ctx, tx, draft)
	if err != nil || state.AdoptedPreviewID == nil {
		return nil, nil, err
	}
	preview, err := readCustomReportPreview(ctx, tx, draft.TestID, draft.EditingSessionID, *state.AdoptedPreviewID)
	if err != nil {
		return nil, nil, err
	}
	if !customReportPreviewMatches(draft, state, preview) {
		return nil, nil, errCustomReportPreviewStale
	}
	if err := p.checkCustomReportEvidence(ctx, tx, preview); err != nil {
		return nil, nil, err
	}
	return jsonText(preview.Settings), &preview.ID, nil
}
