package server

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/whippet/whippet/services/server/internal/agentgateway"
)

const (
	gatewayAuthorCapability   = "whippet.author"
	gatewayExternalCapability = "whippet.author.external"
)

var (
	errGatewayUnavailable = errors.New("agent gateway unavailable")
	errGatewayDraining    = errors.New("agent gateway draining")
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

func (p *Postgres) ConfigureAgentGateway(c AgentGatewayConfig) error {
	if c.URL == "" && c.NodeID == "" && c.NodeToken == "" && c.ManagerID == "" &&
		c.ExternalNodeID == "" && c.ExternalNodeToken == "" && c.ExternalProviderID == "" && c.ExternalModelID == "" && len(c.ModelIDs) == 0 {
		return nil
	}
	if c.ManagerID == "" || len(c.ManagerID) > 128 || len(c.ModelIDs) == 0 {
		return errGatewayUnavailable
	}
	for _, id := range c.ModelIDs {
		if !agentgateway.ValidID(id) {
			return errGatewayUnavailable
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
			return errGatewayUnavailable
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

type gatewayRoute struct {
	GatewayWorkspaceRouting
	Mode                 string     `json:"mode"`
	KeyConfigured        bool       `json:"keyConfigured"`
	KeyVersion           int        `json:"keyVersion"`
	KeyExpiresAt         *time.Time `json:"keyExpiresAt"`
	LastHealthErrorCode  *string    `json:"lastHealthErrorCode"`
	LastHealthCheckedAt  *time.Time `json:"lastHealthCheckedAt"`
	PendingTasks         int        `json:"pendingTasks"`
	PendingBrowserLeases int        `json:"pendingBrowserLeases"`
}

func readGatewayRoute(ctx context.Context, q queryDB, workspace string) (gatewayRoute, error) {
	var route gatewayRoute
	var author, external, browser GatewayWorkspaceTarget
	err := q.QueryRowContext(ctx, `SELECT w.gateway_mode,COALESCE(c.corgi_workspace_id,''),COALESCE(c.corgi_project_id,''),
		COALESCE(c.key_version,0),c.key_expires_at,c.last_health_error_code,c.last_health_checked_at,
		COALESCE(c.author_target_type,''),COALESCE(c.author_target_id,''),
		COALESCE(c.external_target_type,''),COALESCE(c.external_target_id,''),
		COALESCE(c.browser_target_type,''),COALESCE(c.browser_target_id,''),
		(SELECT count(*) FROM gateway_author_dispatches WHERE workspace_id=w.id AND settled_at IS NULL),
		(SELECT count(*) FROM gateway_browser_reservations b JOIN agent_browser_leases l USING(session_id)
		 WHERE l.workspace_id=w.id AND b.settled_at IS NULL)
		FROM workspaces w LEFT JOIN workspace_gateway_configs c ON c.workspace_id=w.id WHERE w.id=$1`, workspace).
		Scan(&route.Mode, &route.CorgiWorkspaceID, &route.CorgiProjectID, &route.KeyVersion, &route.KeyExpiresAt,
			&route.LastHealthErrorCode, &route.LastHealthCheckedAt, &author.Type, &author.ID, &external.Type, &external.ID,
			&browser.Type, &browser.ID, &route.PendingTasks, &route.PendingBrowserLeases)
	route.KeyConfigured = route.KeyVersion > 0
	route.AuthorTarget, route.ExternalTarget, route.BrowserTarget = author.optional(), external.optional(), browser.optional()
	return route, dbError(err)
}

type gatewayRouteUpdate struct {
	Mode             string                  `json:"mode"`
	CorgiWorkspaceID *string                 `json:"corgiWorkspaceId"`
	CorgiProjectID   *string                 `json:"corgiProjectId"`
	ProjectKey       *string                 `json:"projectKey"`
	KeyExpiresAt     *time.Time              `json:"keyExpiresAt"`
	AuthorTarget     *GatewayWorkspaceTarget `json:"authorTarget"`
	ExternalTarget   *GatewayWorkspaceTarget `json:"externalTarget"`
	BrowserTarget    *GatewayWorkspaceTarget `json:"browserTarget"`
	fields           map[string]json.RawMessage
}

func (a *API) gatewayRouting(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p, ok := a.store.(*Postgres)
	if !ok {
		a.fail(w, errGatewayUnavailable)
		return
	}
	if !ValidID(r.PathValue("id")) {
		a.fail(w, ErrInvalid)
		return
	}
	ctx, workspace := r.Context(), r.PathValue("id")
	var route gatewayRoute
	var err error
	if r.Method == http.MethodGet {
		route, err = readGatewayRoute(ctx, p.DB, workspace)
	} else {
		var args gatewayRouteUpdate
		args.fields, err = readSiteAIBody(w, r, &args)
		if err != nil || args.CorgiWorkspaceID == nil && args.fields["corgiWorkspaceId"] != nil ||
			args.CorgiProjectID == nil && args.fields["corgiProjectId"] != nil ||
			args.ProjectKey == nil && args.fields["projectKey"] != nil {
			a.fail(w, ErrInvalid)
			return
		}
		route, err = p.changeGatewayRoute(ctx, actorFromContext(ctx), workspace, args)
	}
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, route)
}

func (p *Postgres) changeGatewayRoute(ctx context.Context, actor platformActor, workspace string, args gatewayRouteUpdate) (gatewayRoute, error) {
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return gatewayRoute{}, err
	}
	defer tx.Rollback()
	if err = lockSiteAISuperAdmin(ctx, tx, actor); err != nil {
		return gatewayRoute{}, err
	}
	// Serialize cutover with dispatch admission and browser reservations.
	var archive workspaceArchiveStatus
	if err = tx.QueryRowContext(ctx, `SELECT archive_status FROM workspaces WHERE id=$1 FOR NO KEY UPDATE`, workspace).Scan(&archive); err != nil {
		return gatewayRoute{}, dbError(err)
	}
	current, err := readGatewayRoute(ctx, tx, workspace)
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
	if args.AuthorTarget != nil || args.fields["authorTarget"] != nil {
		next.AuthorTarget = args.AuthorTarget
	}
	if args.ExternalTarget != nil || args.fields["externalTarget"] != nil {
		next.ExternalTarget = args.ExternalTarget
	}
	if args.BrowserTarget != nil || args.fields["browserTarget"] != nil {
		next.BrowserTarget = args.BrowserTarget
	}
	scopeChanged := current.CorgiWorkspaceID != next.CorgiWorkspaceID || current.CorgiProjectID != next.CorgiProjectID
	targetsChanged := !sameGatewayTarget(current.AuthorTarget, next.AuthorTarget) ||
		!sameGatewayTarget(current.ExternalTarget, next.ExternalTarget) || !sameGatewayTarget(current.BrowserTarget, next.BrowserTarget)
	configUpdate := scopeChanged || targetsChanged || args.ProjectKey != nil || args.KeyExpiresAt != nil || args.fields["keyExpiresAt"] != nil
	pending := current.PendingTasks+current.PendingBrowserLeases > 0
	switch args.Mode {
	case "legacy":
		if configUpdate || current.Mode == "gateway" || pending {
			return current, ErrConflict
		}
	case "draining":
		if current.Mode == "legacy" {
			return current, ErrConflict
		}
	case "gateway":
		if err := archive.workError(); err != nil {
			return current, err
		}
	default:
		return current, ErrInvalid
	}
	if args.Mode == "gateway" || configUpdate {
		if p.gateway == nil {
			return current, errGatewayUnavailable
		}
		if scopeChanged && pending {
			return current, ErrConflict
		}
		if !next.valid() || next.AuthorTarget == nil && next.ExternalTarget == nil && next.BrowserTarget == nil ||
			!current.KeyConfigured && args.ProjectKey == nil {
			return current, ErrInvalid
		}
		var projectKey string
		if args.ProjectKey != nil {
			projectKey = *args.ProjectKey
			if !validSiteAIKey(projectKey) ||
				subtle.ConstantTimeCompare([]byte(projectKey), []byte(p.gateway.config.NodeToken)) == 1 ||
				subtle.ConstantTimeCompare([]byte(projectKey), []byte(p.gateway.config.ExternalNodeToken)) == 1 {
				return current, ErrInvalid
			}
		} else {
			var key gatewayWorkspaceKey
			config, err := readGatewayWorkspaceConfig(ctx, tx, workspace, &key)
			if err != nil {
				return current, err
			}
			projectKey, err = key.open(p.Secrets, config)
			if err != nil {
				return current, err
			}
		}
		client, err := agentgateway.New(p.gateway.config.URL, projectKey)
		if err != nil {
			return current, errGatewayUnavailable
		}
		callCtx, cancel := gatewayCallContext(ctx)
		published, err := client.Targets(callCtx, actor.user.ID)
		cancel()
		if err != nil {
			return current, errGatewayUnavailable
		}
		for _, target := range []*GatewayWorkspaceTarget{next.AuthorTarget, next.ExternalTarget, next.BrowserTarget} {
			if target != nil && !gatewayTargetPublished(published, agentgateway.Target(*target)) {
				return current, ErrNotFound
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
				if _, err = tx.ExecContext(ctx, `UPDATE gateway_author_dispatches SET retry_after=NULL
					WHERE workspace_id=$1 AND settled_at IS NULL AND retry_after IS NOT NULL`, workspace); err != nil {
					return current, err
				}
				if _, err = tx.ExecContext(ctx, `UPDATE gateway_browser_reservations g SET retry_after=NULL FROM agent_browser_leases l
					WHERE l.session_id=g.session_id AND l.workspace_id=$1 AND g.settled_at IS NULL AND g.retry_after IS NOT NULL`, workspace); err != nil {
					return current, err
				}
			}
		}
		if _, err = tx.ExecContext(ctx, `UPDATE workspace_gateway_configs SET last_health_error_code=NULL,last_health_checked_at=now(),
			key_expires_at=CASE WHEN $2 THEN NULL ELSE key_expires_at END WHERE workspace_id=$1`, workspace,
			args.fields["keyExpiresAt"] != nil && args.KeyExpiresAt == nil); err != nil {
			return current, err
		}
	}
	if current.Mode != args.Mode {
		if _, err = tx.ExecContext(ctx, `UPDATE workspaces SET gateway_mode=$2 WHERE id=$1`, workspace, args.Mode); err != nil {
			return current, err
		}
	}
	if current.Mode != args.Mode || configUpdate {
		entry := platformAudit(actor, "set_gateway_routing", "workspace", workspace, &workspace)
		if err = entry.record(ctx, tx, "succeeded", nil); err != nil {
			return current, err
		}
	}
	nextRoute, err := readGatewayRoute(ctx, tx, workspace)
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

type gatewayAdmission struct {
	scope                GatewayWorkspaceRouting
	target               agentgateway.Target
	actor, engine, token string
}

type gatewayTokenActorKey struct{}

func (p *Postgres) gatewayAuthorAdmission(ctx context.Context, tx *sql.Tx, workspace, engine, actorID, skill string) (*gatewayAdmission, error) {
	var mode, effectiveEngine string
	err := tx.QueryRowContext(ctx, `SELECT gateway_mode,author_engine FROM workspaces WHERE id=$1 FOR SHARE`, workspace).
		Scan(&mode, &effectiveEngine)
	if err != nil || mode == "legacy" {
		return nil, dbError(err)
	}
	if mode == "draining" {
		return nil, errGatewayDraining
	}
	if engine != "" {
		effectiveEngine = engine
	} else {
		selected, err := siteAIAgentForSkill(ctx, tx, workspace, skill)
		if err != nil {
			return nil, err
		}
		if selected != nil {
			effectiveEngine = "builtin"
			if selected.Mode == siteAISelfManaged {
				effectiveEngine = "external"
			}
		}
	}
	if p.gateway == nil || effectiveEngine == "external" && p.gateway.external == nil {
		return nil, errGatewayUnavailable
	}
	config, err := readGatewayWorkspaceConfig(ctx, tx, workspace, nil)
	if errors.Is(err, ErrNotFound) {
		return nil, errGatewayUnavailable
	}
	if err != nil {
		return nil, err
	}
	target := config.AuthorTarget
	if effectiveEngine == "external" {
		target = config.ExternalTarget
	}
	if target == nil {
		return nil, errGatewayUnavailable
	}
	admission := &gatewayAdmission{scope: config.GatewayWorkspaceRouting, target: agentgateway.Target(*target), engine: effectiveEngine}
	if token, _ := ctx.Value(gatewayTokenActorKey{}).(AgentToken); token.ID != "" {
		if token.WorkspaceID != workspace || token.TeamWorkerID != "" || effectiveEngine != "external" {
			return nil, ErrNotFound
		}
		admission.token = token.ID
		return admission, nil
	}
	if id := actorFromContext(ctx).user.ID; id != "" {
		actorID = id
	}
	if !agentgateway.ValidID(actorID) {
		return nil, errForbidden
	}
	admission.actor = actorID
	return admission, nil
}

func (p *Postgres) saveGatewayAuthor(ctx context.Context, tx *sql.Tx, admission *gatewayAdmission, runID, workspace string, input AuthorInput) error {
	if admission == nil {
		return nil
	}
	if input.Budget == nil || admission.engine == "builtin" && !validAuthorRuntime(input.Runtime) {
		return ErrSkillUnavailable
	}
	return p.saveGatewayDispatch(ctx, tx, *admission, runID, workspace)
}

func (p *Postgres) saveGatewayDispatch(ctx context.Context, tx *sql.Tx, admission gatewayAdmission, runID, workspace string) error {
	request := agentgateway.Submission{
		Target: admission.target, Input: []byte(jsonText(gatewayAuthorInput{RunID: runID})), IdempotencyKey: runID,
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO gateway_author_dispatches
		(run_id,workspace_id,project_id,corgi_workspace_id,corgi_project_id,target_type,target_id,actor_id,actor_token_id,submission)
		VALUES($1,$2,$3,$4,$3,$5,$6,NULLIF($7,''),NULLIF($8,'')::uuid,$9)`,
		runID, workspace, admission.scope.CorgiProjectID, admission.scope.CorgiWorkspaceID, request.Target.Type, request.Target.ID,
		admission.actor, admission.token, jsonText(request))
	return err
}

type gatewayAuthorInput struct {
	RunID string `json:"run_id"`
}

func (p *Postgres) RunAgentGateway(ctx context.Context, engine *Engine, log *slog.Logger) {
	if p.gateway == nil {
		return
	}
	var loops sync.WaitGroup
	loops.Add(2)
	go func() {
		defer loops.Done()
		p.runGatewayBrowsers(ctx, engine, log)
	}()
	go func() {
		defer loops.Done()
		(&gatewayController{store: p, engine: engine}).run(ctx, log)
	}()
	if p.gateway.external != nil {
		loops.Add(1)
		go func() {
			defer loops.Done()
			(&gatewayController{store: p, engine: engine, external: true}).run(ctx, log)
		}()
	}
	loops.Wait()
}

// Automatic validation inherits the author or confirmed Plan principal across restarts.
type validationSource struct {
	authorRunID, planID string
	reportPreview       *customReportSettings
}

func (p *Postgres) gatewayValidationAdmission(ctx context.Context, tx *sql.Tx, workspace string, source validationSource) (*gatewayAdmission, error) {
	var mode string
	if err := tx.QueryRowContext(ctx, `SELECT gateway_mode FROM workspaces WHERE id=$1 FOR SHARE`, workspace).Scan(&mode); err != nil {
		return nil, dbError(err)
	}
	if mode == "legacy" {
		return nil, nil
	}
	var admission gatewayAdmission
	gatewaySource := true
	var err error
	switch {
	case source.authorRunID != "":
		err = tx.QueryRowContext(ctx, `SELECT g.run_id IS NOT NULL,COALESCE(g.actor_id,''),COALESCE(g.actor_token_id::text,'')
			FROM runs r LEFT JOIN gateway_author_dispatches g ON g.run_id=r.id
			WHERE r.id=$1 AND r.workspace_id=$2 AND (g.run_id IS NULL OR g.workspace_id=r.workspace_id)`,
			source.authorRunID, workspace).Scan(&gatewaySource, &admission.actor, &admission.token)
	case source.planID != "":
		err = tx.QueryRowContext(ctx, `SELECT p.gateway_execution,COALESCE(p.gateway_actor_id,'')
			FROM plans p JOIN tests t ON t.id=p.test_id WHERE p.id=$1 AND t.workspace_id=$2`, source.planID, workspace).Scan(&gatewaySource, &admission.actor)
	default:
		if token, _ := ctx.Value(gatewayTokenActorKey{}).(AgentToken); token.ID != "" {
			if token.WorkspaceID != workspace || token.TeamWorkerID != "" {
				return nil, errForbidden
			}
			admission.token = token.ID
		} else {
			admission.actor = actorFromContext(ctx).user.ID
		}
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errForbidden
	}
	if err != nil {
		return nil, err
	}
	if !gatewaySource {
		return nil, nil // Existing local work keeps its execution path across cutover.
	}
	if mode == "draining" {
		return nil, errGatewayDraining
	}
	config, err := readGatewayWorkspaceConfig(ctx, tx, workspace, nil)
	if p.gateway == nil || errors.Is(err, ErrNotFound) {
		return nil, errGatewayUnavailable
	}
	if err != nil {
		return nil, err
	}
	if config.BrowserTarget == nil {
		return nil, nil // This Workspace has opted in only for other work.
	}
	if admission.token == "" && !agentgateway.ValidID(admission.actor) {
		return nil, errForbidden
	}
	admission.scope = config.GatewayWorkspaceRouting
	admission.target = agentgateway.Target(*config.BrowserTarget)
	return &admission, nil
}
