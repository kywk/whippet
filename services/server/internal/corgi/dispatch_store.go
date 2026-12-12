package corgi

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/core"
)

func NextManagedDispatch(ctx context.Context, q core.QueryDB) (Dispatch, error) {
	return scanGatewayDispatch(q.QueryRowContext(ctx, gatewayDispatchSelect+` WHERE r.status='queued' AND g.settled_at IS NULL AND g.capability<>'whippet.author.external' ORDER BY r.queue_seq LIMIT 1`))
}

func DispatchByAttempt(ctx context.Context, q core.QueryDB, attempt string) (Dispatch, error) {
	return scanGatewayDispatch(q.QueryRowContext(ctx, gatewayDispatchSelect+` WHERE g.gateway_attempt_id=$1`, attempt))
}

func readDispatch(ctx context.Context, q core.QueryDB, run string) (Dispatch, error) {
	return scanGatewayDispatch(q.QueryRowContext(ctx, gatewayDispatchSelect+` WHERE g.run_id=$1`, run))
}

func readActiveDispatch(ctx context.Context, q core.QueryDB, run string) (Dispatch, error) {
	return scanGatewayDispatch(q.QueryRowContext(ctx, gatewayDispatchSelect+` WHERE g.run_id=$1 AND g.settled_at IS NULL`, run))
}

func lockWorkerResult(ctx context.Context, q core.QueryDB, run string) ([]byte, error) {
	var raw []byte
	err := q.QueryRowContext(ctx, `SELECT worker_result_payload FROM gateway_author_dispatches
                WHERE run_id=$1 AND settled_at IS NULL FOR UPDATE`, run).Scan(&raw)
	return raw, err
}

func completeUnassignedRun(ctx context.Context, q core.Execer, run, status string) error {
	_, err := q.ExecContext(ctx, `UPDATE runs SET status=$2,finished_at=now() WHERE id=$1 AND attempt_id IS NULL
			AND status IN ('queued','cancelling')`, run, status)
	return err
}

func lockSubmissionStarted(ctx context.Context, q core.QueryDB, run string) (bool, error) {
	var started bool
	err := q.QueryRowContext(ctx, `SELECT submit_started FROM gateway_author_dispatches WHERE run_id=$1 FOR UPDATE`, run).Scan(&started)
	return started, err
}

func lockRunAttemptID(ctx context.Context, q core.QueryDB, run string) (*string, error) {
	var currentAttempt *string
	err := q.QueryRowContext(ctx, `SELECT attempt_id FROM runs WHERE id=$1 FOR UPDATE`, run).Scan(&currentAttempt)
	return currentAttempt, err
}

func markDispatchSettled(ctx context.Context, q core.Execer, run string) error {
	_, err := q.ExecContext(ctx, `UPDATE gateway_author_dispatches SET settled_at=now() WHERE run_id=$1 AND settled_at IS NULL`, run)
	return err
}

func releaseRunSlot(ctx context.Context, q core.Execer, run string) error {
	_, err := q.ExecContext(ctx, `UPDATE runs SET slot_released=true WHERE id=$1`, run)
	return err
}

func writeWorkerResult(ctx context.Context, q core.Execer, run, manager, attempt, status, payload string) error {
	return affected(q.ExecContext(ctx, `UPDATE gateway_author_dispatches g SET worker_result=COALESCE(worker_result,$4),
        worker_result_payload=CASE WHEN r.kind='validation' THEN COALESCE(g.worker_result_payload,$5::jsonb) END
		FROM runs r WHERE r.id=g.run_id AND r.id=$1 AND r.manager_id=$2 AND r.attempt_id=$3
		AND g.gateway_attempt_id IS NOT NULL AND (g.worker_result IS NULL OR g.worker_result=$4 OR g.settled_at IS NOT NULL)`, run, manager, attempt, status, payload))
}

func dispatchRunKind(ctx context.Context, q core.QueryDB, run string) (string, error) {
	var kind string
	err := q.QueryRowContext(ctx, `SELECT r.kind FROM runs r JOIN gateway_author_dispatches g ON g.run_id=r.id WHERE r.id=$1`, run).Scan(&kind)
	return kind, err
}

func cancelCapabilityMismatchRun(ctx context.Context, q core.Execer, run string) error {
	_, err := q.ExecContext(ctx, `UPDATE runs SET status='cancelling',error=COALESCE(NULLIF(error,''),'gateway_capability_mismatch')
		WHERE id=$1 AND status IN ('queued','cancelling')`, run)
	return err
}

