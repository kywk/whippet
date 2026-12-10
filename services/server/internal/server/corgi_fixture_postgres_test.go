//go:build integration

package server

import (
	"context"
	"database/sql"
	"log/slog"
	"time"

	"github.com/whippet/whippet/services/server/internal/agentgateway"
	"github.com/whippet/whippet/services/server/internal/corgi"
)

type gatewayRoute = corgi.Route
type gatewayRouteUpdate = corgi.RouteUpdate
type gatewayAuthorInput = corgi.AuthorDispatchInput

const gatewayBrowserVerifyCapability = corgi.BrowserVerifyCapability

type fixtureController struct{ *corgi.Controller }

func fixtureCorgiController(p *Postgres, external bool) fixtureController {
	return fixtureController{p.Corgi.Controller(external, corgi.Runtime{})}
}

func (c fixtureController) reconcile(ctx context.Context, run string) error {
	return c.Reconcile(ctx, run)
}

func (c fixtureController) bind(ctx context.Context, a agentgateway.Assignment) error {
	return c.Bind(ctx, a)
}

func (c fixtureController) runSession(ctx context.Context, log *slog.Logger, tick <-chan time.Time) error {
	return c.RunSession(ctx, log, tick)
}

func (c fixtureController) step(ctx context.Context) error { return c.Step(ctx) }

type fixtureDispatch struct {
	corgi.Dispatch
	run, corgiWorkspace, corgiProject, actor string
	assignedAgent, modelID                   string
	target                                   agentgateway.Target
	task, hostAttempt                        *string
}

func dispatchFixture(d corgi.Dispatch, err error) (fixtureDispatch, error) {
	return fixtureDispatch{
		Dispatch: d, run: d.RunID, corgiWorkspace: d.CorgiWorkspaceID, corgiProject: d.CorgiProjectID,
		actor: d.ActorID, assignedAgent: d.AssignedAgent, modelID: d.ModelID, target: d.Target,
		task: d.TaskID, hostAttempt: d.HostAttempt,
	}, err
}

func (d fixtureDispatch) capability() string { return d.Capability() }

func readFixtureDispatch(ctx context.Context, db *sql.DB, run string, active bool) (fixtureDispatch, error) {
	return dispatchFixture(corgi.ReadDispatch(ctx, db, run, active))
}

func queuedFixtureDispatch(ctx context.Context, db *sql.DB) (fixtureDispatch, error) {
	return dispatchFixture(corgi.NextManagedDispatch(ctx, db))
}

func attemptFixtureDispatch(ctx context.Context, db *sql.DB, attempt string) (fixtureDispatch, error) {
	return dispatchFixture(corgi.DispatchByAttempt(ctx, db, attempt))
}

func (p *Postgres) settleGatewayDispatch(ctx context.Context, d fixtureDispatch, status string) error {
	return p.Corgi.SettleDispatch(ctx, d.Dispatch, status)
}

func (p *Postgres) finishGatewayDispatch(ctx context.Context, d fixtureDispatch, status string) error {
	return p.Corgi.FinishDispatch(ctx, d.Dispatch, status)
}

func (p *Postgres) changeGatewayRoute(ctx context.Context, actor platformActor, workspace string, update gatewayRouteUpdate) (gatewayRoute, error) {
	return p.ChangeCorgiRoute(ctx, actor.identity(), workspace, update)
}

func (p *Postgres) GatewayWorkspaceConfig(ctx context.Context, workspace string) (GatewayWorkspaceConfig, error) {
	return p.Corgi.GatewayWorkspaceConfig(ctx, workspace)
}

func (p *Postgres) SaveGatewayWorkspaceConfig(ctx context.Context, workspace string, update GatewayWorkspaceConfigUpdate) (GatewayWorkspaceConfig, error) {
	return p.Corgi.SaveGatewayWorkspaceConfig(ctx, workspace, update)
}

func (p *Postgres) RecordGatewayWorkspaceHealth(ctx context.Context, workspace string, keyVersion int, code string) error {
	return p.Corgi.RecordGatewayWorkspaceHealth(ctx, workspace, keyVersion, code)
}

func NewGatewayWorkspaceClientCache(p *Postgres, url string) *corgi.GatewayWorkspaceClientCache {
	return corgi.NewGatewayWorkspaceClientCache(p.Corgi, url)
}

type fixtureAdmission struct{ actor, token string }

func fixtureValidationAdmission(p *Postgres, ctx context.Context, tx *sql.Tx, workspace string, source validationSource) (*fixtureAdmission, error) {
	admission, err := p.gatewayValidationAdmission(ctx, tx, workspace, source)
	if err != nil || admission == nil {
		return nil, err
	}
	actor, token := admission.Principal()
	return &fixtureAdmission{actor: actor, token: token}, nil
}
