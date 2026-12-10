package corgi

import (
	"context"

	"github.com/whippet/whippet/services/server/internal/core"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func planPrincipal(ctx context.Context, q core.QueryDB, plan, workspace string) (string, error) {
	var actor string
	err := q.QueryRowContext(ctx, `SELECT COALESCE(p.gateway_actor_id,'')
			FROM plans p JOIN tests t ON t.id=p.test_id WHERE p.id=$1 AND t.workspace_id=$2`, plan, workspace).Scan(&actor)
	return actor, err
}

func authorPrincipal(ctx context.Context, q core.QueryDB, run, workspace string) (string, string, error) {
	var actor, token string
	err := q.QueryRowContext(ctx, `SELECT COALESCE(g.actor_id,''),COALESCE(g.actor_token_id::text,'')
			FROM runs r JOIN gateway_author_dispatches g ON g.run_id=r.id
			WHERE r.id=$1 AND r.workspace_id=$2 AND g.workspace_id=r.workspace_id`, run, workspace).Scan(&actor, &token)
	return actor, token, err
}

func insertDispatch(ctx context.Context, q core.Execer, run, workspace, project, remoteWorkspace, targetType, target, actor, token, submission, capability string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO gateway_author_dispatches
		(run_id,workspace_id,project_id,corgi_workspace_id,corgi_project_id,target_type,target_id,actor_id,actor_token_id,submission,capability)
		VALUES($1,$2,$3,$4,$3,$5,$6,NULLIF($7,''),NULLIF($8,'')::uuid,$9,$10)`, run, workspace, project, remoteWorkspace, targetType, target, actor, token, submission, capability)
	return err
}

func clearRouteHealth(ctx context.Context, q core.Execer, workspace string, clearExpires bool) error {
	_, err := q.ExecContext(ctx, `UPDATE workspace_gateway_configs SET last_health_error_code=NULL,last_health_checked_at=now(),
			key_expires_at=CASE WHEN $2 THEN NULL ELSE key_expires_at END WHERE workspace_id=$1`, workspace, clearExpires)
	return err
}

func clearBrowserRetries(ctx context.Context, q core.Execer, workspace string) error {
	_, err := q.ExecContext(ctx, `UPDATE gateway_browser_reservations g SET retry_after=NULL FROM agent_browser_leases l
					WHERE l.session_id=g.session_id AND l.workspace_id=$1 AND g.settled_at IS NULL AND g.retry_after IS NOT NULL`, workspace)
	return err
}

func clearDispatchRetries(ctx context.Context, q core.Execer, workspace string) error {
	_, err := q.ExecContext(ctx, `UPDATE gateway_author_dispatches SET retry_after=NULL
					WHERE workspace_id=$1 AND settled_at IS NULL AND retry_after IS NOT NULL`, workspace)
	return err
}

func hasPendingCorgiWork(ctx context.Context, q core.QueryDB, workspace string) (bool, error) {
	var active bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM gateway_author_dispatches WHERE workspace_id=$1 AND settled_at IS NULL)
			OR EXISTS(SELECT FROM gateway_browser_reservations b JOIN agent_browser_leases l USING(session_id) WHERE l.workspace_id=$1 AND b.settled_at IS NULL)`, workspace).Scan(&active)
	return active, err
}

func lockRouteWorkspace(ctx context.Context, q core.QueryDB, workspace string) (workspacedomain.ArchiveStatus, error) {
	var archive workspacedomain.ArchiveStatus
	err := q.QueryRowContext(ctx, `SELECT archive_status FROM workspaces WHERE id=$1 FOR NO KEY UPDATE`, workspace).Scan(&archive)
	return archive, err
}

func ReadRoute(ctx context.Context, q core.QueryDB, workspace string) (Route, error) {
	var route Route
	var author, external, browser GatewayWorkspaceTarget
	err := q.QueryRowContext(ctx, `SELECT COALESCE(c.corgi_workspace_id,''),COALESCE(c.corgi_project_id,''),
		COALESCE(c.key_version,0),c.key_expires_at,c.last_health_error_code,c.last_health_checked_at,
		COALESCE(c.author_target_type,''),COALESCE(c.author_target_id,''),
		COALESCE(c.external_target_type,''),COALESCE(c.external_target_id,''),
		COALESCE(c.browser_target_type,''),COALESCE(c.browser_target_id,'')
		FROM workspaces w LEFT JOIN workspace_gateway_configs c ON c.workspace_id=w.id WHERE w.id=$1`, workspace).
		Scan(&route.CorgiWorkspaceID, &route.CorgiProjectID, &route.KeyVersion, &route.KeyExpiresAt,
			&route.LastHealthErrorCode, &route.LastHealthCheckedAt, &author.Type, &author.ID, &external.Type, &external.ID,
			&browser.Type, &browser.ID)
	route.KeyConfigured = route.KeyVersion > 0
	route.AuthorTarget, route.ExternalTarget, route.BrowserTarget = author.optional(), external.optional(), browser.optional()
	return route, core.DBError(err)
}
