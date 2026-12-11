package testcase

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/whippet/whippet/services/server/internal/core"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

const draftSelect = `SELECT d.test_id,d.current_revision,dr.script,d.updated_at,d.validation_run_id,
    COALESCE(r.status,''),CASE WHEN EXISTS (SELECT 1 FROM artifacts a
        WHERE a.run_id=r.id AND a.attempt_id=r.attempt_id AND a.name='report.html')
    THEN '/api/runs/' || r.id::text || '/artifacts/report.html' ELSE '' END,
    dr.script_hash,dr.timeout_ms,dr.workspace_settings,d.editing_session_id,d.summary_run_id,d.summary_description,d.summary_background,d.summary_name,dr.workspace_context,dr.script_origin,COALESCE(dr.module,'null'::jsonb),dr.stages,d.summary_suggested_tags
    FROM drafts d JOIN draft_revisions dr ON dr.test_id=d.test_id AND dr.revision=d.current_revision
    LEFT JOIN runs r ON r.id=d.validation_run_id WHERE d.test_id=$1`

func scanDraft(row core.Scanner) (DraftState, error) {
	var d DraftState
	var settings, context, module, stages, tags []byte
	err := row.Scan(&d.TestID, &d.Revision, &d.Script, &d.UpdatedAt, &d.ValidationRunID,
		&d.ValidationStatus, &d.ReportURL, &d.Hash, &d.TimeoutMS, &settings, &d.EditingSessionID, &d.SummaryRunID, &d.SummaryDescription, &d.SummaryBackground, &d.SummaryName, &context, &d.ScriptOrigin, &module, &stages, &tags)
	if err == nil {
		d.WorkspaceSettings, err = workspacedomain.DecodeSettings(settings)
		if err == nil {
			d.WorkspaceContext, err = workspacedomain.DecodeContext(context)
		}
	}
	if err == nil {
		err = json.Unmarshal(module, &d.Module)
	}
	if err == nil {
		err = json.Unmarshal(stages, &d.Stages)
	}
	if err == nil {
		err = json.Unmarshal(tags, &d.SummarySuggestedTags)
	}
	d.UpdatedAt = d.UpdatedAt.UTC()
	return d, core.DBError(err)
}

// Read-only: creation is exclusively StartEditingSession.
func (s *Service) Draft(ctx context.Context, testID string) (Draft, error) {
	d, err := s.store.openDraft(ctx, testID)
	return d.Draft, err
}

func (s store) openDraft(ctx context.Context, testID string) (DraftState, error) {
	return scanDraft(s.db.QueryRowContext(ctx, draftSelect+` AND EXISTS(SELECT 1 FROM editing_sessions e WHERE e.id=d.editing_session_id AND e.status IN ('active','discarding'))`, testID))
}

