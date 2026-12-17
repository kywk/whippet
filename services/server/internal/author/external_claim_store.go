package author

import (
	"context"
	"database/sql"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
)

func findClaimByRun(ctx context.Context, q core.QueryDB, run string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT `+externalClaimColumns+` FROM external_author_claims WHERE run_id=$1`, run)
}

func findClaimForToken(ctx context.Context, q core.QueryDB, run string, token string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT `+externalClaimColumns+` FROM external_author_claims WHERE run_id=$1 AND token_id=$2`, run, token)
}

func findScopedClaim(ctx context.Context, q core.QueryDB, run string, token string, workspace string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT `+externalClaimColumns+` FROM external_author_claims WHERE run_id=$1 AND token_id=$2 AND workspace_id=$3`, run, token, workspace)
}

func findClaimForRequest(ctx context.Context, q core.QueryDB, run string, token string, request string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT `+externalClaimColumns+` FROM external_author_claims WHERE run_id=$1 AND token_id=$2 AND request_id=$3`, run, token, request)
}

func readExternalTaskSnapshot(ctx context.Context, q core.QueryDB, run string, attempt string, workspace string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT r.test_id,r.author_payload,r.script_snapshot,r.workspace_settings,r.workspace_context,COALESCE(g.author_snapshot,d.remote->'authorSnapshot')
		FROM runs r LEFT JOIN gateway_author_dispatches g ON g.run_id=r.id AND g.workspace_id=r.workspace_id
		LEFT JOIN agent_dispatches d ON d.run_id=r.id AND d.workspace_id=r.workspace_id
		WHERE r.id=$1 AND r.attempt_id=$2 AND r.workspace_id=$3`, run, attempt, workspace)
}

func findClaimByRequest(ctx context.Context, q core.QueryDB, token string, request string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT `+externalClaimColumns+` FROM external_author_claims
		WHERE token_id=$1 AND (request_id=$2 OR EXISTS(SELECT FROM gateway_external_requests x
		 WHERE x.run_id=external_author_claims.run_id AND x.token_id=$1 AND x.claim_receipt_request_id=$2))`, token, request)
}

func findActiveClaim(ctx context.Context, q core.QueryDB, token string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT `+externalClaimColumns+` FROM external_author_claims WHERE token_id=$1 AND state='active'`, token)
}

func readWorkspaceClaimContext(ctx context.Context, q core.QueryDB, conversation string, workspace string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT c.context_revision,w.lifecycle FROM conversations c JOIN workspaces w ON w.id=c.workspace_id WHERE c.id=$1 AND c.workspace_id=$2 AND c.owner_type='workspace'`, conversation, workspace)
}

func readTestClaimContext(ctx context.Context, q core.QueryDB, session string, workspace string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT e.context_revision,e.status FROM editing_sessions e JOIN tests t ON t.id=e.test_id WHERE e.id=$1 AND t.workspace_id=$2`, session, workspace)
}

func readGatewayToolCeiling(ctx context.Context, q core.QueryDB, run string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT author_snapshot->'externalTools',actor_token_id IS NOT NULL
			FROM gateway_author_dispatches WHERE run_id=$1`, run)
}

func startExternalAttempt(ctx context.Context, q core.Execer, run string, attempt string, workspace string, gateway bool, token string) (sql.Result, error) {
	return q.ExecContext(ctx, `UPDATE runs SET status='running',attempt_id=$2,started_at=now(),slot_released=NOT $4
	WHERE id=$1 AND status='queued' AND (EXISTS(SELECT FROM gateway_author_dispatches route WHERE route.run_id=runs.id AND route.capability='whippet.author.external') OR EXISTS(SELECT FROM agent_dispatches ad WHERE ad.run_id=runs.id AND ad.source_kind='external')) AND workspace_id=$3 AND $4 = EXISTS(
	 SELECT FROM gateway_author_dispatches g JOIN gateway_external_requests x ON x.run_id=g.run_id
	 WHERE g.run_id=runs.id AND g.gateway_attempt_id IS NOT NULL AND x.token_id=$5 AND g.settled_at IS NULL AND NOT g.remote_cancelling)
	AND ($4 OR NOT EXISTS(SELECT FROM gateway_author_dispatches WHERE run_id=runs.id))`, run, attempt, workspace, gateway, token)
}

