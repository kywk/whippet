package testcase

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/core"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func PublishBatchVersion(ctx context.Context, tx *sql.Tx, id string, d DraftState, s EditingSession, summary, batchHash, bundleHash, description, background, name string, suggestedTags []string) (Version, error) {
	var batchBinding any
	if batchHash != "" {
		batchBinding = batchHash
	}
	version, err := scanVersion(tx.QueryRowContext(ctx, `INSERT INTO test_versions(id,test_id,version,source_revision,script,script_hash,timeout_ms,validation_run_id,workspace_settings,description,background_summary,summary_run_id,editing_session_id,workspace_context,script_origin,module,stages,context_revision,bundle_hash,summary_batch_hash,published_name,suggested_tags) SELECT $1,$2,COALESCE(MAX(version),0)+1,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21 FROM test_versions WHERE test_id=$2 RETURNING `+versionColumns, id, d.TestID, d.Revision, d.Script, d.Hash, d.TimeoutMS, d.ValidationRunID, workspacedomain.SettingsJSON(d.WorkspaceSettings), description, background, summary, s.ID, core.JSONText(d.WorkspaceContext), d.ScriptOrigin, core.JSONText(d.Module), StagesJSON(d.Stages), s.ContextRevision, bundleHash, batchBinding, name, TagArrayJSON(suggestedTags)))
	if err != nil {
		return Version{}, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE tests SET published_version_id=$2,description=$3,name=$4,metadata_revision=metadata_revision+1 WHERE id=$1`, d.TestID, version.ID, description, name); err != nil {
		return Version{}, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE editing_sessions SET status='published',published_version_id=$2,closed_at=now() WHERE id=$1`, s.ID, version.ID); err != nil {
		return Version{}, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM drafts WHERE test_id=$1 AND editing_session_id=$2`, d.TestID, s.ID); err != nil {
		return Version{}, err
	}
	return version, nil
}
