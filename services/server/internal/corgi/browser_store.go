package corgi

import (
	"context"
	"database/sql"
	"github.com/whippet/whippet/services/server/internal/core"
	"time"
)

func insertBrowserReservation(ctx context.Context, q core.Execer, session, project, node, workspace string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO gateway_browser_reservations(session_id,project_id,node_id,corgi_workspace_id,corgi_project_id)
		VALUES($1,$2,$3,$4,$2)`, session, project, node, workspace)
	return err
}

func BrowserReady(ctx context.Context, q core.QueryDB, session string) (bool, error) {
	var v bool
	err := q.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT FROM gateway_browser_reservations
		WHERE session_id=$1 AND (lease_id IS NULL OR expires_at<=now() OR settled_at IS NOT NULL))`, session).Scan(&v)
	return v, err
}

func pendingBrowserRows(ctx context.Context, q core.QueryDB) (*sql.Rows, error) {
	return q.QueryContext(ctx, gatewayBrowserSelect+` WHERE g.settled_at IS NULL
		AND (g.retry_after IS NULL OR g.retry_after<=now() OR (l.state IN ('opening','ready') AND g.expires_at<=now())) AND (
		l.reclaimed OR l.state='opening' OR (l.state='ready' AND g.expires_at<=now()+interval '10 seconds'))
		ORDER BY g.checked_at,g.session_id LIMIT 8`)
}

func touchBrowserReservation(ctx context.Context, q core.Execer, session string) error {
	_, err := q.ExecContext(ctx, `UPDATE gateway_browser_reservations SET checked_at=now()
		WHERE session_id=$1 AND retry_after IS NULL`, session)
	return err
}

func markBrowserAcquireStarted(ctx context.Context, q core.Execer, session string) error {
	_, err := q.ExecContext(ctx, `UPDATE gateway_browser_reservations SET acquire_started=true WHERE session_id=$1`, session)
	return err
}

func reclaimUnopenedBrowser(ctx context.Context, q core.Execer, session string) error {
	_, err := q.ExecContext(ctx, `UPDATE agent_browser_leases SET state='closed',reclaimed=true
					WHERE session_id=$1 AND state='opening'`, session)
	return err
}

func writeBrowserLease(ctx context.Context, q core.Execer, session, lease string, version int64, expires time.Time) error {
	_, err := q.ExecContext(ctx, `UPDATE gateway_browser_reservations SET lease_id=$2,lease_version=$3,expires_at=$4,retry_after=NULL,checked_at=now()
			WHERE session_id=$1 AND lease_id IS NULL`, session, lease, version, expires)
	return err
}

func settleGatewayBrowser(ctx context.Context, q core.Execer, session string) error {
	_, err := q.ExecContext(ctx, `UPDATE gateway_browser_reservations g SET settled_at=now(),retry_after=NULL
		FROM agent_browser_leases l WHERE l.session_id=g.session_id AND l.reclaimed AND l.session_id=$1 AND g.settled_at IS NULL`, session)
	return err
}

func stopGatewayBrowser(ctx context.Context, q core.Execer, session string) error {
	_, err := q.ExecContext(ctx, `UPDATE agent_browser_leases SET state='closing' WHERE session_id=$1 AND NOT reclaimed AND state IN ('ready','opening')`, session)
	return err
}

func extendBrowserLease(ctx context.Context, q core.Execer, session string, expires time.Time) error {
	_, err := q.ExecContext(ctx, `UPDATE gateway_browser_reservations SET expires_at=GREATEST(expires_at,$2),retry_after=NULL,checked_at=now()
		WHERE session_id=$1 AND settled_at IS NULL`, session, expires)
	return err
}

func readBrowserReservation(ctx context.Context, q core.QueryDB, session, workspace, token string) (gatewayBrowser, error) {
	return scanGatewayBrowser(q.QueryRowContext(ctx, gatewayBrowserSelect+` WHERE l.session_id=$1 AND l.workspace_id=$2 AND l.token_id=$3`, session, workspace, token))
}

const gatewayBrowserSelect = `SELECT l.session_id,l.token_id,l.workspace_id,g.corgi_workspace_id,g.corgi_project_id,g.node_id,
	l.state,g.acquire_started,l.reclaimed,g.lease_id,g.lease_version,g.expires_at,g.retry_after
	FROM gateway_browser_reservations g JOIN agent_browser_leases l USING(session_id)`

func scanGatewayBrowser(row core.Scanner) (gatewayBrowser, error) {
	var b gatewayBrowser
	err := row.Scan(&b.session, &b.token, &b.workspace, &b.corgiWorkspace, &b.corgiProject, &b.node, &b.state, &b.started, &b.reclaimed, &b.lease, &b.version, &b.expires, &b.retryAfter)
	return b, core.DBError(err)
}
