package testcase

import (
	"context"

	"github.com/whippet/whippet/services/server/internal/core"
)

// PlanStore provides transaction-scoped operations used by Plan orchestration.
type PlanStore struct{}

func (PlanStore) ReadPlanTestKind(ctx context.Context, q core.QueryDB, test string) (kind, slug string, err error) {
	err = q.QueryRowContext(ctx, `SELECT kind,slug FROM tests WHERE id=$1`, test).Scan(&kind, &slug)
	return
}

func (PlanStore) FindPlannableModule(ctx context.Context, q core.QueryDB, version, workspace, action string) (test string, err error) {
	err = q.QueryRowContext(ctx, `SELECT t.id FROM test_versions v JOIN tests t ON t.id=v.test_id
 WHERE v.id=$1 AND t.workspace_id=$2 AND t.kind='module' AND (t.deleted_at IS NULL OR $3='reuse')
 AND v.module IS NOT NULL`, version, workspace, action).Scan(&test)
	return
}

func (PlanStore) ReadPlanEditingStatus(ctx context.Context, q core.QueryDB, test, session string) (kind, status string, err error) {
	err = q.QueryRowContext(ctx, `SELECT t.kind,e.status FROM tests t JOIN editing_sessions e ON e.test_id=t.id WHERE t.id=$1 AND e.id=$2`, test, session).Scan(&kind, &status)
	return
}

func (PlanStore) AdvancePlanContext(ctx context.Context, q core.Execer, session string) error {
	_, err := q.ExecContext(ctx, `UPDATE editing_sessions SET context_revision=context_revision+1 WHERE id=$1`, session)
	return err
}

func (PlanStore) ReadBatchTiming(ctx context.Context, q core.QueryDB, version string) (contextRevision int64, timeout int, err error) {
	err = q.QueryRowContext(ctx, `SELECT context_revision,timeout_ms FROM test_versions WHERE id=$1`, version).Scan(&contextRevision, &timeout)
	return
}

func (PlanStore) ReadPlanTestMetadata(ctx context.Context, q core.QueryDB, test string) (name string, description *string, err error) {
	err = q.QueryRowContext(ctx, `SELECT name,description FROM tests WHERE id=$1`, test).Scan(&name, &description)
	return
}

func (PlanStore) ReadBatchMetadata(ctx context.Context, q core.QueryDB, version string) (name string, description *string, err error) {
	err = q.QueryRowContext(ctx, `SELECT COALESCE(published_name,module->>'slug'),description FROM test_versions WHERE id=$1`, version).Scan(&name, &description)
	return
}

func (PlanStore) ReadPlanWorkspace(ctx context.Context, q core.QueryDB, test string) (workspace string, err error) {
	err = q.QueryRowContext(ctx, `SELECT workspace_id FROM tests WHERE id=$1`, test).Scan(&workspace)
	return
}

func (PlanStore) InsertPlannedModule(ctx context.Context, q core.Execer, test, workspace, slug, description string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO tests(id,workspace_id,name,description,kind,slug) VALUES($1,$2,$3,$4,'module',$3)`, test, workspace, slug, description)
	return err
}

func (PlanStore) ReadPlanModuleVersion(ctx context.Context, q core.QueryDB, version, workspace string) (test, script string, module []byte, err error) {
	err = q.QueryRowContext(ctx, `SELECT t.id,v.script,v.module FROM test_versions v JOIN tests t ON t.id=v.test_id WHERE v.id=$1 AND t.workspace_id=$2 AND t.kind='module'`, version, workspace).Scan(&test, &script, &module)
	return
}

func (PlanStore) InsertPlannedEditingSession(ctx context.Context, q core.Execer, session, test string, source *string, conversation string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO editing_sessions(id,test_id,status,source_version_id,conversation_id) VALUES($1,$2,'active',$3,$4)`, session, test, source, conversation)
	return err
}

func (PlanStore) InsertPlannedRevision(ctx context.Context, q core.QueryDB, test, script, hash string, timeout int, settings, scope, module string) (revision int, err error) {
	err = q.QueryRowContext(ctx, `INSERT INTO draft_revisions(test_id,revision,script,script_hash,timeout_ms,workspace_settings,workspace_context,script_origin,module,stages) SELECT $1,COALESCE(MAX(revision),0)+1,$2,$3,$4,$5,$6,'ai',$7,'[]'::jsonb FROM draft_revisions WHERE test_id=$1 RETURNING revision`, test, script, hash, timeout, settings, scope, module).Scan(&revision)
	return
}

func (PlanStore) InsertPlannedDraft(ctx context.Context, q core.Execer, test string, revision int, session string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO drafts(test_id,current_revision,editing_session_id) VALUES($1,$2,$3)`, test, revision, session)
	return err
}

func (PlanStore) SetPlanContext(ctx context.Context, q core.Execer, session string, revision int64) error {
	_, err := q.ExecContext(ctx, `UPDATE editing_sessions SET context_revision=$2 WHERE id=$1`, session, revision)
	return err
}

func (PlanStore) ReadPlanTestName(ctx context.Context, q core.QueryDB, test string) (name string, err error) {
	return testName(ctx, q, test)
}

func (PlanStore) InsertVersionDependency(ctx context.Context, q core.Execer, version, module string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO version_dependencies(version_id,module_version_id) VALUES($1,$2)`, version, module)
	return err
}

func (PlanStore) ReadUseCaseEditingWorkspace(ctx context.Context, q core.QueryDB, test, session string) (workspace string, err error) {
	err = q.QueryRowContext(ctx, `SELECT t.workspace_id FROM tests t JOIN editing_sessions e ON e.test_id=t.id WHERE t.id=$1 AND e.id=$2 AND t.kind='usecase'`, test, session).Scan(&workspace)
	return
}

func (PlanStore) HasPlannedModuleSlug(ctx context.Context, q core.QueryDB, workspace, slug string) (exists bool, err error) {
	err = q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM tests WHERE workspace_id=$1 AND slug=$2)`, workspace, slug).Scan(&exists)
	return
}

func (PlanStore) TestKind(ctx context.Context, q core.QueryDB, id string) (string, error) {
	return TestKind(ctx, q, id)
}

func (PlanStore) ReadPlanModuleMetadata(ctx context.Context, q core.QueryDB, version, test, workspaceID string) ([]byte, error) {
	var raw []byte
	err := q.QueryRowContext(ctx, `SELECT v.module FROM test_versions v JOIN tests t ON t.id=v.test_id WHERE v.id=$1 AND t.id=$2 AND t.workspace_id=$3`, version, test, workspaceID).Scan(&raw)
	return raw, err
}