// SaveDraftScript requires the caller to hold the Test and Draft locks.
func SaveDraftScript(ctx context.Context, tx *sql.Tx, d DraftState, script, origin string) (DraftState, error) {
	if script == d.Script {
		return d, nil
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO draft_revisions(test_id,revision,script,script_hash,timeout_ms,workspace_settings,workspace_context,script_origin,module,stages)
            VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, d.TestID, d.Revision+1, script, core.ScriptHash(script), d.TimeoutMS, workspacedomain.SettingsJSON(d.WorkspaceSettings), core.JSONText(d.WorkspaceContext), origin, core.JSONText(d.Module), StagesJSON(d.Stages)); err != nil {
		return DraftState{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE drafts SET current_revision=current_revision+1,
            validation_run_id=NULL,summary_run_id=NULL,summary_description=NULL,summary_background=NULL,summary_name=NULL,summary_suggested_tags=DEFAULT,updated_at=now() WHERE test_id=$1`, d.TestID); err != nil {
		return DraftState{}, err
	}
	return scanDraft(tx.QueryRowContext(ctx, draftSelect, d.TestID))
}

const versionIdentityColumns = `id,test_id,source_revision,script,created_at,validation_run_id,workspace_settings,`
const versionSnapshotColumns = `,summary_run_id,editing_session_id,workspace_context,script_origin,COALESCE(module,'null'::jsonb),stages,suggested_tags,custom_report,custom_report_preview_id`
const versionColumns = versionIdentityColumns + `description,background_summary` + versionSnapshotColumns

// Version history projects editable notes over the frozen acceptance summary.
const versionOverviewColumns = versionIdentityColumns + `COALESCE(description_override,description),COALESCE(background_summary_override,background_summary)` + versionSnapshotColumns
const versionHistoryFrom = ` FROM test_versions v LEFT JOIN test_version_notes n ON n.version_id=v.id`

func scanVersion(row core.Scanner) (Version, error) {
	var v Version
	var settings, context, module, stages, tags []byte
	err := row.Scan(&v.ID, &v.TestID, &v.Revision, &v.Script, &v.CreatedAt, &v.ValidationRunID, &settings, &v.Description, &v.BackgroundSummary, &v.SummaryRunID, &v.EditingSessionID, &context, &v.ScriptOrigin, &module, &stages, &tags, &v.customReport, &v.CustomReportPreviewID)
	v.HasCustomReport = len(v.customReport) != 0
	if err == nil {
		v.WorkspaceSettings, err = workspacedomain.DecodeSettings(settings)
		if err == nil {
			v.WorkspaceContext, err = workspacedomain.DecodeContext(context)
		}
	}
	if err == nil {
		err = json.Unmarshal(module, &v.Module)
	}
	if err == nil {
		err = json.Unmarshal(stages, &v.Stages)
	}
	if err == nil {
		err = json.Unmarshal(tags, &v.SuggestedTags)
	}
	v.CreatedAt = v.CreatedAt.UTC()
	return v, core.DBError(err)
}

func (s *Service) Versions(ctx context.Context, testID string) ([]Version, error) {
	if _, err := s.Test(ctx, testID); err != nil {
		return nil, err
	}
	return s.store.versionHistory(ctx, testID)
}

func (s store) versionHistory(ctx context.Context, testID string) ([]Version, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+versionOverviewColumns+versionHistoryFrom+` WHERE v.test_id=$1 ORDER BY v.version DESC`, testID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Version{}
	for rows.Next() {
		v, err := scanVersion(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, v)
	}
	return items, rows.Err()
}

func ReadDraftState(ctx context.Context, q core.QueryDB, testID string) (DraftState, error) {
	return scanDraft(q.QueryRowContext(ctx, draftSelect, testID))
}

func LockDraftState(ctx context.Context, tx *sql.Tx, testID string) (DraftState, error) {
	return scanDraft(tx.QueryRowContext(ctx, draftSelect+` FOR UPDATE OF d`, testID))
}

func bindDraftValidation(ctx context.Context, tx *sql.Tx, testID, runID string) error {
	_, err := tx.ExecContext(ctx, `UPDATE drafts SET validation_run_id=$2,summary_run_id=NULL,summary_description=NULL,summary_background=NULL,summary_name=NULL,summary_suggested_tags=DEFAULT,updated_at=now() WHERE test_id=$1`, testID, runID)
	return err
}

func ReadFrozenVersion(ctx context.Context, q core.QueryDB, testID, versionID string) (Version, error) {
	return scanVersion(q.QueryRowContext(ctx, `SELECT `+versionColumns+` FROM test_versions WHERE test_id=$1 AND id=$2`, testID, versionID))
}

func ReadVersionForRun(ctx context.Context, q core.QueryDB, testID, versionID string) (Version, error) {
	return scanVersion(q.QueryRowContext(ctx, `SELECT `+versionColumns+` FROM test_versions WHERE test_id=$1
 AND id=COALESCE(NULLIF($2,'')::uuid,(SELECT published_version_id FROM tests WHERE id=$1))`, testID, versionID))
}

func readPublishedSessionVersion(ctx context.Context, tx *sql.Tx, sessionID string, revision int, summaryID string) (Version, error) {
	return scanVersion(tx.QueryRowContext(ctx, `SELECT `+versionColumns+` FROM test_versions WHERE editing_session_id=$1 AND source_revision=$2 AND summary_run_id=$3`, sessionID, revision, summaryID))
}
func publishTestVersion(ctx context.Context, tx *sql.Tx, d DraftState, validationID, summaryID string, output PublicationSummary, report any, reportPreviewID *string) (Version, error) {
	testID, sessionID := d.TestID, d.EditingSessionID
	published, err := scanVersion(tx.QueryRowContext(ctx, `INSERT INTO test_versions
 (id,test_id,version,source_revision,script,script_hash,timeout_ms,validation_run_id,workspace_settings,description,background_summary,summary_run_id,editing_session_id,workspace_context,script_origin,suggested_tags,custom_report,custom_report_preview_id)
 SELECT $1,$2,COALESCE(MAX(version),0)+1,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17 FROM test_versions WHERE test_id=$2 RETURNING `+versionColumns,
		core.NewID(), testID, d.Revision, d.Script, d.Hash, d.TimeoutMS, validationID, workspacedomain.SettingsJSON(d.WorkspaceSettings), output.Description, output.BackgroundSummary, summaryID, sessionID, core.JSONText(d.WorkspaceContext), d.ScriptOrigin, TagArrayJSON(output.SuggestedTags), report, reportPreviewID))
	if err != nil {
		return Version{}, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE tests SET published_version_id=$2,description=$3,name=COALESCE($4,name),metadata_revision=metadata_revision+1 WHERE id=$1`, testID, published.ID, output.Description, output.Name); err != nil {
		return Version{}, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE editing_sessions SET status='published',published_version_id=$2,closed_at=now() WHERE id=$1`, sessionID, published.ID); err != nil {
		return Version{}, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM drafts WHERE test_id=$1 AND editing_session_id=$2`, testID, sessionID); err != nil {
		return Version{}, err
	}
	return published, nil
}

func savePlatformRevision(ctx context.Context, tx *sql.Tx, d DraftState, script, m, stageJSON string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO draft_revisions(test_id,revision,script,script_hash,timeout_ms,workspace_settings,workspace_context,script_origin,module,stages) VALUES($1,$2,$3,$4,$5,$6,$7,'manual',$8,$9)`, d.TestID, d.Revision+1, script, core.ScriptHash(script), d.TimeoutMS, workspacedomain.SettingsJSON(d.WorkspaceSettings), core.JSONText(d.WorkspaceContext), m, stageJSON)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE drafts SET current_revision=current_revision+1,validation_run_id=NULL,summary_run_id=NULL,summary_description=NULL,summary_background=NULL,summary_name=NULL,summary_suggested_tags=DEFAULT,updated_at=now() WHERE test_id=$1`, d.TestID)
	if err != nil {
		return err
	}
	return nil
}