func insertClaim(ctx context.Context, q core.Execer, run string, attempt string, lease string, token string, workspace string, request string, expires time.Time, deadline time.Time, revision int64, tools string) (sql.Result, error) {
	return q.ExecContext(ctx, `INSERT INTO external_author_claims(run_id,attempt_id,lease_id,token_id,workspace_id,request_id,state,expires_at,deadline_at,context_revision,allowed_tools) VALUES($1,$2,$3,$4,$5,$6,'active',$7,$8,$9,$10)`, run, attempt, lease, token, workspace, request, expires, deadline, revision, tools)
}

func lockClaim(ctx context.Context, q core.QueryDB, run string, attempt string, lease string, token string, workspace string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT `+externalClaimColumns+` FROM external_author_claims WHERE run_id=$1 AND attempt_id=$2 AND lease_id=$3 AND token_id=$4 AND workspace_id=$5 FOR UPDATE`, run, attempt, lease, token, workspace)
}

func readScopedAuthorPayload(ctx context.Context, q core.QueryDB, run string, workspace string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT author_payload FROM runs WHERE id=$1 AND workspace_id=$2`, run, workspace)
}

func lockWorkspaceExternalRun(ctx context.Context, q core.QueryDB, run string, workspace string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT r.status,r.attempt_id,CASE WHEN (EXISTS(SELECT FROM gateway_author_dispatches route WHERE route.run_id=r.id AND route.capability='whippet.author.external') OR EXISTS(SELECT FROM agent_dispatches ad WHERE ad.run_id=r.id AND ad.source_kind IN ('external','corgi'))) THEN 'external' ELSE 'builtin' END,(w.settings->>'revision')::integer,c.context_revision FROM runs r JOIN workspaces w ON w.id=r.workspace_id JOIN conversations c ON c.id=(r.author_payload->>'conversationId')::uuid AND c.workspace_id=w.id AND c.owner_type='workspace' WHERE r.id=$1 AND r.workspace_id=$2 AND r.test_id IS NULL FOR UPDATE OF r`, run, workspace)
}

func lockTestExternalRun(ctx context.Context, q core.QueryDB, run string, workspace string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT r.status,r.attempt_id,e.status,e.context_revision,r.script_origin FROM runs r JOIN editing_sessions e ON e.id=r.editing_session_id WHERE r.id=$1 AND r.workspace_id=$2 AND (EXISTS(SELECT FROM gateway_author_dispatches route WHERE route.run_id=r.id AND route.capability='whippet.author.external') OR EXISTS(SELECT FROM agent_dispatches ad WHERE ad.run_id=r.id AND ad.source_kind IN ('external','corgi'))) FOR UPDATE OF r`, run, workspace)
}

func extendClaim(ctx context.Context, q core.Execer, run string, expires time.Time) (sql.Result, error) {
	return q.ExecContext(ctx, `UPDATE external_author_claims SET expires_at=$2 WHERE run_id=$1`, run, expires)
}

func readExternalSubmissionSkill(ctx context.Context, q core.QueryDB, run string, workspace string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT test_id,author_payload->>'skillId' FROM runs WHERE id=$1 AND workspace_id=$2 AND (EXISTS(SELECT FROM gateway_author_dispatches route WHERE route.run_id=runs.id AND route.capability='whippet.author.external') OR EXISTS(SELECT FROM agent_dispatches ad WHERE ad.run_id=runs.id AND ad.source_kind IN ('external','corgi'))) AND kind='author'`, run, workspace)
}

func readExternalAppliedResult(ctx context.Context, q core.QueryDB, run string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT applied_revision,validation_run_id FROM messages WHERE run_id=$1 AND role='assistant' ORDER BY sequence DESC LIMIT 1`, run)
}

func submitClaim(ctx context.Context, q core.Execer, run string, submit string, hash []byte, result string) (sql.Result, error) {
	return q.ExecContext(ctx, `UPDATE external_author_claims SET state='submitted',submit_id=$2,submit_hash=$3,result=$4 WHERE run_id=$1 AND state='active'`, run, submit, hash, result)
}

func lockExpiredClaims(ctx context.Context, q core.QueryDB) (*sql.Rows, error) {
	return q.QueryContext(ctx, `SELECT `+externalClaimColumns+` FROM external_author_claims
 WHERE state='active' AND (expires_at<=now() OR deadline_at<=now())
 AND NOT EXISTS(SELECT FROM gateway_external_candidates g WHERE g.run_id=external_author_claims.run_id)
 ORDER BY workspace_id,run_id FOR UPDATE SKIP LOCKED`)
}

