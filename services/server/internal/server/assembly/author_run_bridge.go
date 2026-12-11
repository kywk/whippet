package assembly

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/core"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

type authorRuns struct {
	runs    **rundomain.Service
	enqueue func(context.Context, *sql.Tx, testcase.DraftState, validationSource) (rundomain.Run, error)
}

func (a authorRuns) ReadRun(ctx context.Context, q core.QueryDB, id string) (rundomain.Run, error) {
	return rundomain.Read(ctx, q, id)
}

func (a authorRuns) ReadEditingRun(ctx context.Context, q core.QueryDB, id, session string) (rundomain.Run, error) {
	return rundomain.ReadForEditingSession(ctx, q, id, session)
}

func (a authorRuns) EnqueueValidation(ctx context.Context, tx *sql.Tx, draft testcase.DraftState, source string) (string, error) {
	run, err := a.enqueue(ctx, tx, draft, validationSource{authorRunID: source})
	return run.ID, err
}

func (a authorRuns) LockAttempt(ctx context.Context, tx *sql.Tx, manager, run, attempt string) (string, error) {
	return rundomain.LockAttempt(ctx, tx, manager, run, attempt)
}

func (a authorRuns) ValidationProof(ctx context.Context, tx *sql.Tx, draft testcase.DraftState) (testcase.PublicationProof, error) {
	return (*a.runs).ReadValidationProof(ctx, tx, draft, true)
}

func (a authorRuns) ReadArtifactBytes(ctx context.Context, tx *sql.Tx, run, attempt, name string, limit int64) ([]byte, error) {
	return (*a.runs).ReadArtifactBytes(ctx, tx, run, attempt, name, limit)
}

func (a authorRuns) RecordArchiveProgress(ctx context.Context, tx *sql.Tx, run string) error {
	return (rundomain.PlanStore{}).RecordArchiveProgress(ctx, tx, run)
}

func (a authorRuns) Reclaimed(ctx context.Context, q core.QueryDB, run string) bool {
	return rundomain.RunReclaimed(ctx, q, run)
}

func (a authorRuns) ReadValidationResults(ctx context.Context, tx *sql.Tx, run, attempt string) ([]byte, error) {
	return (*a.runs).ReadArtifactBytes(ctx, tx, run, attempt, "results.json", rundomain.MaxArtifactBytes)
}