// SaveComposedRevision writes the Plan's composed script without ending its transaction.
func SaveComposedRevision(ctx context.Context, tx *sql.Tx, d DraftState, script, origin string, stages []Stage) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO draft_revisions(test_id,revision,script,script_hash,timeout_ms,workspace_settings,workspace_context,script_origin,stages) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, d.TestID, d.Revision+1, script, core.ScriptHash(script), d.TimeoutMS, workspacedomain.SettingsJSON(d.WorkspaceSettings), core.JSONText(d.WorkspaceContext), origin, StagesJSON(stages)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE drafts SET current_revision=current_revision+1,validation_run_id=NULL,summary_run_id=NULL,summary_description=NULL,summary_background=NULL,summary_name=NULL,summary_suggested_tags=DEFAULT,updated_at=now() WHERE test_id=$1`, d.TestID); err != nil {
		return err
	}
	return nil
}

// SaveAuthoredModuleRevision applies the module snapshot while the caller holds the editing locks.
func SaveAuthoredModuleRevision(ctx context.Context, tx *sql.Tx, d DraftState, script string, output *Module) error {
	module, stages := PlatformJSON(output, nil)
	next := d.Revision + 1
	if _, err := tx.ExecContext(ctx, `INSERT INTO draft_revisions(test_id,revision,script,script_hash,timeout_ms,workspace_settings,workspace_context,script_origin,module,stages) VALUES($1,$2,$3,$4,$5,$6,$7,'ai',$8,$9)`, d.TestID, next, script, core.ScriptHash(script), d.TimeoutMS, workspacedomain.SettingsJSON(d.WorkspaceSettings), core.JSONText(d.WorkspaceContext), module, stages); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE drafts SET current_revision=$2,validation_run_id=NULL,summary_run_id=NULL,summary_description=NULL,summary_background=NULL,summary_name=NULL,summary_suggested_tags=DEFAULT,updated_at=now() WHERE test_id=$1`, d.TestID, next); err != nil {
		return err
	}
	return nil
}

