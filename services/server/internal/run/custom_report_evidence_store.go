package run

import (
	"context"
	"database/sql"
	"errors"

	"github.com/whippet/whippet/services/server/internal/core"
)

type PreviewEvidence struct {
	Status, IndexStatus string
	AttemptID           *string
	HasHTML             bool
}

// ReadPreviewEvidence checks that the Run belongs to the preview's draft.
// Test ID is optional for the artifact route, which already scopes access by Run.
func (p *store) ReadPreviewEvidence(ctx context.Context, q core.QueryDB, runID string, testID *string, sessionID string, revision int) (PreviewEvidence, error) {
	var evidence PreviewEvidence
	err := q.QueryRowContext(ctx, `SELECT r.status,r.attempt_id,
 EXISTS(SELECT FROM artifacts a WHERE a.run_id=r.id AND a.attempt_id=r.attempt_id AND a.name='`+CustomReportHTML+`'),`+customReportIndexStatusSQL+`
 FROM runs r WHERE r.id=$1 AND r.editing_session_id=$2 AND r.draft_revision=$3 AND r.custom_report IS NOT NULL
 AND ($4::uuid IS NULL OR r.test_id=$4)`, runID, sessionID, revision, testID).
		Scan(&evidence.Status, &evidence.AttemptID, &evidence.HasHTML, &evidence.IndexStatus)
	return evidence, core.DBError(err)
}

func (p *store) previewScreenshot(ctx context.Context, tx *sql.Tx, runID, attemptID, name string) (sql.NullString, sql.NullInt64, error) {
	var key sql.NullString
	var size sql.NullInt64
	err := tx.QueryRowContext(ctx, `SELECT storage_key,size_bytes FROM artifacts
 WHERE run_id=$1 AND attempt_id=$2 AND name=$3`, runID, attemptID, name).Scan(&key, &size)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return key, size, err
}
