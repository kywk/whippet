package customreport

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

type DraftReader interface {
	LockDraft(context.Context, *sql.Tx, string, string) (testcase.DraftState, error)
	TestKind(context.Context, core.QueryDB, string) (string, error)
	SourceReportSettings(context.Context, core.QueryDB, string) ([]byte, error)
}

// EvidenceReader reads the preview Run, validation proof, and saved artifacts.
type EvidenceReader interface {
	ReadPreviewEvidence(ctx context.Context, q core.QueryDB, runID string, testID *string, sessionID string, revision int) (run.PreviewEvidence, error)
	ReadValidationProof(context.Context, *sql.Tx, testcase.DraftState, bool) (testcase.PublicationProof, error)
	ReadArtifactBytes(context.Context, *sql.Tx, string, string, string, int64) ([]byte, error)
	PreviewScreenshotReady(context.Context, *sql.Tx, string, string, string) (bool, error)
	Artifact(context.Context, string, string) (run.Artifact, error)
	ReadPreviewIndex(run.ArtifactStorage, run.Artifact) ([]byte, error)
	Run(context.Context, string) (run.Run, error)
	ListArtifacts(context.Context, string) ([]run.ArtifactInfo, error)
}

// PreviewEnqueuer inserts a Playwright validation Run in the caller's transaction.
type PreviewEnqueuer func(context.Context, *sql.Tx, testcase.DraftState, *run.CustomReportSettings, string) (string, error)

type Service struct {
	store          store
	drafts         DraftReader
	evidence       EvidenceReader
	enqueuePreview PreviewEnqueuer
}

func NewService(db *sql.DB, drafts DraftReader, evidence EvidenceReader, enqueuePreview PreviewEnqueuer) *Service {
	return &Service{store: store{db: db}, drafts: drafts, evidence: evidence, enqueuePreview: enqueuePreview}
}

type Proposal struct {
	ExpectedRevision
	Settings json.RawMessage `json:"settings"`
}

func (s *Service) Session(ctx context.Context, testID, sessionID string) (SessionState, error) {
	return withSession(ctx, s, testID, sessionID, func(_ *sql.Tx, _ testcase.DraftState, state SessionState) (SessionState, error) {
		return state, nil
	})
}

// ReadSession reads the report state for a draft already loaded by the caller.
func (s *Service) ReadSession(ctx context.Context, q core.QueryDB, draft testcase.DraftState) (SessionState, error) {
	return s.store.readSession(ctx, q, draft)
}

func (s *Service) Decide(ctx context.Context, testID, sessionID string, req Decision) (SessionState, error) {
	return withSession(ctx, s, testID, sessionID, func(tx *sql.Tx, draft testcase.DraftState, state SessionState) (SessionState, error) {
		return s.decide(ctx, tx, draft, state, req)
	})
}

func (s *Service) Propose(ctx context.Context, testID, sessionID string, req Proposal) (SessionState, error) {
	return withSession(ctx, s, testID, sessionID, func(tx *sql.Tx, draft testcase.DraftState, state SessionState) (SessionState, error) {
		return s.propose(ctx, tx, draft, state, req.ExpectedRevision, req.Settings)
	})
}

func (s *Service) Preview(ctx context.Context, testID, sessionID string, req PreviewRequest) (Preview, error) {
	return withSession(ctx, s, testID, sessionID, func(tx *sql.Tx, draft testcase.DraftState, state SessionState) (Preview, error) {
		return s.createPreview(ctx, tx, draft, state, req, "")
	})
}

func withSession[T any](ctx context.Context, s *Service, testID, sessionID string, apply func(*sql.Tx, testcase.DraftState, SessionState) (T, error)) (T, error) {
	var zero T
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return zero, err
	}
	defer tx.Rollback()
	draft, err := s.drafts.LockDraft(ctx, tx, testID, sessionID)
	if err != nil {
		return zero, err
	}
	kind, err := s.drafts.TestKind(ctx, tx, testID)
	if err != nil {
		return zero, core.DBError(err)
	}
	if kind != "test" {
		return zero, core.ErrNotFound
	}
	state, err := s.store.readSession(ctx, tx, draft)
	if err != nil {
		return zero, err
	}
	result, err := apply(tx, draft, state)
	if err != nil {
		return result, err
	}
	return result, tx.Commit()
}
