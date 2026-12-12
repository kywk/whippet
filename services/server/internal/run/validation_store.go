package run

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/testcase"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

func (store) InsertValidationRun(ctx context.Context, tx *sql.Tx, run testcase.ValidationRun) error {
	d := run.Draft
	_, err := tx.ExecContext(ctx, `INSERT INTO runs(id,test_id,kind,draft_revision,script_snapshot,script_hash,timeout_ms,workspace_settings,editing_session_id,workspace_id,workspace_context,script_origin,authorization_revision,scope_proposal_id,files_snapshot,bundle_hash,bundle_metadata,custom_report)
 SELECT $1,$2,'validation',$3,$4,$5,$6,$7,$8,workspace_id,$9,$10,$11,$12,$13,$14,$15,$16 FROM tests WHERE id=$2`, run.ID, d.TestID, d.Revision, run.Script, run.Hash, d.TimeoutMS, workspace.SettingsJSON(d.WorkspaceSettings), d.EditingSessionID, core.JSONText(d.WorkspaceContext), run.Origin, run.AuthorizationRevision, run.ScopeProposalID, run.Files, run.BundleHash, run.Metadata, run.Report)
	return err
}

const pendingEditingRun = `(status NOT IN ('succeeded','failed','cancelled','timed_out','interrupted') OR NOT slot_released)`

func (store) PendingEditingRuns(ctx context.Context, q core.QueryDB, sessionID string) ([]string, bool, error) {
	rows, err := q.QueryContext(ctx, `SELECT id,NOT slot_released FROM runs WHERE editing_session_id=$1 AND `+pendingEditingRun+` ORDER BY queue_seq`, sessionID)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var ids []string
	var reclaimPending bool
	for rows.Next() {
		var id string
		var occupied bool
		if err := rows.Scan(&id, &occupied); err != nil {
			return ids, reclaimPending, err
		}
		ids = append(ids, id)
		reclaimPending = reclaimPending || occupied
	}
	return ids, reclaimPending, rows.Err()
}

func (store) HasPendingEditingRuns(ctx context.Context, q core.QueryDB, sessionID string) (bool, error) {
	var pending bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM runs WHERE editing_session_id=$1 AND `+pendingEditingRun+`)`, sessionID).Scan(&pending)
	return pending, err
}

func (store) CancelEditingRuns(ctx context.Context, tx *sql.Tx, id string) error {
	_, err := tx.ExecContext(ctx, `UPDATE runs SET status=CASE WHEN status='queued' THEN 'cancelled' ELSE 'cancelling' END,
          finished_at=CASE WHEN status='queued' THEN now() ELSE finished_at END WHERE editing_session_id=$1
          AND status IN ('queued','dispatched','running','collecting')`, id)
	return err
}

func RunReclaimed(ctx context.Context, q core.QueryDB, id string) bool {
	var released bool
	return q.QueryRowContext(ctx, `SELECT slot_released FROM runs WHERE id=$1`, id).Scan(&released) == nil && released
}

type validationSnapshot struct {
	proof                            testcase.PublicationProof
	key                              sql.NullString
	size                             sql.NullInt64
	settings, scope, files, metadata []byte
	bundleHash                       *string
}

func readValidationSnapshot(ctx context.Context, tx *sql.Tx, runID string, lock bool) (validationSnapshot, error) {
	var r validationSnapshot
	v := &r.proof
	// Lock the reporting Manager through commit when admitting evidence.
	// Two absent revisions preserve the legacy hello without inventing an image.
	var current bool
	var managerLock, runLock string
	if lock {
		managerLock, runLock = " FOR SHARE", " FOR UPDATE OF r"
	}
	err := tx.QueryRowContext(ctx, `SELECT r.id,r.test_id,r.kind,r.draft_revision,r.script_snapshot,COALESCE(r.script_hash,''),r.timeout_ms,r.status,
 a.storage_key,a.size_bytes,r.workspace_settings,r.editing_session_id,COALESCE(r.attempt_id::text,''),r.workspace_context,r.script_origin,r.files_snapshot,r.bundle_hash,r.bundle_metadata,
 r.worker_revision IS NOT DISTINCT FROM (SELECT worker_revision FROM managers WHERE id=r.manager_id`+managerLock+`)
 FROM runs r
 LEFT JOIN artifacts a ON a.run_id=r.id AND a.attempt_id=r.attempt_id AND a.name='report.html' WHERE r.id=$1`+runLock, runID).
		Scan(&v.ID, &v.TestID, &v.Kind, &v.Revision, &v.Script, &v.Hash, &v.TimeoutMS, &v.Status, &r.key, &r.size, &r.settings, &v.SessionID, &v.AttemptID, &r.scope, &v.ScriptOrigin, &r.files, &r.bundleHash, &r.metadata, &current)
	if err == nil && !current {
		return validationSnapshot{}, core.ErrConflict
	}
	return r, err
}