func writeCapabilityMismatch(ctx context.Context, q core.Execer, run, capability string, attempt, node *string, version *int64, agent string) error {
	_, err := q.ExecContext(ctx, `UPDATE gateway_author_dispatches
		SET last_reason_code='gateway_capability_mismatch',rejected_capability=$2,gateway_attempt_id=$3,node_id=$4,lease_version=$5,assigned_agent_id=$6 WHERE run_id=$1`, run, capability, attempt, node, version, agent)
	return err
}

func lockDispatch(ctx context.Context, q core.QueryDB, run string) (Dispatch, error) {
	return scanGatewayDispatch(q.QueryRowContext(ctx, gatewayDispatchSelect+` WHERE g.run_id=$1 AND g.settled_at IS NULL FOR UPDATE OF r,g`, run))
}

func markRemoteCancelling(ctx context.Context, q core.Execer, run string) error {
	_, err := q.ExecContext(ctx, `UPDATE gateway_author_dispatches SET remote_cancelling=true WHERE run_id=$1`, run)
	return err
}

func touchDispatch(ctx context.Context, q core.Execer, run string) error {
	_, err := q.ExecContext(ctx, `UPDATE gateway_author_dispatches SET checked_at=now()
		WHERE run_id=$1 AND retry_after IS NULL`, run)
	return err
}

func cancelGatewayRun(ctx context.Context, q core.Execer, run string) error {
	_, err := q.ExecContext(ctx, `UPDATE runs SET status='cancelling' WHERE id=$1 AND status IN ('queued','dispatched','running','collecting')`, run)
	return err
}

func assignManagerAttempt(ctx context.Context, q core.Execer, run, manager, attempt string) error {
	_, err := q.ExecContext(ctx, `UPDATE runs SET manager_id=$2,attempt_id=$3,status='dispatched',slot_released=false WHERE id=$1`, run, manager, attempt)
	return err
}

func dispatchSubmissionPending(ctx context.Context, q core.QueryDB, run, workspace, project, actor string) (bool, error) {
	var pending bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM gateway_author_dispatches
				WHERE run_id=$1 AND task_id IS NULL AND submit_started AND settled_at IS NULL
				AND corgi_workspace_id=$2 AND corgi_project_id=$3
				AND COALESCE(actor_id,'whippet-mcp:'||actor_token_id::text)=$4)`, run, workspace, project, actor).Scan(&pending)
	return pending, err
}

func dispatchByRemoteTask(ctx context.Context, q core.QueryDB, task string) (Dispatch, error) {
	return scanGatewayDispatch(q.QueryRowContext(ctx, gatewayDispatchSelect+` WHERE g.task_id=$1 AND g.settled_at IS NULL`, task))
}

func pendingDispatchRows(ctx context.Context, q core.QueryDB, engine string) (*sql.Rows, error) {
	return q.QueryContext(ctx, `SELECT g.run_id FROM gateway_author_dispatches g JOIN runs r ON r.id=g.run_id
		WHERE g.settled_at IS NULL AND (g.capability='whippet.author.external')=($1='external')
		AND (g.task_id IS NOT NULL OR (g.submission_attempts<3 AND (g.submission_blocked_key IS NULL OR EXISTS(
            SELECT FROM workspace_gateway_configs cfg WHERE cfg.workspace_id=g.workspace_id AND cfg.key_version<>g.submission_blocked_key)))
            OR (NOT g.submit_started AND r.status<>'queued'))
        AND (g.retry_after IS NULL OR g.retry_after<=now() OR g.remote_cancelling
		  OR (NOT g.submit_started AND r.status IN ('cancelling','cancelled','failed','timed_out','interrupted')))
		AND (g.task_id IS NULL OR g.worker_result IS NOT NULL
		  OR r.status IN ('queued','cancelling','cancelled','failed','timed_out','interrupted')
		  OR NOT EXISTS(SELECT FROM workspaces w LEFT JOIN platform_users u ON u.id=g.actor_id
		    LEFT JOIN workspace_memberships m ON m.workspace_id=w.id AND m.user_id=u.id
		    LEFT JOIN agent_tokens t ON t.id=g.actor_token_id AND t.workspace_id=w.id AND t.revoked_at IS NULL
		    WHERE w.id=g.workspace_id AND w.archive_status='active'
		    AND (t.id IS NOT NULL OR u.site_role IN ('superadmin','site_admin') OR m.role='workspace_admin' OR (r.test_id IS NOT NULL AND m.role='qa'))))
		ORDER BY g.checked_at,g.run_id LIMIT 8`, engine)
}

func userActorPermission(ctx context.Context, q core.QueryDB, actor, workspace string, bound bool) (core.SiteRole, access.MemberRole, bool, error) {
	var site core.SiteRole
	var member access.MemberRole
	var workspaceAvailable bool
	err := q.QueryRowContext(ctx, `SELECT u.site_role,COALESCE(m.role,'none'),`+actorWorkspaceAvailable+`
		FROM platform_users u JOIN workspaces w ON w.id=$2
		LEFT JOIN workspace_memberships m ON m.user_id=u.id AND m.workspace_id=w.id
		WHERE u.id=$1`, actor, workspace, bound).Scan(&site, &member, &workspaceAvailable)
	return site, member, workspaceAvailable, err
}

func tokenActorAllowed(ctx context.Context, q core.QueryDB, token, workspace string, bound bool) (bool, error) {
	var allowed bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM agent_tokens t JOIN workspaces w ON w.id=t.workspace_id
			WHERE t.id=$1 AND w.id=$2 AND t.revoked_at IS NULL AND `+actorWorkspaceAvailable+`)`, token, workspace, bound).Scan(&allowed)
	return allowed, err
}

