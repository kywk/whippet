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
	"strings"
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
	URL, ProjectID, ProjectKey        string
	NodeID, NodeToken, ManagerID      string
	ExternalNodeID, ExternalNodeToken string
	ModelIDs                          []string
	ModelRoute, DirectModelsJSON      string
}

type gatewayIntegration struct {
	direct   *agentgateway.DirectModels
	leases   directAuthorLeases
	project  *agentgateway.Client
	node     *agentgateway.Node
	external *agentgateway.Node
	config   AgentGatewayConfig
}

func (p *Postgres) ConfigureAgentGateway(c AgentGatewayConfig) error {
	if c.URL == "" && c.ProjectID == "" && c.ProjectKey == "" && c.NodeID == "" && c.NodeToken == "" &&
		c.ManagerID == "" && c.ExternalNodeID == "" && c.ExternalNodeToken == "" &&
		len(c.ModelIDs) == 0 && c.ModelRoute == "" && c.DirectModelsJSON == "" {
		return nil
	}
	if !agentgateway.ValidID(c.ProjectID) || c.ManagerID == "" || len(c.ManagerID) > 128 ||
		len(c.ModelIDs) == 0 || subtle.ConstantTimeCompare([]byte(c.NodeToken), []byte(c.ProjectKey)) == 1 {
		return errGatewayUnavailable
	}
	for _, id := range c.ModelIDs {
		if !agentgateway.ValidID(id) {
			return errGatewayUnavailable
		}
	}
	project, err := agentgateway.New(c.URL, c.ProjectKey)
	if err != nil {
		return err
	}
	node, err := agentgateway.NewNode(c.URL, c.NodeID, c.NodeToken)
	if err != nil {
		return err
	}
	var external *agentgateway.Node
	if c.ExternalNodeID != "" || c.ExternalNodeToken != "" {
		if c.ExternalNodeID == c.NodeID || c.ExternalNodeToken == c.NodeToken || c.ExternalNodeToken == c.ProjectKey {
			return errGatewayUnavailable
		}
		external, err = agentgateway.NewNode(c.URL, c.ExternalNodeID, c.ExternalNodeToken)
		if err != nil {
			return err
		}
	}
	var direct *agentgateway.DirectModels
	switch c.ModelRoute {
	case "", "gateway":
		if c.DirectModelsJSON != "" {
			return errGatewayUnavailable
		}
	case "node_direct":
		var bindings map[string]agentgateway.DirectBinding
		dec := json.NewDecoder(strings.NewReader(c.DirectModelsJSON))
		dec.DisallowUnknownFields()
		if strictJSONNoDuplicates([]byte(c.DirectModelsJSON)) != nil || dec.Decode(&bindings) != nil || bindings == nil {
			return errGatewayUnavailable
		}
		for id := range bindings {
			if !slices.Contains(c.ModelIDs, id) {
				return errGatewayUnavailable
			}
		}
		direct, err = agentgateway.NewDirectModels(bindings, c.ProjectKey, c.NodeToken, c.ExternalNodeToken)
		if err != nil {
			return err
		}
	default:
		return errGatewayUnavailable
	}
	p.gateway = &gatewayIntegration{direct: direct, project: project, node: node, external: external, config: c}
	return nil
}

type gatewayRoute struct {
	Mode                 string  `json:"mode"`
	AuthorAgentID        *string `json:"authorAgentId"`
	ExternalAgentID      *string `json:"externalAgentId"`
	BrowserAgentID       *string `json:"browserAgentId"`
	PendingTasks         int     `json:"pendingTasks"`
	PendingBrowserLeases int     `json:"pendingBrowserLeases"`
}

func readGatewayRoute(ctx context.Context, q queryDB, workspace string) (gatewayRoute, error) {
	var route gatewayRoute
	err := q.QueryRowContext(ctx, `SELECT gateway_mode,gateway_author_agent_id,gateway_external_agent_id,gateway_browser_agent_id,
		(SELECT count(*) FROM gateway_author_dispatches WHERE workspace_id=w.id AND settled_at IS NULL),
		(SELECT count(*) FROM gateway_browser_reservations b JOIN agent_browser_leases l USING(session_id)
		 WHERE l.workspace_id=w.id AND b.settled_at IS NULL)
		FROM workspaces w WHERE id=$1`, workspace).
		Scan(&route.Mode, &route.AuthorAgentID, &route.ExternalAgentID, &route.BrowserAgentID, &route.PendingTasks, &route.PendingBrowserLeases)
	return route, dbError(err)
}