func expireClaim(ctx context.Context, q core.Execer, run string) (sql.Result, error) {
	return q.ExecContext(ctx, `UPDATE external_author_claims SET state='timed_out' WHERE run_id=$1 AND state='active'`, run)
}

func expireClaimRun(ctx context.Context, q core.Execer, run string, message string) (sql.Result, error) {
	return q.ExecContext(ctx, `UPDATE runs SET status=CASE WHEN EXISTS(SELECT FROM gateway_author_dispatches g WHERE g.run_id=runs.id) THEN 'cancelling'
 WHEN status='cancelling' THEN 'cancelled' ELSE 'timed_out' END,
 error=CASE WHEN status='cancelling' THEN error ELSE $2 END,finished_at=CASE WHEN slot_released THEN now() ELSE finished_at END
 WHERE id=$1 AND status IN ('running','cancelling')`, run, message)
}

func recoverExternalToolCalls(ctx context.Context, q core.Execer) (sql.Result, error) {
	return q.ExecContext(ctx, `UPDATE external_author_tool_calls t SET state='unknown' WHERE t.state='sent'
		AND EXISTS (SELECT FROM gateway_author_dispatches g WHERE g.run_id=t.run_id AND g.settled_at IS NULL)`)
}

func revokeExternalClaims(ctx context.Context, q core.Execer, token string) (sql.Result, error) {
	return q.ExecContext(ctx, `WITH revoked AS (
 UPDATE external_author_claims SET state='revoked' WHERE token_id=$1 AND state='active' RETURNING run_id
) UPDATE runs SET status=CASE WHEN EXISTS(SELECT FROM gateway_author_dispatches g WHERE g.run_id=runs.id) THEN 'cancelling' ELSE 'cancelled' END,
 error='external author token revoked',finished_at=CASE WHEN slot_released THEN now() ELSE finished_at END
 WHERE id IN (SELECT run_id FROM revoked) AND status IN ('running','cancelling')`, token)
}

func BindBrowser(ctx context.Context, q core.Execer, run, session string) error {
	_, err := q.ExecContext(ctx, `UPDATE external_author_claims SET browser_session_id=$2 WHERE run_id=$1`, run, session)
	return err
}

func HasActiveExternalClaim(ctx context.Context, q core.QueryDB, token string) (bool, error) {
	var active bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM external_author_claims WHERE token_id=$1 AND state='active')`, token).Scan(&active)
	return active, err
}

// lockNextAgentExternalRun picks the next queued author Run routed to an
// external source for this workspace and not bound to a Bridge individual. It
// needs no Gateway row: the route snapshot, a still-enabled source and the
// workspace grant are the whole condition.
func lockNextAgentExternalRun(ctx context.Context, q core.QueryDB, workspace string) (string, error) {
	var runID string
	err := q.QueryRowContext(ctx, `SELECT r.id FROM runs r
 JOIN agent_dispatches d ON d.run_id=r.id AND d.workspace_id=r.workspace_id
 JOIN agent_sources s ON s.id=d.source_id
 WHERE r.workspace_id=$1 AND r.kind='author' AND r.status='queued'
 AND d.source_kind='external' AND d.execution='managed' AND d.instance_id IS NULL
 AND s.enabled AND d.role = ANY(s.roles)
 AND ((s.scope='workspace' AND s.owner_workspace_id=r.workspace_id AND (SELECT allow_workspace_external FROM agent_policy LIMIT 1) IS NOT FALSE)
   OR (s.scope='site' AND EXISTS(SELECT FROM source_grants g WHERE g.source_id=s.id AND g.workspace_id=r.workspace_id AND g.role=d.role)))
 AND NOT EXISTS(SELECT FROM gateway_author_dispatches g WHERE g.run_id=r.id)
 AND r.created_at > now()-make_interval(secs=>LEAST(300::float8, COALESCE((r.author_payload#>>'{budget,maxDurationMS}')::float8/1000.0, 300::float8)))
 AND r.author_payload->>'skillId' IN ('test-author','acceptance-summary','module-authoring','usecase-planner','workspace-author')
 ORDER BY r.queue_seq FOR UPDATE OF r SKIP LOCKED LIMIT 1`, workspace).Scan(&runID)
	return runID, err
}