func dispatchScopeMatches(ctx context.Context, q core.QueryDB, workspace, remoteWorkspace, project string) (bool, error) {
	var matched bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM workspace_gateway_configs
		WHERE workspace_id=$1 AND corgi_workspace_id=$2 AND corgi_project_id=$3)`, workspace, remoteWorkspace, project).Scan(&matched)
	return matched, err
}

const gatewayDispatchSelect = `SELECT g.run_id,g.workspace_id,g.corgi_workspace_id,g.corgi_project_id,
	COALESCE(g.actor_id,'whippet-mcp:'||g.actor_token_id::text),CASE WHEN g.capability='whippet.author.external' THEN 'external' ELSE 'builtin' END,r.kind,g.actor_token_id,r.test_id,r.manager_id,r.attempt_id,
	g.task_id,g.gateway_attempt_id,g.node_id,g.lease_version,r.status,COALESCE(g.rejected_capability,''),g.submit_started,g.remote_cancelling,
	g.worker_result,g.submission,g.target_type,g.target_id,COALESCE(g.assigned_agent_id,''),COALESCE(g.assignment_model_id,''),
	COALESCE(g.author_snapshot->>'sourceSha256',''),g.retry_after
	FROM gateway_author_dispatches g JOIN runs r ON r.id=g.run_id AND r.workspace_id=g.workspace_id`

func scanGatewayDispatch(row core.Scanner) (Dispatch, error) {
	var d Dispatch
	err := row.Scan(&d.RunID, &d.workspace, &d.CorgiWorkspaceID, &d.CorgiProjectID, &d.ActorID, &d.engine, &d.kind,
		&d.actorToken, &d.test, &d.manager, &d.HostAttempt, &d.TaskID, &d.attempt, &d.node, &d.version, &d.status,
		&d.rejectedCapability, &d.started, &d.remoteCancelling, &d.result, &d.submission, &d.Target.Type, &d.Target.ID,
		&d.AssignedAgent, &d.ModelID, &d.authorSource, &d.retryAfter)
	return d, core.DBError(err)
}

const actorWorkspaceAvailable = "(w.archive_status='active' OR (w.archive_status='archiving' AND w.archive_mode='drain' AND $3))"

func gatewayResultArtifactsExist(ctx context.Context, q core.QueryDB, run string, attempt *string, kind string) (bool, error) {
	query := `SELECT EXISTS(SELECT FROM artifacts WHERE run_id=$1 AND attempt_id=$2 AND name='author.json')`
	if kind == "validation" {
		query = `SELECT count(*)=2 FROM artifacts WHERE run_id=$1 AND attempt_id=$2 AND name IN ('report.html','results.json')`
	}
	var saved bool
	err := q.QueryRowContext(ctx, query, run, attempt).Scan(&saved)
	return saved, err
}

// The cancellation trigger also marks remote cancellations. Capture the
// trusted lease cause before that transition, never over a local stop.
func recordExpiry(ctx context.Context, q core.Execer, id string) error {
	_, err := q.ExecContext(ctx, `UPDATE runs SET cancellation_reason='lease_expired'
 WHERE id=$1 AND NOT cancel_requested AND cancellation_reason IS NULL
 AND status IN ('queued','dispatched','running','collecting')`, id)
	return err
}
