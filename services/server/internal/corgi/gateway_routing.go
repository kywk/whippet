package corgi

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/whippet/whippet/services/server/internal/access/audit"
	"github.com/whippet/whippet/services/server/internal/agentgateway"
	"github.com/whippet/whippet/services/server/internal/core"
)

const (
	AuthorCapability   = "whippet.author"
	ExternalCapability = "whippet.author.external"
)

var (
	ErrUnavailable = errors.New("agent gateway unavailable")
)

type AgentGatewayConfig struct {
	URL, NodeID, NodeToken, ManagerID   string
	ExternalNodeID, ExternalNodeToken   string
	ExternalProviderID, ExternalModelID string
	ModelIDs                            []string
}

type gatewayIntegration struct {
	clients  *GatewayWorkspaceClientCache
	node     *agentgateway.Node
	external *agentgateway.Node
	config   AgentGatewayConfig

	backoffMu       sync.Mutex
	backoffs        map[string]gatewayWorkspaceBackoff
	externalSession gatewayExternalSession
}

func (p *Service) Configure(c AgentGatewayConfig) error {
	if c.URL == "" && c.NodeID == "" && c.NodeToken == "" && c.ManagerID == "" &&
		c.ExternalNodeID == "" && c.ExternalNodeToken == "" && c.ExternalProviderID == "" && c.ExternalModelID == "" && len(c.ModelIDs) == 0 {
		return nil
	}
	if c.ManagerID == "" || len(c.ManagerID) > 128 || len(c.ModelIDs) == 0 {
		return ErrUnavailable
	}
	for _, id := range c.ModelIDs {
		if !agentgateway.ValidID(id) {
			return ErrUnavailable
		}
	}
	node, err := agentgateway.NewNode(c.URL, c.NodeID, c.NodeToken)
	if err != nil {
		return err
	}
	var external *agentgateway.Node
	if c.ExternalNodeID != "" || c.ExternalNodeToken != "" || c.ExternalProviderID != "" || c.ExternalModelID != "" {
		if c.ExternalNodeID == c.NodeID || c.ExternalNodeToken == c.NodeToken ||
			!agentgateway.ValidID(c.ExternalProviderID) || !agentgateway.ValidID(c.ExternalModelID) {
			return ErrUnavailable
		}
		external, err = agentgateway.NewNode(c.URL, c.ExternalNodeID, c.ExternalNodeToken)
		if err != nil {
			return err
		}
	}
	p.gateway = &gatewayIntegration{
		clients: NewGatewayWorkspaceClientCache(p, c.URL), node: node, external: external, config: c,
		backoffs:        make(map[string]gatewayWorkspaceBackoff),
		externalSession: gatewayExternalSession{changed: make(chan struct{}, 1)},
	}
	return nil
}

type Route struct {
	GatewayWorkspaceRouting
	KeyConfigured       bool       `json:"keyConfigured"`
	KeyVersion          int        `json:"keyVersion"`
	KeyExpiresAt        *time.Time `json:"keyExpiresAt"`
	LastHealthErrorCode *string    `json:"lastHealthErrorCode"`
	LastHealthCheckedAt *time.Time `json:"lastHealthCheckedAt"`
}

type RouteUpdate struct {
	CorgiWorkspaceID *string                    `json:"corgiWorkspaceId"`
	CorgiProjectID   *string                    `json:"corgiProjectId"`
	ProjectKey       *string                    `json:"projectKey"`
	KeyExpiresAt     *time.Time                 `json:"keyExpiresAt"`
	AuthorTarget     *GatewayWorkspaceTarget    `json:"authorTarget"`
	ExternalTarget   *GatewayWorkspaceTarget    `json:"externalTarget"`
	BrowserTarget    *GatewayWorkspaceTarget    `json:"browserTarget"`
	Fields           map[string]json.RawMessage `json:"-"`
}