func (a *API) gatewayRouting(w http.ResponseWriter, r *http.Request) {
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
	if r.Method == http.MethodGet {
		route, err := readGatewayRoute(ctx, p.DB, workspace)
		if err != nil {
			a.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, route)
		return
	}
	var args struct {
		Mode            string `json:"mode"`
		AuthorAgentID   string `json:"authorAgentId"`
		ExternalAgentID string `json:"externalAgentId"`
		BrowserAgentID  string `json:"browserAgentId"`
	}
	if _, err := readSiteAIBody(w, r, &args); err != nil {
		a.fail(w, ErrInvalid)
		return
	}
	route, err := p.changeGatewayRoute(ctx, actorFromContext(ctx), workspace, args.Mode, strings.TrimSpace(args.AuthorAgentID), strings.TrimSpace(args.ExternalAgentID), strings.TrimSpace(args.BrowserAgentID))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, route)
}

func (p *Postgres) changeGatewayRoute(ctx context.Context, actor platformActor, workspace, mode, author, external, browser string) (gatewayRoute, error) {
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return gatewayRoute{}, err
	}
	defer tx.Rollback()
	if err = lockSiteAISuperAdmin(ctx, tx, actor); err != nil {
		return gatewayRoute{}, err
	}
	// Serialize cutover with author admission and browser reservations.
	var archive workspaceArchiveStatus
	if err = tx.QueryRowContext(ctx, `SELECT archive_status FROM workspaces WHERE id=$1 FOR NO KEY UPDATE`, workspace).Scan(&archive); err != nil {
		return gatewayRoute{}, dbError(err)
	}
	current, err := readGatewayRoute(ctx, tx, workspace)
	if err != nil {
		return current, err
	}
	var nextAuthor, nextExternal, nextBrowser *string
	switch mode {
	case "legacy":
		if author != "" || external != "" || browser != "" || current.Mode == "gateway" || current.PendingTasks+current.PendingBrowserLeases > 0 {
			return current, ErrConflict
		}
	case "draining":
		if author != "" || external != "" || browser != "" || current.Mode == "legacy" {
			return current, ErrConflict
		}
		nextAuthor, nextExternal, nextBrowser = current.AuthorAgentID, current.ExternalAgentID, current.BrowserAgentID
	case "gateway":
		if err := archive.workError(); err != nil {
			return current, err
		}
		if p.gateway == nil {
			return current, errGatewayUnavailable
		}
		ids := make(map[string]string)
		for _, route := range []struct{ id, capability string }{
			{author, gatewayAuthorCapability}, {external, gatewayExternalCapability}, {browser, gatewayBrowserVerifyCapability},
		} {
			id := route.id
			if id == "" {
				continue
			}
			if !agentgateway.ValidID(id) || ids[id] != "" {
				return current, ErrInvalid
			}
			ids[id] = route.capability
		}
		if len(ids) == 0 {
			return current, ErrInvalid
		}
		callCtx, cancel := gatewayCallContext(ctx)
		defer cancel()
		agents, err := p.gateway.project.Agents(callCtx, actor.user.ID, workspace)
		if err != nil {
			return current, errGatewayUnavailable
		}
		for _, agent := range agents {
			if expected := ids[agent.ID]; expected != "" && agent.Capability != "" && agent.Capability != expected {
				return current, ErrInvalid
			}
			delete(ids, agent.ID)
		}
		if len(ids) != 0 {
			return current, ErrNotFound
		}
		if browser != "" {
			nextBrowser = &browser
		}
		if author != "" {
			nextAuthor = &author
		}
		if external != "" {
			nextExternal = &external
		}
	default:
		return current, ErrInvalid
	}
	if current.Mode != mode || stringValue(current.AuthorAgentID) != stringValue(nextAuthor) || stringValue(current.ExternalAgentID) != stringValue(nextExternal) || stringValue(current.BrowserAgentID) != stringValue(nextBrowser) {
		if _, err = tx.ExecContext(ctx, `UPDATE workspaces SET gateway_mode=$2,gateway_author_agent_id=$3,gateway_external_agent_id=$4,gateway_browser_agent_id=$5 WHERE id=$1`, workspace, mode, nextAuthor, nextExternal, nextBrowser); err != nil {
			return current, err
		}
		entry := platformAudit(actor, "set_gateway_routing", "workspace", workspace, &workspace)
		if err = entry.record(ctx, tx, "succeeded", nil); err != nil {
			return current, err
		}
	}
	current.Mode, current.AuthorAgentID, current.ExternalAgentID, current.BrowserAgentID = mode, nextAuthor, nextExternal, nextBrowser
	return current, tx.Commit()
}

