package testcase

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/core"
)

func reserveModuleVersion(ctx context.Context, tx *sql.Tx, d DraftState, hash string) (string, error) {
	if _, err := tx.ExecContext(ctx, `INSERT INTO module_version_candidates(id,test_id,editing_session_id,revision,bundle_hash) VALUES($1,$2,$3,$4,$5) ON CONFLICT(test_id,editing_session_id,revision,bundle_hash) DO NOTHING`, core.NewID(), d.TestID, d.EditingSessionID, d.Revision, hash); err != nil {
		return "", err
	}
	return moduleVersionCandidate(ctx, tx, d, hash)
}

func moduleVersionCandidate(ctx context.Context, tx *sql.Tx, d DraftState, hash string) (string, error) {
	var id string
	err := tx.QueryRowContext(ctx, `SELECT id FROM module_version_candidates WHERE test_id=$1 AND editing_session_id=$2 AND revision=$3 AND bundle_hash=$4`, d.TestID, d.EditingSessionID, d.Revision, hash).Scan(&id)
	return id, err
}

func SummaryTargetKind(ctx context.Context, q core.QueryDB, test string) (string, error) {
	kind, err := TestKind(ctx, q, test)
	if err != nil {
		return "", core.DBError(err)
	}
	if kind != "test" && kind != "module" {
		return "", core.ErrConflict
	}
	return kind, nil
}
