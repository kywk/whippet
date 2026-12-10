package server

import (
	"context"
	"database/sql"

	rundomain "github.com/whippet/whippet/services/server/internal/run"
)

func (p *Postgres) validationProof(ctx context.Context, tx *sql.Tx, d draftState) (validationEvidence, error) {
	return p.RunService.ReadValidationProof(ctx, tx, d, true)
}

type authorRuns struct{ store *Postgres }

func (a authorRuns) ReadRun(ctx context.Context, q queryDB, id string) (Run, error) {
	return rundomain.Read(ctx, q, id)
}

func (a authorRuns) ReadEditingRun(ctx context.Context, q queryDB, id, session string) (Run, error) {
	return rundomain.ReadForEditingSession(ctx, q, id, session)
}

func (a authorRuns) EnqueueValidation(ctx context.Context, tx *sql.Tx, draft draftState, source string) (string, error) {
	run, err := a.store.enqueueValidation(ctx, tx, draft, validationSource{authorRunID: source})
	return run.ID, err
}

func (a authorRuns) LockAttempt(ctx context.Context, tx *sql.Tx, manager, run, attempt string) (string, error) {
	return lockAttempt(ctx, tx, manager, run, attempt)
}

func (a authorRuns) ValidationProof(ctx context.Context, tx *sql.Tx, draft draftState) (validationEvidence, error) {
	return a.store.validationProof(ctx, tx, draft)
}

func (a authorRuns) ReadArtifactBytes(ctx context.Context, tx *sql.Tx, run, attempt, name string, limit int64) ([]byte, error) {
	return a.store.RunService.ReadArtifactBytes(ctx, tx, run, attempt, name, limit)
}

func (a authorRuns) RecordArchiveProgress(ctx context.Context, tx *sql.Tx, run string) error {
	return (rundomain.PlanStore{}).RecordArchiveProgress(ctx, tx, run)
}

func (a authorRuns) Reclaimed(ctx context.Context, q queryDB, run string) bool {
	return runReclaimed(ctx, q, run)
}

func (a authorRuns) ReadValidationResults(ctx context.Context, tx *sql.Tx, run, attempt string) ([]byte, error) {
	return a.store.RunService.ReadArtifactBytes(ctx, tx, run, attempt, "results.json", MaxArtifactBytes)
}
