package corgi

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"

	"github.com/whippet/whippet/services/server/internal/agentgateway"
	"github.com/whippet/whippet/services/server/internal/core"
)

type gatewayBrowser struct {
	session, token, workspace, corgiWorkspace, corgiProject, node string
	state                                                         string
	started, reclaimed                                            bool
	lease                                                         *string
	version                                                       *int64
	expires, retryAfter                                           *time.Time
}

func (b gatewayBrowser) user() string { return "whippet-mcp:" + b.token }

func (b gatewayBrowser) owns(l agentgateway.ResourceLease) bool {
	return agentgateway.ValidID(l.ID) && l.ProjectID == b.corgiProject && l.WorkspaceID == b.corgiWorkspace &&
		l.UserID == b.user() && l.NodeID == b.node && l.Version > 0 &&
		(b.lease == nil || l.ID == *b.lease && l.Version == *b.version)
}

func (p *Service) ReserveBrowser(ctx context.Context, tx *sql.Tx, session, workspace, manager string, authorRun *string) error {
	// A task-bound external browser uses the seat of its author attempt.
	if authorRun != nil {
		return nil
	}
	g := p.gateway
	if g == nil {
		return ErrUnavailable
	}
	if manager != g.config.ManagerID {
		return ErrUnavailable
	}
	config, err := readWorkspaceConfig(ctx, tx, workspace, nil)
	if errors.Is(err, core.ErrNotFound) {
		return ErrUnavailable
	}
	if err != nil {
		return err
	}
	if config.BrowserTarget == nil {
		return ErrUnavailable
	}
	err = insertBrowserReservation(ctx, tx, session, config.CorgiProjectID, g.config.NodeID, config.CorgiWorkspaceID)
	return err
}

func (p *Service) RunBrowsers(ctx context.Context, runtime Runtime, log *slog.Logger) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for ctx.Err() == nil {
		if err := p.reconcileGatewayBrowsers(ctx, runtime); err != nil && ctx.Err() == nil {
			log.Warn("Agent Gateway browser reconciliation pending", "error", err)
		}
		select {
		case <-ctx.Done():
		case <-tick.C:
		}
	}
}

func (p *Service) reconcileGatewayBrowsers(ctx context.Context, runtime Runtime) error {
	rows, err := pendingBrowserRows(ctx, p.db)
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
		callCtx, cancel := CallContext(ctx)
		errs = errors.Join(errs, p.reconcileGatewayBrowser(callCtx, runtime, b))
		cancel()
	}
	return errs
}

