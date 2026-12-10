package run

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/core"
)

func DraftValidationStatus(ctx context.Context, q core.QueryDB, run, test string, revision int) (string, error) {
	var status string
	err := q.QueryRowContext(ctx, `SELECT status FROM runs WHERE id=$1 AND test_id=$2 AND draft_revision=$3 AND kind='validation'`, run, test, revision).Scan(&status)
	return status, core.DBError(err)
}

func CheckValidationReplay(ctx context.Context, q core.QueryDB, run, workspace string) error {
	var current, source sql.NullInt64
	if err := q.QueryRowContext(ctx, `SELECT w.authorization_revision,r.authorization_revision FROM runs r JOIN workspaces w ON w.id=r.workspace_id WHERE r.id=$1 AND r.workspace_id=$2 AND r.kind='validation'`, run, workspace).Scan(&current, &source); err != nil {
		return core.DBError(err)
	}
	if !current.Valid || !source.Valid || current.Int64 != source.Int64 {
		return core.ErrConflict
	}
	return nil
}

func CurrentDraftValidation(ctx context.Context, q core.QueryDB, run, test string, revision int, workspace string) (string, string, error) {
	var status, attempt string
	err := q.QueryRowContext(ctx, `SELECT r.status,COALESCE(r.attempt_id::text,'') FROM runs r JOIN tests t ON t.id=r.test_id JOIN drafts d ON d.test_id=t.id WHERE r.id=$1 AND r.test_id=$2 AND r.draft_revision=$3 AND r.kind='validation' AND t.workspace_id=$4 AND d.current_revision=$3 AND d.validation_run_id=$1`, run, test, revision, workspace).Scan(&status, &attempt)
	return status, attempt, core.DBError(err)
}