func (p *Service) ChangeRoute(ctx context.Context, actor core.Actor, workspace string, args RouteUpdate) (Route, error) {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return Route{}, err
	}
	defer tx.Rollback()
	if err = p.roles.RequireSuperAdmin(ctx, tx, actor); err != nil {
		return Route{}, err
	}
	// Serialize cutover with dispatch admission and browser reservations.
	archive, err := lockRouteWorkspace(ctx, tx, workspace)
	if err != nil {
		return Route{}, core.DBError(err)
	}
	current, err := ReadRoute(ctx, tx, workspace)
	if err != nil {
		return current, err
	}
	next := current.GatewayWorkspaceRouting
	if args.CorgiWorkspaceID != nil {
		next.CorgiWorkspaceID = *args.CorgiWorkspaceID
	}
	if args.CorgiProjectID != nil {
		next.CorgiProjectID = *args.CorgiProjectID
	}
	if args.AuthorTarget != nil || args.Fields["authorTarget"] != nil {
		next.AuthorTarget = args.AuthorTarget
	}
	if args.ExternalTarget != nil || args.Fields["externalTarget"] != nil {
		next.ExternalTarget = args.ExternalTarget
	}
	if args.BrowserTarget != nil || args.Fields["browserTarget"] != nil {
		next.BrowserTarget = args.BrowserTarget
	}
	scopeChanged := current.CorgiWorkspaceID != next.CorgiWorkspaceID || current.CorgiProjectID != next.CorgiProjectID
	targetsChanged := !sameGatewayTarget(current.AuthorTarget, next.AuthorTarget) ||
		!sameGatewayTarget(current.ExternalTarget, next.ExternalTarget) || !sameGatewayTarget(current.BrowserTarget, next.BrowserTarget)
	configUpdate := scopeChanged || targetsChanged || args.ProjectKey != nil || args.KeyExpiresAt != nil || args.Fields["keyExpiresAt"] != nil
	if err := archive.WorkError(); err != nil {
		return current, err
	}
	if !p.Configured() {
		return current, ErrUnavailable
	}
	if scopeChanged && current.KeyConfigured {
		active, err := hasPendingCorgiWork(ctx, tx, workspace)
		if err != nil {
			return current, err
		}
		if active {
			return current, core.ErrConflict
		}
	}
	if !next.valid() || next.AuthorTarget == nil && next.ExternalTarget == nil && next.BrowserTarget == nil ||
		!current.KeyConfigured && args.ProjectKey == nil {
		return current, core.ErrInvalid
	}
	var projectKey string
	if args.ProjectKey != nil {
		projectKey = *args.ProjectKey
		if !validGatewayProjectKey(projectKey) ||
			subtle.ConstantTimeCompare([]byte(projectKey), []byte(p.gateway.config.NodeToken)) == 1 ||
			subtle.ConstantTimeCompare([]byte(projectKey), []byte(p.gateway.config.ExternalNodeToken)) == 1 {
			return current, core.ErrInvalid
		}
	} else {
		var key SealedProjectKey
		config, err := readWorkspaceConfig(ctx, tx, workspace, &key)
		if err != nil {
			return current, err
		}
		projectKey, err = key.Open(p.vault(), config)
		if err != nil {
			return current, err
		}
	}
	client, err := agentgateway.New(p.gateway.config.URL, projectKey)
	if err != nil {
		return current, ErrUnavailable
	}
	callCtx, cancel := CallContext(ctx)
	published, err := client.Targets(callCtx, actor.User.ID)
	cancel()
	if err != nil {
		return current, ErrUnavailable
	}
	for _, target := range []*GatewayWorkspaceTarget{next.AuthorTarget, next.ExternalTarget, next.BrowserTarget} {
		if target != nil && !gatewayTargetPublished(published, agentgateway.Target(*target)) {
			return current, core.ErrNotFound
		}
	}
	if configUpdate {
		saved, err := p.saveGatewayWorkspaceConfig(ctx, tx, workspace, GatewayWorkspaceConfigUpdate{
			Routing: &next, ProjectKey: args.ProjectKey, KeyExpiresAt: args.KeyExpiresAt,
		})
		if err != nil {
			return current, err
		}
		if saved.KeyVersion != current.KeyVersion {
			// A retry scheduled with the previous key must not delay the new one.
			if err = clearDispatchRetries(ctx, tx, workspace); err != nil {
				return current, err
			}
			if err = clearBrowserRetries(ctx, tx, workspace); err != nil {
				return current, err
			}
		}
	}
	if err = clearRouteHealth(ctx, tx, workspace, args.Fields["keyExpiresAt"] != nil && args.KeyExpiresAt == nil); err != nil {
		return current, err
	}
	if configUpdate {
		entry := audit.ForActor(actor, "set_gateway_routing", "workspace", workspace, &workspace)
		if err = p.audits.Append(ctx, tx, entry, "succeeded", nil); err != nil {
			return current, err
		}
	}
	nextRoute, err := ReadRoute(ctx, tx, workspace)
	if err != nil {
		return current, err
	}
	return nextRoute, tx.Commit()
}

func sameGatewayTarget(a, b *GatewayWorkspaceTarget) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}

func gatewayTargetPublished(list agentgateway.TargetsResponse, target agentgateway.Target) bool {
	return list.PublicationRevision > 0 && slices.ContainsFunc(list.Targets, func(published agentgateway.PublishedTarget) bool {
		return published.Target == target
	})
}

type Admission struct {
	scope                GatewayWorkspaceRouting
	target               agentgateway.Target
	actor, engine, token string
}

