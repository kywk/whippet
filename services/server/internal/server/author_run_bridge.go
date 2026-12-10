package server

import (
	"context"
	"database/sql"
	"fmt"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
	"io"
)

func (p *Postgres) validationProof(ctx context.Context, tx *sql.Tx, d draftState) (validationEvidence, error) {
	return p.readValidationProof(ctx, tx, d, true)
}

func (p *Postgres) readValidationProof(ctx context.Context, tx *sql.Tx, d draftState, lock bool) (validationEvidence, error) {
	suffix := ""
	if lock {
		suffix = " FOR UPDATE OF r"
	}
	var v validationEvidence
	if d.ValidationRunID == nil {
		return v, fmt.Errorf("%w: current revision needs validation", ErrConflict)
	}
	var key sql.NullString
	var size sql.NullInt64
	var settings, context, files, metadata []byte
	var bundleHash *string
	err := tx.QueryRowContext(ctx, `SELECT r.id,r.test_id,r.kind,r.draft_revision,r.script_snapshot,COALESCE(r.script_hash,''),r.timeout_ms,r.status,
 a.storage_key,a.size_bytes,r.workspace_settings,r.editing_session_id,COALESCE(r.attempt_id::text,''),r.workspace_context,r.script_origin,r.files_snapshot,r.bundle_hash,r.bundle_metadata FROM runs r
 LEFT JOIN artifacts a ON a.run_id=r.id AND a.attempt_id=r.attempt_id AND a.name='report.html' WHERE r.id=$1`+suffix, *d.ValidationRunID).
		Scan(&v.ID, &v.TestID, &v.Kind, &v.Revision, &v.Script, &v.Hash, &v.TimeoutMS, &v.Status, &key, &size, &settings, &v.SessionID, &v.AttemptID, &context, &v.ScriptOrigin, &files, &bundleHash, &metadata)
	if err != nil {
		return v, err
	}
	bundle, err := decodeRunBundle(files, metadata, bundleHash, v.Script, v.ScriptOrigin)
	v.Bundle = asTestcaseBundle(bundle)
	if err != nil {
		return v, err
	}
	expectedBundle, err := bundleForDraft(ctx, tx, d)
	v.ExpectedBundle = asTestcaseBundle(expectedBundle)
	if err != nil {
		return v, err
	}
	v.Settings, err = workspacedomain.DecodeSettings(settings)
	if err == nil {
		v.WorkspaceContext, err = workspacedomain.DecodeContext(context)
	}
	v.ReportReady = p.reportReady(key, size)
	if err == nil {
		err = workspacedomain.LoadRunRoles(ctx, tx, v.ID)
	}
	return v, err
}

func (p *Postgres) readArtifactBytes(ctx context.Context, tx *sql.Tx, runID, attemptID, name string, limit int64) ([]byte, error) {
	var key, hash string
	var size int64
	if err := tx.QueryRowContext(ctx, `SELECT storage_key,size_bytes,sha256 FROM artifacts WHERE run_id=$1 AND attempt_id=$2 AND name=$3`, runID, attemptID, name).Scan(&key, &size, &hash); err != nil {
		return nil, err
	}
	if p.Artifacts == nil || size <= 0 || size > limit {
		return nil, fmt.Errorf("artifact unavailable")
	}
	f, err := p.Artifacts.Open(key)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) != size || scriptHash(string(data)) != hash {
		return nil, fmt.Errorf("artifact integrity mismatch")
	}
	return data, nil
}

type authorRuns struct{ store *Postgres }

func (a authorRuns) ReadRun(ctx context.Context, q queryDB, run string) (Run, error) {
	return scanRun(q.QueryRowContext(ctx, `SELECT `+runColumns+` FROM runs r WHERE r.id=$1`, run))
}

func (a authorRuns) ReadEditingRun(ctx context.Context, q queryDB, run, session string) (Run, error) {
	return scanRun(q.QueryRowContext(ctx, `SELECT `+runColumns+` FROM runs r WHERE r.id=$1 AND r.editing_session_id=$2`, run, session))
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
	return a.store.readArtifactBytes(ctx, tx, run, attempt, name, limit)
}

func (a authorRuns) RecordArchiveProgress(ctx context.Context, tx *sql.Tx, run string) error {
	return recordArchiveProgress(ctx, tx, run)
}

func (a authorRuns) Reclaimed(ctx context.Context, q queryDB, run string) bool {
	return runReclaimed(ctx, q, run)
}

func (a authorRuns) ReadValidationResults(ctx context.Context, tx *sql.Tx, run, attempt string) ([]byte, error) {
	return a.store.readArtifactBytes(ctx, tx, run, attempt, "results.json", MaxArtifactBytes)
}
