package corgi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/whippet/whippet/services/server/internal/agentgateway"
	"github.com/whippet/whippet/services/server/internal/core"
)

type gatewayWorkspaceBackoff struct {
	keyVersion int
	code       string
	until      time.Time
}

func (g *gatewayIntegration) workspaceClient(ctx context.Context, q core.QueryDB, workspace, corgiWorkspace, corgiProject string) (*agentgateway.Client, GatewayWorkspaceConfig, error) {
	client, config, err := g.clients.client(ctx, q, workspace)
	if errors.Is(err, core.ErrNotFound) {
		return nil, config, ErrUnavailable
	}
	if err == nil && (config.CorgiWorkspaceID != corgiWorkspace || config.CorgiProjectID != corgiProject) {
		return nil, config, core.ErrNotFound
	}
	return client, config, err
}

func (g *gatewayIntegration) consumerBlocked(config GatewayWorkspaceConfig, submitting bool) bool {
	g.backoffMu.Lock()
	defer g.backoffMu.Unlock()
	hold := g.backoffs[config.WorkspaceID]
	if hold.keyVersion == config.KeyVersion && (submitting || hold.code != "project_suspended") && time.Now().Before(hold.until) {
		return true
	}
	// The most recent authorization failure also survives a Server restart.
	code := core.StringValue(config.LastHealthErrorCode)
	return config.LastHealthCheckedAt != nil && time.Since(*config.LastHealthCheckedAt) < time.Minute &&
		(code == "credential_suspended" || code == "unauthenticated" || submitting && code == "project_suspended")
}

func (p *Service) recordGatewayConsumerHealth(ctx context.Context, config GatewayWorkspaceConfig, code string, delay time.Duration) error {
	g := p.gateway
	g.backoffMu.Lock()
	prior := g.backoffs[config.WorkspaceID]
	if prior.keyVersion <= config.KeyVersion && code != "" {
		next := gatewayWorkspaceBackoff{keyVersion: config.KeyVersion, code: code, until: time.Now().Add(delay)}
		if prior.keyVersion != next.keyVersion || prior.code != next.code || prior.until.Before(next.until) {
			g.backoffs[config.WorkspaceID] = next
		}
	}
	g.backoffMu.Unlock()
	if code == "unauthenticated" && (prior.keyVersion != config.KeyVersion || prior.code != code) {
		slog.Warn("Corgi Project Key rejected", "workspace", config.WorkspaceID, "keyVersion", config.KeyVersion)
	}
	return p.RecordGatewayWorkspaceHealth(ctx, config.WorkspaceID, config.KeyVersion, code)
}

func (p *Service) gatewayConsumerSucceeded(ctx context.Context, config GatewayWorkspaceConfig, submitted bool) error {
	code := core.StringValue(config.LastHealthErrorCode)
	if code == "" || code == "project_suspended" && !submitted || p.gateway.consumerBlocked(config, submitted) {
		return nil
	}
	return p.recordGatewayConsumerHealth(ctx, config, "", 0)
}

type gatewayConsumerFailure struct {
	code       string
	delay      time.Duration
	governance bool
	permanent  bool
}

func classifyGatewayConsumerFailure(err error) gatewayConsumerFailure {
	var fault *agentgateway.APIError
	if errors.As(err, &fault) {
		switch {
		case fault.IsCredentialSuspended():
			return gatewayConsumerFailure{code: "credential_suspended", delay: time.Minute, governance: true}
		case fault.IsAuthFailure():
			return gatewayConsumerFailure{code: "unauthenticated", delay: time.Minute, governance: true}
		case fault.IsProjectSuspended():
			return gatewayConsumerFailure{code: "project_suspended", delay: time.Minute, governance: true}
		case fault.Status == http.StatusForbidden && fault.Code != "policy_denied":
			return gatewayConsumerFailure{code: "unauthenticated", delay: time.Minute, governance: true}
		case fault.IsRateLimited():
			delay := fault.RetryAfter
			if delay == 0 {
				delay = 5 * time.Second
			}
			return gatewayConsumerFailure{code: "rate_limited", delay: delay, governance: true}
		case fault.Status == http.StatusBadRequest && fault.Code == "invalid_request",
			fault.Status == http.StatusForbidden && fault.Code == "policy_denied",
			fault.Status == http.StatusNotFound && fault.Code == "not_found":
			return gatewayConsumerFailure{code: fault.Code, permanent: true}
		}
	}
	return gatewayConsumerFailure{code: "gateway_unavailable"}
}

// Reconcile calls have a short network deadline. Persist their outcome even
// when that deadline expired, while matching the key used for the call.
func (p *Service) deferGatewayDispatch(ctx context.Context, d Dispatch, config GatewayWorkspaceConfig, failure gatewayConsumerFailure) error {
	writeCtx, cancel := CallContext(context.WithoutCancel(ctx))
	defer cancel()
	var err error
	if failure.governance {
		err = p.recordGatewayConsumerHealth(writeCtx, config, failure.code, failure.delay)
	}
	writeErr := writeDispatchBackoff(writeCtx, p.db, d.RunID, failure.code, failure.delay.Seconds(), config.KeyVersion, d.workspace)
	return errors.Join(err, writeErr)
}

func (p *Service) deferGatewayBrowser(ctx context.Context, b gatewayBrowser, config GatewayWorkspaceConfig, failure gatewayConsumerFailure) error {
	writeCtx, cancel := CallContext(context.WithoutCancel(ctx))
	defer cancel()
	var err error
	if failure.governance {
		err = p.recordGatewayConsumerHealth(writeCtx, config, failure.code, failure.delay)
	}
	writeErr := writeBrowserBackoff(writeCtx, p.db, b.session, b.workspace, failure.delay.Seconds(), config.KeyVersion)
	return errors.Join(err, writeErr)
}
