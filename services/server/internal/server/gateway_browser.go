package server

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"

	"github.com/whippet/whippet/services/server/internal/agentgateway"
)

type gatewayBrowser struct {
	session, token, workspace, project, node string
	state                                    string
	started, reclaimed                       bool
	lease                                    *string
	version                                  *int64
	expires                                  *time.Time
}

const gatewayBrowserSelect = `SELECT l.session_id,l.token_id,l.workspace_id,g.project_id,g.node_id,
	l.state,g.acquire_started,l.reclaimed,g.lease_id,g.lease_version,g.expires_at
	FROM gateway_browser_reservations g JOIN agent_browser_leases l USING(session_id)`

func scanGatewayBrowser(row scanner) (gatewayBrowser, error) {
	var b gatewayBrowser
	err := row.Scan(&b.session, &b.token, &b.workspace, &b.project, &b.node, &b.state, &b.started, &b.reclaimed, &b.lease, &b.version, &b.expires)
	return b, dbError(err)
}

func (b gatewayBrowser) user() string { return "whippet-mcp:" + b.token }

func (b gatewayBrowser) owns(l agentgateway.ResourceLease) bool {
	return agentgateway.ValidID(l.ID) && l.ProjectID == b.project && l.WorkspaceID == b.workspace &&
		l.UserID == b.user() && l.NodeID == b.node && l.Version > 0 &&
		(b.lease == nil || l.ID == *b.lease && l.Version == *b.version)
}

func (p *Postgres) saveGatewayBrowser(ctx context.Context, tx *sql.Tx, lease BrowserLease) error {
	// A task-bound external browser uses the seat of its author attempt.
	// Pre-cutover external attempts retain their original local reservation.
	if lease.AuthorRunID != nil {
		return nil
	}
	var mode string
	if err := tx.QueryRowContext(ctx, `SELECT gateway_mode FROM workspaces WHERE id=$1`, lease.WorkspaceID).Scan(&mode); err != nil {
		return err
	}
	if mode == "legacy" {
		return nil
	}
	g := p.gateway
	if g == nil {
		return errGatewayUnavailable
	}
	if lease.ManagerID != g.config.ManagerID {
		return nil // This Manager has a separate physical pool.
	}
	if mode == "draining" {
		return errGatewayDraining
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO gateway_browser_reservations(session_id,project_id,node_id) VALUES($1,$2,$3)`,
		lease.SessionID, g.config.ProjectID, g.config.NodeID)
	return err
}

func gatewayBrowserReady(ctx context.Context, q queryDB, session string) (bool, error) {
	var allowed bool
	err := q.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT FROM gateway_browser_reservations
		WHERE session_id=$1 AND (lease_id IS NULL OR expires_at<=now() OR settled_at IS NOT NULL))`, session).Scan(&allowed)
	return allowed, err
}

func (p *Postgres) runGatewayBrowsers(ctx context.Context, engine *Engine, log *slog.Logger) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for ctx.Err() == nil {
		if err := p.reconcileGatewayBrowsers(ctx, engine); err != nil && ctx.Err() == nil {
			log.Warn("Agent Gateway browser reconciliation pending", "error", err)
		}
		select {
		case <-ctx.Done():
		case <-tick.C:
		}
	}
}

