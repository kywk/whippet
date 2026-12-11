package testcase

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/whippet/whippet/services/server/internal/core"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

type WorkspaceEditingAccess int

// Existing attempts, cancellation and history may read or complete while the
// Workspace is draining. Ordinary editing requires an active Workspace.
const ExistingWorkspaceWork WorkspaceEditingAccess = 1

func lockTestWorkspace(ctx context.Context, tx *sql.Tx, testID string, access ...WorkspaceEditingAccess) ([]byte, error) {
	var raw []byte
	var status workspacedomain.ArchiveStatus
	if err := tx.QueryRowContext(ctx, `SELECT w.settings,w.archive_status FROM workspaces w JOIN tests t ON t.workspace_id=w.id WHERE t.id=$1 FOR SHARE OF w`, testID).Scan(&raw, &status); err != nil {
		return nil, core.DBError(err)
	}
	if len(access) == 0 {
		if err := status.WorkError(); err != nil {
			return nil, err
		}
	}
	return raw, nil
}

// Draft writes lock Workspace SHARE -> Test -> Session/Draft -> Run.
func LockEditingTest(ctx context.Context, tx *sql.Tx, testID string, access ...WorkspaceEditingAccess) (*workspacedomain.WorkspaceSettings, error) {
	raw, err := lockTestWorkspace(ctx, tx, testID, access...)
	if err != nil {
		return nil, err
	}
	var archived bool
	if err := tx.QueryRowContext(ctx, `SELECT archived_at IS NOT NULL FROM tests WHERE id=$1 FOR UPDATE`, testID).Scan(&archived); err != nil {
		return nil, core.DBError(err)
	}
	if archived {
		return nil, ErrTestArchived
	}
	return workspacedomain.DecodeSettings(raw)
}

const editingSelect = `SELECT e.id,e.test_id,t.workspace_id,e.status,e.source_version_id,e.conversation_id,
 e.conversation_summary,e.context_revision,e.published_version_id,e.created_at,e.closed_at,
 COALESCE(n.description_override,v.description),COALESCE(n.background_summary_override,v.background_summary),t.deleted_at IS NOT NULL
 FROM editing_sessions e JOIN tests t ON t.id=e.test_id LEFT JOIN test_versions v ON v.id=e.source_version_id
 LEFT JOIN test_version_notes n ON n.version_id=v.id`

func scanEditing(row core.Scanner) (EditingSession, error) {
	var s EditingSession
	var description, background *string
	err := row.Scan(&s.ID, &s.TestID, &s.WorkspaceID, &s.Status, &s.SourceVersionID, &s.ConversationID, &s.ConversationSummary, &s.ContextRevision, &s.PublishedVersionID, &s.CreatedAt, &s.ClosedAt, &description, &background, &s.TestDeleted)
	if err == nil && s.SourceVersionID != nil {
		s.SourceVersion = &core.SourceVersion{ID: *s.SourceVersionID, Description: *description, BackgroundSummary: *background}
	}
	s.CreatedAt = s.CreatedAt.UTC()
	s.PendingRunIDs = []string{}
	return s, core.DBError(err)
}

func ReadEditing(ctx context.Context, q core.QueryDB, testID, id string) (EditingSession, error) {
	if id == "" {
		return scanEditing(q.QueryRowContext(ctx, editingSelect+` WHERE e.test_id=$1 AND e.status IN ('active','discarding')`, testID))
	}
	return scanEditing(q.QueryRowContext(ctx, editingSelect+` WHERE e.test_id=$1 AND e.id=$2`, testID, id))
}

func ReadEditingStatus(ctx context.Context, q core.QueryDB, testID, id string) (string, int64, error) {
	var status string
	var revision int64
	err := q.QueryRowContext(ctx, `SELECT context_revision,status FROM editing_sessions WHERE id=$1 AND test_id=$2`, id, testID).Scan(&revision, &status)
	return status, revision, core.DBError(err)
}

// SourceReportSettings reads the report snapshot from the editing session's source version.
func SourceReportSettings(ctx context.Context, q core.QueryDB, sessionID string) ([]byte, error) {
	var raw []byte
	err := q.QueryRowContext(ctx, `SELECT v.custom_report FROM editing_sessions e
 LEFT JOIN test_versions v ON v.id=e.source_version_id AND v.test_id=e.test_id
 WHERE e.id=$1`, sessionID).Scan(&raw)
	return raw, err
}

func RequireEditingDraft(ctx context.Context, tx *sql.Tx, testID, id string, access ...WorkspaceEditingAccess) (DraftState, EditingSession, error) {
	if !core.ValidID(id) {
		return DraftState{}, EditingSession{}, core.ErrInvalid
	}
	if _, err := LockEditingTest(ctx, tx, testID, access...); err != nil {
		return DraftState{}, EditingSession{}, err
	}
	s, err := ReadEditing(ctx, tx, testID, id)
	if err != nil {
		return DraftState{}, s, err
	}
	if s.Status != "active" {
		return DraftState{}, s, fmt.Errorf("%w: editing session is not active", core.ErrConflict)
	}
	d, err := LockDraftState(ctx, tx, testID)
	if err == nil && d.EditingSessionID != id {
		err = core.ErrConflict
	}
	return d, s, err
}

