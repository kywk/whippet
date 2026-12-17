package author

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/core"
)

func readRunTest(ctx context.Context, q core.QueryDB, run string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT test_id FROM runs WHERE id=$1`, run)
}

func lockContinuationSource(ctx context.Context, q core.QueryDB, run string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT kind,status,editing_session_id,slot_released,author_partial,author_partial_context_revision,author_payload,COALESCE(draft_revision,0),CASE WHEN (EXISTS(SELECT FROM gateway_author_dispatches route WHERE route.run_id=runs.id AND route.capability='whippet.author.external') OR EXISTS(SELECT FROM agent_dispatches ad WHERE ad.run_id=runs.id AND ad.source_kind IN ('external','corgi'))) THEN 'external' ELSE 'builtin' END FROM runs WHERE id=$1 FOR UPDATE`, run)
}

func readSessionTest(ctx context.Context, q core.QueryDB, session string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT test_id FROM editing_sessions WHERE id=$1`, session)
}

func readContinuation(ctx context.Context, q core.QueryDB, sourceRun string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT run_id,editing_session_id,revision FROM author_continuations WHERE source_run_id=$1`, sourceRun)
}

func insertContinuation(ctx context.Context, q core.Execer, sourceRun string, run string, session string, revision int) (sql.Result, error) {
	return q.ExecContext(ctx, `INSERT INTO author_continuations(source_run_id,run_id,editing_session_id,revision) VALUES($1,$2,$3,$4)`, sourceRun, run, session, revision)
}

func compareContinuationSnapshots(ctx context.Context, q core.QueryDB, sourceRun string, childRun string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT s.workspace_context IS NOT DISTINCT FROM n.workspace_context
 AND s.workspace_settings IS NOT DISTINCT FROM n.workspace_settings
 AND s.authorization_revision IS NOT DISTINCT FROM n.authorization_revision
 AND s.scope_proposal_id IS NOT DISTINCT FROM n.scope_proposal_id
 AND s.author_payload->'skills'=n.author_payload->'skills'
 AND s.author_payload->'model'=n.author_payload->'model'
 AND s.author_payload->'runtime' IS NOT DISTINCT FROM n.author_payload->'runtime'
 AND s.author_payload->'toolRegistryVersion'=n.author_payload->'toolRegistryVersion'
 AND s.author_payload->'toolRegistrySha256'=n.author_payload->'toolRegistrySha256'
 FROM runs s JOIN runs n ON n.id=$2 WHERE s.id=$1`, sourceRun, childRun)
}