func (p *Service) reconcileGatewayBrowser(ctx context.Context, runtime Runtime, b gatewayBrowser) error {
	g := p.gateway
	if g == nil || b.node != g.config.NodeID {
		return ErrUnavailable
	}
	if b.retryAfter != nil && b.retryAfter.After(time.Now()) {
		if !b.reclaimed && b.expires != nil && !b.expires.After(time.Now()) {
			return p.browser.StopOpeningOrReady(ctx, p.db, b.session)
		}
		return nil
	}
	if b.reclaimed && !b.started {
		return settleGatewayBrowser(ctx, p.db, b.session)
	}
	if err := touchBrowserReservation(ctx, p.db, b.session); err != nil {
		return err
	}
	client, config, err := g.workspaceClient(ctx, p.db, b.workspace, b.corgiWorkspace, b.corgiProject)
	if err != nil {
		return err
	}
	if g.consumerBlocked(config, b.lease == nil && !b.started) {
		if b.expires != nil && b.expires.Before(time.Now()) && !b.reclaimed {
			return p.browser.StopOpeningOrReady(ctx, p.db, b.session)
		}
		return nil
	}
	if b.lease == nil {
		conn := p.nodes.Connection(g.config.ManagerID)
		if !b.reclaimed && (!conn.GatewayAuthor || !conn.Online(time.Now())) {
			return nil
		}
		if !b.started {
			if err := markBrowserAcquireStarted(ctx, p.db, b.session); err != nil {
				return err
			}
		}
		out, err := client.AcquireResource(ctx, b.user(), b.node, b.session)
		if err != nil {
			if gatewayAPICode(err, "capacity_exhausted") || !b.started && (gatewayAPICode(err, "not_found") || gatewayAPICode(err, "policy_denied")) {
				// Acquire never launched the browser. A fresh user request can
				// try capacity again once this request's tombstone is settled.
				if err = p.browser.ReclaimUnopened(ctx, p.db, b.session); err != nil {
					return err
				}
				return settleGatewayBrowser(ctx, p.db, b.session)
			}
			return errors.Join(err, p.deferGatewayBrowser(ctx, b, config, classifyGatewayConsumerFailure(err)))
		}
		if !b.owns(out) {
			return core.ErrNotFound
		}
		if err = writeBrowserLease(ctx, p.db, b.session, out.ID, out.Version, out.ExpiresAt); err != nil {
			return err
		}
		if err = p.gatewayConsumerSucceeded(ctx, config, true); err != nil {
			return err
		}
		b.lease, b.version, b.expires, b.retryAfter = &out.ID, &out.Version, &out.ExpiresAt, nil
		if out.Status != "active" && !b.reclaimed {
			return p.browser.StopOpeningOrReady(ctx, p.db, b.session)
		}
	}
	if b.reclaimed {
		out, err := client.ReleaseResource(ctx, b.user(), *b.lease, *b.version)
		if err != nil {
			return errors.Join(err, p.deferGatewayBrowser(ctx, b, config, classifyGatewayConsumerFailure(err)))
		}
		if !b.owns(out) || out.Status != "released" {
			return core.ErrNotFound
		}
		return settleGatewayBrowser(ctx, p.db, b.session)
	}
	if b.expires.Before(time.Now().Add(10 * time.Second)) {
		if err := p.renewGatewayBrowser(ctx, b); err != nil {
			return err
		}
	}
	if b.state == "opening" && runtime.OpenBrowser != nil {
		return runtime.OpenBrowser(ctx, b.session)
	}
	return nil
}

func (p *Service) renewGatewayBrowser(ctx context.Context, b gatewayBrowser) error {
	g := p.gateway
	if g == nil || b.node != g.config.NodeID || b.lease == nil || b.reclaimed {
		return ErrUnavailable
	}
	callCtx, cancel := CallContext(ctx)
	defer cancel()
	client, config, err := g.workspaceClient(callCtx, p.db, b.workspace, b.corgiWorkspace, b.corgiProject)
	if err != nil {
		return err
	}
	if g.consumerBlocked(config, false) || b.retryAfter != nil && b.retryAfter.After(time.Now()) {
		if b.expires.Before(time.Now()) {
			return errors.Join(ErrUnavailable, p.browser.StopOpeningOrReady(ctx, p.db, b.session))
		}
		return ErrUnavailable
	}
	out, err := client.RenewResource(callCtx, b.user(), *b.lease, *b.version)
	if err != nil {
		writeErr := p.deferGatewayBrowser(callCtx, b, config, classifyGatewayConsumerFailure(err))
		if gatewayAPICode(err, "stale_lease") || gatewayAPICode(err, "not_found") || gatewayAPICode(err, "policy_denied") || b.expires.Before(time.Now()) {
			return errors.Join(err, writeErr, p.browser.StopOpeningOrReady(ctx, p.db, b.session))
		}
		return errors.Join(err, writeErr)
	}
	if !b.owns(out) || out.Status != "active" || !out.ExpiresAt.After(time.Now()) {
		return errors.Join(core.ErrConflict, p.browser.StopOpeningOrReady(ctx, p.db, b.session))
	}
	err = extendBrowserLease(ctx, p.db, b.session, out.ExpiresAt)
	return errors.Join(err, p.gatewayConsumerSucceeded(ctx, config, false))
}

func (p *Service) RenewBrowser(ctx context.Context, session, workspace, token string) error {
	b, err := readBrowserReservation(ctx, p.db, session, workspace, token)
	if errors.Is(err, core.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return p.renewGatewayBrowser(ctx, b)
}