type gatewayAdmission struct {
	agentID, actor, engine string
	token                  string
}

type gatewayTokenActorKey struct{}

func (p *Postgres) gatewayAuthorAdmission(ctx context.Context, tx *sql.Tx, workspace, engine, actorID, skill string) (*gatewayAdmission, error) {
	var mode, effectiveEngine string
	var authorAgent, externalAgent *string
	err := tx.QueryRowContext(ctx, `SELECT gateway_mode,gateway_author_agent_id,gateway_external_agent_id,author_engine FROM workspaces WHERE id=$1 FOR SHARE`, workspace).
		Scan(&mode, &authorAgent, &externalAgent, &effectiveEngine)
	if err != nil || mode == "legacy" {
		return nil, dbError(err)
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
	if mode == "draining" {
		return nil, errGatewayDraining
	}
	agent := authorAgent
	if effectiveEngine == "external" {
		agent = externalAgent
	}
	if p.gateway == nil || agent == nil || !agentgateway.ValidID(*agent) {
		return nil, errGatewayUnavailable
	}
	if effectiveEngine == "external" && p.gateway.external == nil {
		return nil, errGatewayUnavailable
	}
	if token, _ := ctx.Value(gatewayTokenActorKey{}).(AgentToken); token.ID != "" {
		if token.WorkspaceID != workspace || token.TeamWorkerID != "" || effectiveEngine != "external" {
			return nil, ErrNotFound
		}
		return &gatewayAdmission{agentID: *agent, engine: effectiveEngine, token: token.ID}, nil
	}
	if id := actorFromContext(ctx).user.ID; id != "" {
		actorID = id
	}
	if !agentgateway.ValidID(actorID) {
		return nil, errForbidden
	}
	return &gatewayAdmission{agentID: *agent, actor: actorID, engine: effectiveEngine}, nil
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
		WorkspaceID: workspace, AgentID: admission.agentID,
		Input: []byte(jsonText(gatewayAuthorInput{RunID: runID})), IdempotencyKey: runID,
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO gateway_author_dispatches(run_id,workspace_id,project_id,actor_id,actor_token_id,submission)
		VALUES($1,$2,$3,NULLIF($4,''),NULLIF($5,'')::uuid,$6)`, runID, workspace, p.gateway.config.ProjectID, admission.actor, admission.token, jsonText(request))
	return err
}

type gatewayAuthorInput struct {
	RunID string `json:"run_id"`
}

func (p *Postgres) RunAgentGateway(ctx context.Context, engine *Engine, log *slog.Logger) {
	if p.gateway == nil {
		return
	}
	go p.runGatewayBrowsers(ctx, engine, log)
	if p.gateway.external != nil {
		go p.runGatewayController(ctx, engine, log, true)
	}
	p.runGatewayController(ctx, engine, log, false)
}

func (p *Postgres) runGatewayController(ctx context.Context, engine *Engine, log *slog.Logger, external bool) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	control := gatewayController{store: p, engine: engine, external: external}
	for ctx.Err() == nil {
		if err := control.step(ctx); err != nil && ctx.Err() == nil {
			log.Warn("Agent Gateway reconciliation pending", "error", err)
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
		}
	}
}

// Automatic validation inherits the author or confirmed Plan principal across restarts.
type validationSource struct {
	authorRunID, planID string
	reportPreview       *customReportSettings
}

func (p *Postgres) gatewayValidationAdmission(ctx context.Context, tx *sql.Tx, workspace string, source validationSource) (*gatewayAdmission, error) {
	var mode string
	var agent *string
	if err := tx.QueryRowContext(ctx, `SELECT gateway_mode,gateway_browser_agent_id FROM workspaces WHERE id=$1 FOR SHARE`, workspace).Scan(&mode, &agent); err != nil {
		return nil, err
	}
	if mode == "legacy" || agent == nil {
		return nil, nil
	}
	admission := gatewayAdmission{agentID: *agent}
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
	if p.gateway == nil {
		return nil, errGatewayUnavailable
	}
	if admission.token == "" && !agentgateway.ValidID(admission.actor) {
		return nil, errForbidden
	}
	return &admission, nil
}
