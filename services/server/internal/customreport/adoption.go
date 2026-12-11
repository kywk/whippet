package customreport

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

var (
	ErrPreviewStale      = errors.New("custom report preview is stale")
	ErrPreviewIncomplete = errors.New("custom report preview is incomplete")
)

type AdoptRequest struct {
	ExpectedRevision
	PreviewID string `json:"previewId"`
	RequestID string `json:"requestId"`
}

func (s *Service) Adopt(ctx context.Context, testID, sessionID string, req AdoptRequest) (SessionState, error) {
	actor := core.ActorFromContext(ctx)
	if actor.Bootstrap || actor.User.ID == "" {
		return SessionState{}, core.ErrForbidden
	}
	if !core.ValidID(req.PreviewID) || !core.ValidID(req.RequestID) || req.Revision < 1 || req.StateRevision < 0 {
		return SessionState{}, core.ErrInvalid
	}
	req.PreviewID, req.RequestID = strings.ToLower(req.PreviewID), strings.ToLower(req.RequestID)
	hash := core.ScriptHash(core.JSONText(req))
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return SessionState{}, err
	}
	defer tx.Rollback()
	prior, err := s.store.readAdoption(ctx, tx, testID, sessionID, actor.User.ID, req.RequestID, hash)
	if err != nil {
		return SessionState{}, err
	}
	if prior != nil {
		return *prior, tx.Commit()
	}
	draft, err := s.drafts.LockDraft(ctx, tx, testID, sessionID)
	if errors.Is(err, core.ErrConflict) {
		// Publication can close the session after the initial receipt lookup.
		prior, replayErr := s.store.readAdoption(ctx, tx, testID, sessionID, actor.User.ID, req.RequestID, hash)
		if replayErr != nil {
			return SessionState{}, replayErr
		}
		if prior != nil {
			return *prior, tx.Commit()
		}
		return SessionState{}, ErrPreviewStale
	}
	if err != nil {
		return SessionState{}, err
	}
	// The Test lock serializes publication and concurrent adoption retries.
	prior, err = s.store.readAdoption(ctx, tx, testID, sessionID, actor.User.ID, req.RequestID, hash)
	if err != nil {
		return SessionState{}, err
	}
	if prior != nil {
		return *prior, tx.Commit()
	}
	state, err := s.store.readSession(ctx, tx, draft)
	if err != nil {
		return state, err
	}
	preview, err := s.readPreview(ctx, tx, testID, sessionID, req.PreviewID)
	if err != nil {
		return state, err
	}
	if checkCustomReportRevision(state, req.ExpectedRevision) != nil || !customReportPreviewMatches(draft, state, preview) {
		return state, ErrPreviewStale
	}
	if err := s.checkValidation(ctx, tx, draft); err != nil {
		if errors.Is(err, core.ErrConflict) {
			return state, ErrPreviewIncomplete
		}
		return state, err
	}
	if err := s.checkEvidence(ctx, tx, preview); err != nil {
		return state, err
	}
	state.AdoptedPreviewID = &preview.ID
	state.PreviewRequestID = nil
	if err := s.store.saveSession(ctx, tx, draft, &state); err != nil {
		return state, err
	}
	if err := s.store.saveAdoption(ctx, tx, sessionID, actor.User.ID, req.RequestID, hash, preview.ID, state); err != nil {
		return state, err
	}
	return state, tx.Commit()
}

func customReportPreviewMatches(draft testcase.DraftState, state SessionState, preview Preview) bool {
	return state.BehaviorConfirmed && state.Decision == Configure && state.Candidate != nil &&
		core.StringValue(state.LatestPreviewID) == preview.ID && preview.DraftRevision == draft.Revision &&
		preview.validationRunID == core.StringValue(draft.ValidationRunID) && preview.displayHash == core.ScriptHash(core.JSONText(state.Candidate))
}

func (s *Service) checkEvidence(ctx context.Context, tx *sql.Tx, preview Preview) error {
	if preview.RunStatus != "succeeded" || preview.Status != "ready" || preview.attemptID == nil {
		return ErrPreviewIncomplete
	}
	attempt := *preview.attemptID
	raw, err := s.evidence.ReadArtifactBytes(ctx, tx, preview.EvidenceRunID, attempt, run.CustomReportIndex, run.MaxCustomReportIndexBytes)
	if err != nil {
		return ErrPreviewIncomplete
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
		return ErrPreviewIncomplete
	}
	items := make(map[string]itemEvidence, len(index.Items))
	for _, proof := range index.Items {
		items[proof.ID] = proof
	}
	for _, item := range preview.Settings.Items {
		proof, ok := items[item.ID]
		if !ok || proof.StepID != item.StepID || proof.Timing != item.Timing || proof.Status != "complete" {
			return ErrPreviewIncomplete
		}
		if item.Capture == "" {
			continue
		}
		if !run.IsScreenshotArtifact(proof.Artifact) {
			return ErrPreviewIncomplete
		}
		ready, err := s.evidence.PreviewScreenshotReady(ctx, tx, preview.EvidenceRunID, attempt, proof.Artifact)
		if err != nil {
			return err
		}
		if !ready {
			return ErrPreviewIncomplete
		}
	}
	return nil
}

func (s *Service) ForPublication(ctx context.Context, tx *sql.Tx, draft testcase.DraftState) (any, *string, error) {
	state, err := s.store.readSession(ctx, tx, draft)
	if err != nil || state.AdoptedPreviewID == nil {
		return nil, nil, err
	}
	preview, err := s.readPreview(ctx, tx, draft.TestID, draft.EditingSessionID, *state.AdoptedPreviewID)
	if err != nil {
		return nil, nil, err
	}
	if !customReportPreviewMatches(draft, state, preview) {
		return nil, nil, ErrPreviewStale
	}
	if err := s.checkEvidence(ctx, tx, preview); err != nil {
		return nil, nil, err
	}
	return core.JSONText(preview.Settings), &preview.ID, nil
}
