package testcase

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/whippet/whippet/services/server/internal/core"
)

const testColumns = `id,workspace_id,name,
 COALESCE((SELECT n.description_override FROM test_version_notes n WHERE n.version_id=tests.published_version_id),description),
 published_version_id,kind,slug,deleted_at IS NOT NULL AND archived_at IS NULL,archived_at IS NOT NULL,
 COALESCE(tags,'null'::jsonb),metadata_revision,
 (SELECT json_build_object('id',e.id,'status',e.status,'draftRevision',d.current_revision,'updatedAt',d.updated_at)
  FROM editing_sessions e JOIN drafts d ON d.editing_session_id=e.id
  WHERE e.test_id=tests.id AND e.status IN ('active','discarding'))`

func scanTest(row core.Scanner) (Test, error) {
	var t Test
	var active, tags []byte
	err := row.Scan(&t.ID, &t.WorkspaceID, &t.Name, &t.Description, &t.PublishedVersionID, &t.Kind, &t.Slug, &t.Deleted, &t.Archived, &tags, &t.MetadataRevision, &active)
	if err == nil {
		err = json.Unmarshal(tags, &t.Tags)
	}
	if err == nil && len(active) > 0 {
		err = json.Unmarshal(active, &t.ActiveEditingSession)
	}
	return t, core.DBError(err)
}

func (s *Service) Tests(ctx context.Context, workspaceID string) ([]Test, error) {
	return s.store.listTests(ctx, workspaceID, false)
}

func (s *Service) ArchivedTests(ctx context.Context, workspaceID string) ([]Test, error) {
	return s.store.listTests(ctx, workspaceID, true)
}

func (s store) listTests(ctx context.Context, workspaceID string, archived bool) ([]Test, error) {
	var exists bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM workspaces WHERE id=$1)`, workspaceID).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, core.ErrNotFound
	}
	filter := "deleted_at IS NULL"
	if archived {
		filter = "archived_at IS NOT NULL"
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+testColumns+` FROM tests WHERE workspace_id=$1 AND `+filter+` ORDER BY id`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Test{}
	for rows.Next() {
		t, err := scanTest(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, t)
	}
	return items, rows.Err()
}

func (s *Service) Test(ctx context.Context, id string) (Test, error) {
	test, err := ReadTest(ctx, s.store.db, id)
	if test.Deleted {
		return Test{}, core.ErrNotFound
	}
	return test, err
}

func ReadTest(ctx context.Context, q core.QueryDB, id string) (Test, error) {
	return scanTest(q.QueryRowContext(ctx, `SELECT `+testColumns+` FROM tests WHERE id=$1`, id))
}

func ReadWorkspaceTest(ctx context.Context, q core.QueryDB, id, workspaceID string) (Test, error) {
	return scanTest(q.QueryRowContext(ctx, `SELECT `+testColumns+` FROM tests WHERE id=$1 AND workspace_id=$2`, id, workspaceID))
}

func RequireTestOwner(ctx context.Context, q core.QueryDB, id, workspaceID string) error {
	err := q.QueryRowContext(ctx, `SELECT id FROM tests WHERE id=$1 AND workspace_id=$2`, id, workspaceID).Scan(&id)
	return core.DBError(err)
}

func TestKind(ctx context.Context, q core.QueryDB, id string) (string, error) {
	var kind string
	err := q.QueryRowContext(ctx, `SELECT kind FROM tests WHERE id=$1`, id).Scan(&kind)
	return kind, err
}

func testName(ctx context.Context, q core.QueryDB, id string) (string, error) {
	var name string
	err := q.QueryRowContext(ctx, `SELECT name FROM tests WHERE id=$1`, id).Scan(&name)
	return name, err
}

func insertTest(ctx context.Context, q core.QueryDB, workspaceID, name, description string) (Test, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "未命名測試"
	}
	if name == "" || len(name) > 200 || len(description) > 16<<10 {
		return Test{}, fmt.Errorf("%w: name is required (max 200 bytes); description max 16 KiB", core.ErrInvalid)
	}
	return scanTest(q.QueryRowContext(ctx, `INSERT INTO tests(id,workspace_id,name,description)
        SELECT $1,id,$3,$4 FROM workspaces WHERE id=$2 RETURNING `+testColumns,
		core.NewID(), workspaceID, name, description))
}

func InsertPlatformTest(ctx context.Context, q core.QueryDB, workspace, name, description, kind string, slug *string) (Test, error) {
	if kind == "" {
		kind = "test"
	}
	if kind == "test" && slug == nil {
		return insertTest(ctx, q, workspace, name, description)
	}
	if (kind != "module" && kind != "usecase") || (kind == "module" && (slug == nil || !moduleSlug.MatchString(*slug))) || (kind == "usecase" && slug != nil) {
		return Test{}, core.ErrInvalid
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = "未命名測試"
	}
	if len(name) > 200 || len(description) > 16384 {
		return Test{}, core.ErrInvalid
	}
	return scanTest(q.QueryRowContext(ctx, `INSERT INTO tests(id,workspace_id,name,description,kind,slug) SELECT $1,id,$3,$4,$5,$6 FROM workspaces WHERE id=$2 RETURNING `+testColumns, core.NewID(), workspace, name, description, kind, slug))
}

func readPlatformTestKind(ctx context.Context, q core.QueryDB, id string) (string, *string, error) {
	var kind string
	var slug *string
	err := q.QueryRowContext(ctx, `SELECT kind,slug FROM tests WHERE id=$1`, id).Scan(&kind, &slug)
	return kind, slug, err
}

func readArchiveState(ctx context.Context, tx *sql.Tx, id string) (bool, bool, error) {
	var deleted, draftOpen bool
	if err := tx.QueryRowContext(ctx, `SELECT deleted_at IS NOT NULL, EXISTS(SELECT 1 FROM editing_sessions
 WHERE test_id=$1 AND status IN ('active','discarding')) FROM tests WHERE id=$1`, id).Scan(&deleted, &draftOpen); err != nil {
		return false, false, core.DBError(err)
	}
	return deleted, draftOpen, nil
}

func markTestArchived(ctx context.Context, tx *sql.Tx, id string) error {
	_, err := tx.ExecContext(ctx, `UPDATE tests SET deleted_at=now(), archived_at=now() WHERE id=$1`, id)
	return err
}

func lockTestMetadata(ctx context.Context, tx *sql.Tx, testID string) (int, *string, error) {
	var revision int
	var versionID *string
	if err := tx.QueryRowContext(ctx, `SELECT metadata_revision,published_version_id FROM tests WHERE id=$1 AND deleted_at IS NULL FOR UPDATE`, testID).Scan(&revision, &versionID); err != nil {
		return 0, nil, core.DBError(err)
	}
	return revision, versionID, nil
}

func saveVersionNotes(ctx context.Context, tx *sql.Tx, versionID string, patch TestMetadataPatch) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO test_version_notes(version_id,description_override,background_summary_override)
 VALUES($1,$2,$3) ON CONFLICT(version_id) DO UPDATE SET
 description_override=COALESCE(EXCLUDED.description_override,test_version_notes.description_override),
 background_summary_override=COALESCE(EXCLUDED.background_summary_override,test_version_notes.background_summary_override)`,
		versionID, patch.Description, patch.BackgroundSummary)
	return err
}

func updateTestTags(ctx context.Context, tx *sql.Tx, testID string, tags any) (Test, error) {
	return scanTest(tx.QueryRowContext(ctx, `UPDATE tests SET tags=COALESCE($2::jsonb,tags),
 metadata_revision=metadata_revision+1 WHERE id=$1 RETURNING `+testColumns, testID, tags))
}