func (p *Postgres) reconcileGatewayBrowsers(ctx context.Context, engine *Engine) error {
	rows, err := p.DB.QueryContext(ctx, gatewayBrowserSelect+` WHERE g.settled_at IS NULL AND (
		l.reclaimed OR l.state='opening' OR (l.state='ready' AND g.expires_at<=now()+interval '10 seconds'))
		ORDER BY g.checked_at,g.session_id LIMIT 8`)
	if err != nil {
		return err
	}
	var pending []gatewayBrowser
	for rows.Next() {
		b, err := scanGatewayBrowser(rows)
		if err != nil {
			rows.Close()
			return err
		}
		pending = append(pending, b)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	var errs error
	for _, b := range pending {
		callCtx, cancel := gatewayCallContext(ctx)
		errs = errors.Join(errs, p.reconcileGatewayBrowser(callCtx, engine, b))
		cancel()
	}
	return errs
}

func (p *Postgres) reconcileGatewayBrowser(ctx context.Context, engine *Engine, b gatewayBrowser) error {
	g := p.gateway
	if b.project != g.config.ProjectID || b.node != g.config.NodeID {
		return errGatewayUnavailable
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE gateway_browser_reservations SET checked_at=now() WHERE session_id=$1`, b.session); err != nil {
		return err
	}
	if b.lease == nil {
		if b.reclaimed && !b.started {
			return p.settleGatewayBrowser(ctx, b.session)
		}
		conn := p.nodeConnection(g.config.ManagerID)
		if !b.reclaimed && (!conn.GatewayAuthor || !conn.online(time.Now())) {
			return nil
		}
		if !b.started {
			if _, err := p.DB.ExecContext(ctx, `UPDATE gateway_browser_reservations SET acquire_started=true WHERE session_id=$1`, b.session); err != nil {
				return err
			}
		}
		out, err := g.project.AcquireResource(ctx, b.user(), b.workspace, b.node, b.session)
		if err != nil {
			if gatewayAPICode(err, "capacity_exhausted") || !b.started && (gatewayAPICode(err, "not_found") || gatewayAPICode(err, "policy_denied")) {
				// Acquire never launched the browser. A fresh user request can
				// try capacity again once this request's tombstone is settled.
				if _, err = p.DB.ExecContext(ctx, `UPDATE agent_browser_leases SET state='closed',reclaimed=true
					WHERE session_id=$1 AND state='opening'`, b.session); err != nil {
					return err
				}
				return p.settleGatewayBrowser(ctx, b.session)
			}
			return err
		}
		if !b.owns(out) {
			return ErrNotFound
		}
		if _, err = p.DB.ExecContext(ctx, `UPDATE gateway_browser_reservations SET lease_id=$2,lease_version=$3,expires_at=$4
			WHERE session_id=$1 AND lease_id IS NULL`, b.session, out.ID, out.Version, out.ExpiresAt); err != nil {
			return err
		}
		b.lease, b.version, b.expires = &out.ID, &out.Version, &out.ExpiresAt
		if out.Status != "active" && !b.reclaimed {
			return p.stopGatewayBrowser(ctx, b.session)
		}
	}
	if b.reclaimed {
		out, err := g.project.ReleaseResource(ctx, b.user(), *b.lease, *b.version)
		if err != nil {
			return err
		}
		if !b.owns(out) || out.Status != "released" {
			return ErrNotFound
		}
		return p.settleGatewayBrowser(ctx, b.session)
	}
	if b.expires.Before(time.Now().Add(10 * time.Second)) {
		if err := p.renewGatewayBrowser(ctx, b); err != nil {
			return err
		}
	}
	if b.state == "opening" && engine != nil {
		lease, err := p.BrowserLeaseBySession(ctx, b.session)
		if err != nil {
			return err
		}
		return engine.SendBrowserOpen(ctx, lease)
	}
	return nil
}

func (p *Postgres) settleGatewayBrowser(ctx context.Context, session string) error {
	_, err := p.DB.ExecContext(ctx, `UPDATE gateway_browser_reservations g SET settled_at=now()
		FROM agent_browser_leases l WHERE l.session_id=g.session_id AND l.reclaimed AND l.session_id=$1 AND g.settled_at IS NULL`, session)
	return err
}

func (p *Postgres) stopGatewayBrowser(ctx context.Context, session string) error {
	_, err := p.DB.ExecContext(ctx, `UPDATE agent_browser_leases SET state='closing' WHERE session_id=$1 AND NOT reclaimed AND state IN ('ready','opening')`, session)
	return err
}

func (p *Postgres) renewGatewayBrowser(ctx context.Context, b gatewayBrowser) error {
	g := p.gateway
	if g == nil || b.project != g.config.ProjectID || b.node != g.config.NodeID || b.lease == nil || b.reclaimed {
		return errGatewayUnavailable
	}
	callCtx, cancel := gatewayCallContext(ctx)
	defer cancel()
	out, err := g.project.RenewResource(callCtx, b.user(), *b.lease, *b.version)
	if err != nil {
		if gatewayAPICode(err, "stale_lease") || gatewayAPICode(err, "not_found") || gatewayAPICode(err, "policy_denied") || b.expires.Before(time.Now()) {
			return errors.Join(err, p.stopGatewayBrowser(ctx, b.session))
		}
		return err
	}
	if !b.owns(out) || out.Status != "active" || !out.ExpiresAt.After(time.Now()) {
		return errors.Join(ErrConflict, p.stopGatewayBrowser(ctx, b.session))
	}
	_, err = p.DB.ExecContext(ctx, `UPDATE gateway_browser_reservations SET expires_at=GREATEST(expires_at,$2)
		WHERE session_id=$1 AND settled_at IS NULL`, b.session, out.ExpiresAt)
	return err
}

func (p *Postgres) gatewayBrowserAction(ctx context.Context, lease BrowserLease) error {
	b, err := scanGatewayBrowser(p.DB.QueryRowContext(ctx, gatewayBrowserSelect+` WHERE l.session_id=$1 AND l.workspace_id=$2 AND l.token_id=$3`,
		lease.SessionID, lease.WorkspaceID, lease.TokenID))
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return p.renewGatewayBrowser(ctx, b)
}