func requireUnremovedTest(ctx context.Context, tx *sql.Tx, testID string) error {
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM tests WHERE id=$1 AND deleted_at IS NULL)`, testID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return core.ErrNotFound
	}
	return nil
}

func insertEditingSession(ctx context.Context, tx *sql.Tx, testID, id, conversationID string) (string, error) {
	err := tx.QueryRowContext(ctx, `INSERT INTO editing_sessions(id,test_id,status,source_version_id,conversation_id)
          SELECT $1,id,'active',published_version_id,$3 FROM tests WHERE id=$2 AND deleted_at IS NULL RETURNING id`, id, testID, conversationID).Scan(&id)
	return id, core.DBError(err)
}

type editingSeed struct {
	script, origin string
	module, stages []byte
}

func readEditingSeed(ctx context.Context, tx *sql.Tx, testID string) (editingSeed, error) {
	var seed editingSeed
	err := tx.QueryRowContext(ctx, `SELECT COALESCE(v.script,''),CASE WHEN v.id IS NULL THEN 'ai' ELSE v.script_origin END,COALESCE(v.module,'null'::jsonb),COALESCE(v.stages,'[]'::jsonb) FROM tests t LEFT JOIN test_versions v ON v.id=t.published_version_id WHERE t.id=$1`, testID).Scan(&seed.script, &seed.origin, &seed.module, &seed.stages)
	return seed, err
}

func insertInitialDraft(ctx context.Context, tx *sql.Tx, testID, id string, seed editingSeed, settings *workspacedomain.WorkspaceSettings, workspaceContext *workspacedomain.WorkspaceContext) error {
	var revision int
	if err := tx.QueryRowContext(ctx, `INSERT INTO draft_revisions(test_id,revision,script,script_hash,timeout_ms,workspace_settings,workspace_context,script_origin,module,stages)
          SELECT $1,COALESCE(MAX(revision),0)+1,$2,$3,$4,$5,$6,$7,$8,$9 FROM draft_revisions WHERE test_id=$1 RETURNING revision`, testID, seed.script, core.ScriptHash(seed.script), settings.TimeoutMS, workspacedomain.SettingsJSON(settings), core.JSONText(workspaceContext), seed.origin, string(seed.module), string(seed.stages)).Scan(&revision); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO drafts(test_id,current_revision,editing_session_id) VALUES($1,$2,$3)`, testID, revision, id)
	return err
}

func closeDiscardedSession(ctx context.Context, tx *sql.Tx, testID, id string) error {
	closed, err := tx.ExecContext(ctx, `UPDATE editing_sessions SET status='discarded',closed_at=now() WHERE id=$1 AND test_id=$2 AND status='discarding'`, id, testID)
	if err != nil {
		return err
	}
	if count, err := closed.RowsAffected(); err != nil || count == 0 {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM drafts WHERE test_id=$1 AND editing_session_id=$2`, testID, id); err != nil {
		return err
	}
	// Keep immutable Run and conversation records available for cleanup and replay.
	_, err = tx.ExecContext(ctx, `UPDATE tests t SET deleted_at=now()
 WHERE t.id=$1 AND t.kind='test' AND t.published_version_id IS NULL AND t.deleted_at IS NULL
   AND NOT EXISTS (SELECT 1 FROM test_versions v WHERE v.test_id=t.id)`, testID)
	return err
}

func markEditingDiscarding(ctx context.Context, tx *sql.Tx, id string) error {
	_, err := tx.ExecContext(ctx, `UPDATE editing_sessions SET status='discarding' WHERE id=$1`, id)
	return err
}

type discardTarget struct{ testID, sessionID string }

func (s store) discardingSessions(ctx context.Context) ([]discardTarget, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT test_id,id FROM editing_sessions WHERE status='discarding' ORDER BY id LIMIT 32`)
	if err != nil {
		return nil, err
	}
	var targets []discardTarget
	for rows.Next() {
		var pair discardTarget
		if err := rows.Scan(&pair.testID, &pair.sessionID); err != nil {
			rows.Close()
			return nil, err
		}
		targets = append(targets, pair)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	return targets, nil
}

func readReplacement(ctx context.Context, tx *sql.Tx, sessionID string) (*string, error) {
	var replacementID *string
	err := tx.QueryRowContext(ctx, `SELECT e.replacement_test_id FROM editing_sessions e JOIN tests t ON t.id=e.test_id
 WHERE e.id=$1 AND t.kind='test'`, sessionID).Scan(&replacementID)
	return replacementID, core.DBError(err)
}

func bindReplacement(ctx context.Context, tx *sql.Tx, sessionID, newTestID string) error {
	_, err := tx.ExecContext(ctx, `UPDATE editing_sessions SET replacement_test_id=$2 WHERE id=$1`, sessionID, newTestID)
	return err
}