func ClearDraftSummary(ctx context.Context, tx *sql.Tx, testID string) error {
	_, err := tx.ExecContext(ctx, `UPDATE drafts SET summary_run_id=NULL,summary_description=NULL,summary_background=NULL,summary_name=NULL,summary_suggested_tags=DEFAULT WHERE test_id=$1`, testID)
	return err
}

func BindDraftSummary(ctx context.Context, tx *sql.Tx, testID, runID string) error {
	_, err := tx.ExecContext(ctx, `UPDATE drafts SET summary_run_id=$2,summary_description=NULL,summary_background=NULL,summary_name=NULL,summary_suggested_tags=DEFAULT WHERE test_id=$1`, testID, runID)
	return err
}

func SaveDraftSummary(ctx context.Context, tx *sql.Tx, testID, runID string, output PublicationSummary) error {
	_, err := tx.ExecContext(ctx, `UPDATE drafts SET summary_description=$2,summary_background=$3,summary_name=$4,summary_suggested_tags=$5 WHERE test_id=$1 AND summary_run_id=$6`, testID, output.Description, output.BackgroundSummary, output.Name, TagArrayJSON(output.SuggestedTags), runID)
	return err
}

func lockWorkspaceTests(ctx context.Context, tx *sql.Tx, id string) error {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM tests WHERE workspace_id=$1 ORDER BY id FOR UPDATE`, id)
	if err != nil {
		return err
	}
	for rows.Next() {
		var testID string
		if err = rows.Scan(&testID); err != nil {
			rows.Close()
			return err
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	return nil
}

func refreshWorkspaceRevisions(ctx context.Context, tx *sql.Tx, id string, w workspacedomain.Workspace) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO draft_revisions(test_id,revision,script,script_hash,timeout_ms,workspace_settings,workspace_context,script_origin,module,stages)
 SELECT dr.test_id,dr.revision+1,dr.script,dr.script_hash,$2,$3,$4,dr.script_origin,dr.module,dr.stages FROM drafts d JOIN tests t ON t.id=d.test_id
 JOIN draft_revisions dr ON dr.test_id=d.test_id AND dr.revision=d.current_revision JOIN editing_sessions e ON e.id=d.editing_session_id
 WHERE t.workspace_id=$1 AND e.status='active'`, id, w.TimeoutMS, workspacedomain.SettingsJSON(&w.WorkspaceSettings), core.JSONText(workspacedomain.ScopeContext(w))); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE drafts d SET current_revision=current_revision+1,validation_run_id=NULL,summary_run_id=NULL,summary_description=NULL,summary_background=NULL,summary_name=NULL,summary_suggested_tags=DEFAULT,updated_at=now()
 FROM tests t,editing_sessions e WHERE d.test_id=t.id AND t.workspace_id=$1 AND e.id=d.editing_session_id AND e.status='active'`, id)
	return err
}

func ReadPublishedBundleHash(ctx context.Context, q core.QueryDB, id string) (*string, error) {
	var hash *string
	err := q.QueryRowContext(ctx, `SELECT bundle_hash FROM test_versions WHERE id=$1`, id).Scan(&hash)
	return hash, err
}

func ReadPublishedTestKind(ctx context.Context, q core.QueryDB, id string) (string, error) {
	var kind string
	err := q.QueryRowContext(ctx, `SELECT kind FROM tests WHERE id=$1`, id).Scan(&kind)
	return kind, err
}