func (p *Service) AdmitAuthor(ctx context.Context, tx *sql.Tx, workspace, actorID string) (*Admission, error) {
	if !p.Configured() {
		return nil, ErrUnavailable
	}
	config, err := readWorkspaceConfig(ctx, tx, workspace, nil)
	if errors.Is(err, core.ErrNotFound) {
		return nil, ErrUnavailable
	}
	if err != nil {
		return nil, err
	}
	target := config.AuthorTarget
	effectiveEngine := "builtin"
	token := core.AgentTokenFromContext(ctx)
	if target == nil || token.ID != "" {
		if p.gateway.external == nil {
			return nil, ErrUnavailable
		}
		effectiveEngine = "external"
		target = config.ExternalTarget
	}
	if target == nil {
		return nil, ErrUnavailable
	}
	admission := &Admission{scope: config.GatewayWorkspaceRouting, target: agentgateway.Target(*target), engine: effectiveEngine}
	if token.ID != "" {
		if token.WorkspaceID != workspace || effectiveEngine != "external" {
			return nil, core.ErrNotFound
		}
		admission.token = token.ID
		return admission, nil
	}
	if id := core.ActorFromContext(ctx).User.ID; id != "" {
		actorID = id
	}
	if !agentgateway.ValidID(actorID) {
		return nil, core.ErrForbidden
	}
	admission.actor = actorID
	return admission, nil
}

func (p *Service) SaveDispatch(ctx context.Context, tx *sql.Tx, admission Admission, runID, workspace string) error {
	request := agentgateway.Submission{
		Target: admission.target, Input: []byte(core.JSONText(AuthorDispatchInput{RunID: runID})), IdempotencyKey: runID,
	}
	capability := BrowserVerifyCapability
	switch admission.engine {
	case "builtin":
		capability = AuthorCapability
	case "external":
		capability = ExternalCapability
	}
	err := insertDispatch(ctx, tx, runID, workspace, admission.scope.CorgiProjectID, admission.scope.CorgiWorkspaceID, request.Target.Type, request.Target.ID, admission.actor, admission.token, core.JSONText(request), capability)
	return err
}

type AuthorDispatchInput struct {
	RunID string `json:"run_id"`
}

func (p *Service) Run(ctx context.Context, runtime Runtime, log *slog.Logger) {
	if !p.Configured() {
		return
	}
	var loops sync.WaitGroup
	loops.Add(2)
	go func() {
		defer loops.Done()
		p.RunBrowsers(ctx, runtime, log)
	}()
	go func() {
		defer loops.Done()
		(&Controller{service: p, runtime: runtime}).run(ctx, log)
	}()
	if p.gateway.external != nil {
		loops.Add(1)
		go func() {
			defer loops.Done()
			(&Controller{service: p, runtime: runtime, external: true}).run(ctx, log)
		}()
	}
	loops.Wait()
}

// Automatic validation inherits the author or confirmed Plan principal across restarts.
type ValidationSource struct {
	AuthorRunID, PlanID string
}

func (p *Service) AdmitValidation(ctx context.Context, tx *sql.Tx, workspace string, source ValidationSource) (*Admission, error) {
	var admission Admission
	var err error
	switch {
	case source.AuthorRunID != "":
		admission.actor, admission.token, err = authorPrincipal(ctx, tx, source.AuthorRunID, workspace)
	case source.PlanID != "":
		admission.actor, err = planPrincipal(ctx, tx, source.PlanID, workspace)
	default:
		if token := core.AgentTokenFromContext(ctx); token.ID != "" {
			if token.WorkspaceID != workspace {
				return nil, core.ErrForbidden
			}
			admission.token = token.ID
		} else {
			admission.actor = core.ActorFromContext(ctx).User.ID
		}
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, core.ErrForbidden
	}
	if err != nil {
		return nil, err
	}
	config, err := readWorkspaceConfig(ctx, tx, workspace, nil)
	if !p.Configured() || errors.Is(err, core.ErrNotFound) {
		return nil, ErrUnavailable
	}
	if err != nil {
		return nil, err
	}
	if config.BrowserTarget == nil {
		return nil, ErrUnavailable
	}
	if admission.token == "" && !agentgateway.ValidID(admission.actor) {
		return nil, core.ErrForbidden
	}
	admission.scope = config.GatewayWorkspaceRouting
	admission.target = agentgateway.Target(*config.BrowserTarget)
	return &admission, nil
}

// UsesAuthorRuntime reports whether the admission targets managed authoring.
func (a Admission) UsesAuthorRuntime() bool { return a.engine == "builtin" }

func (p *Service) ReadRoute(ctx context.Context, workspace string) (Route, error) {
	return ReadRoute(ctx, p.db, workspace)
}

func (a Admission) Principal() (actor, token string) {
	return a.actor, a.token
}
