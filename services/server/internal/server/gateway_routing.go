package server

import (
	"context"
	"crypto/subtle"
	"database/sql"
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
}

type gatewayIntegration struct {
	project  *agentgateway.Client
	node     *agentgateway.Node
	external *agentgateway.Node
	config   AgentGatewayConfig
}

func (p *Postgres) ConfigureAgentGateway(c AgentGatewayConfig) error {
	if c.URL == "" && c.ProjectID == "" && c.ProjectKey == "" && c.NodeID == "" && c.NodeToken == "" && c.ManagerID == "" && c.ExternalNodeID == "" && c.ExternalNodeToken == "" && len(c.ModelIDs) == 0 {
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
	p.gateway = &gatewayIntegration{project: project, node: node, external: external, config: c}
	return nil
}

type gatewayRoute struct {
	Mode                 string  `json:"mode"`
	ModelID              *string `json:"modelId"`
	PendingTasks         int     `json:"pendingTasks"`
	PendingBrowserLeases int     `json:"pendingBrowserLeases"`
}

func readGatewayRoute(ctx context.Context, q queryDB, workspace string) (gatewayRoute, error) {
	var route gatewayRoute
	err := q.QueryRowContext(ctx, `SELECT gateway_mode,gateway_model_id,
		(SELECT count(*) FROM gateway_author_dispatches WHERE workspace_id=w.id AND settled_at IS NULL),
		(SELECT count(*) FROM gateway_browser_reservations b JOIN agent_browser_leases l USING(session_id)
		 WHERE l.workspace_id=w.id AND b.settled_at IS NULL)
		FROM workspaces w WHERE id=$1`, workspace).
		Scan(&route.Mode, &route.ModelID, &route.PendingTasks, &route.PendingBrowserLeases)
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
		Mode    string `json:"mode"`
		ModelID string `json:"modelId"`
	}
	if _, err := readSiteAIBody(w, r, &args); err != nil {
		a.fail(w, ErrInvalid)
		return
	}
	route, err := p.changeGatewayRoute(ctx, actorFromContext(ctx), workspace, args.Mode, strings.TrimSpace(args.ModelID))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, route)
}

func (p *Postgres) changeGatewayRoute(ctx context.Context, actor platformActor, workspace, mode, model string) (gatewayRoute, error) {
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
	var nextModel *string
	switch mode {
	case "legacy":
		if model != "" || current.Mode == "gateway" || current.PendingTasks+current.PendingBrowserLeases > 0 {
			return current, ErrConflict
		}
	case "draining":
		if model != "" || current.Mode == "legacy" {
			return current, ErrConflict
		}
		nextModel = current.ModelID
	case "gateway":
		if err := archive.workError(); err != nil {
			return current, err
		}
		if p.gateway == nil {
			return current, errGatewayUnavailable
		}
		if !slices.Contains(p.gateway.config.ModelIDs, model) {
			return current, ErrInvalid
		}
		nextModel = &model
	default:
		return current, ErrInvalid
	}
	if current.Mode != mode || stringValue(current.ModelID) != stringValue(nextModel) {
		if _, err = tx.ExecContext(ctx, `UPDATE workspaces SET gateway_mode=$2,gateway_model_id=$3 WHERE id=$1`, workspace, mode, nextModel); err != nil {
			return current, err
		}
		entry := platformAudit(actor, "set_gateway_routing", "workspace", workspace, &workspace)
		if err = entry.record(ctx, tx, "succeeded", nil); err != nil {
			return current, err
		}
	}
	current.Mode, current.ModelID = mode, nextModel
	return current, tx.Commit()
}

type gatewayAdmission struct {
	model, actor, engine string
	token                string
}

type gatewayTokenActorKey struct{}

func (p *Postgres) gatewayAuthorAdmission(ctx context.Context, tx *sql.Tx, workspace, engine, actorID, skill string) (*gatewayAdmission, error) {
	var mode, effectiveEngine string
	var model *string
	err := tx.QueryRowContext(ctx, `SELECT gateway_mode,gateway_model_id,author_engine FROM workspaces WHERE id=$1 FOR SHARE`, workspace).
		Scan(&mode, &model, &effectiveEngine)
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
	if p.gateway == nil || model == nil || !slices.Contains(p.gateway.config.ModelIDs, *model) {
		return nil, errGatewayUnavailable
	}
	if effectiveEngine == "external" && p.gateway.external == nil {
		return nil, errGatewayUnavailable
	}
	if token, _ := ctx.Value(gatewayTokenActorKey{}).(AgentToken); token.ID != "" {
		if token.WorkspaceID != workspace || token.TeamWorkerID != "" || effectiveEngine != "external" {
			return nil, ErrNotFound
		}
		return &gatewayAdmission{engine: effectiveEngine, token: token.ID}, nil
	}
	if id := actorFromContext(ctx).user.ID; id != "" {
		actorID = id
	}
	if !agentgateway.ValidID(actorID) {
		return nil, errForbidden
	}
	return &gatewayAdmission{model: *model, actor: actorID, engine: effectiveEngine}, nil
}

func (p *Postgres) saveGatewayAuthor(ctx context.Context, tx *sql.Tx, admission *gatewayAdmission, runID, workspace string, input AuthorInput) error {
	if admission == nil {
		return nil
	}
	if input.Budget == nil || admission.engine == "builtin" && !validAuthorRuntime(input.Runtime) {
		return ErrSkillUnavailable
	}
	request := agentgateway.Submission{
		WorkspaceID: workspace, Capability: gatewayAuthorCapability,
		Input: []byte(jsonText(gatewayAuthorInput{RunID: runID})), IdempotencyKey: runID,
		Tools: input.AllowedTools, ModelID: admission.model, ModelRequests: input.Budget.MaxModelRequests,
	}
	if admission.engine == "external" {
		request.Capability, request.ModelID, request.ModelRequests = gatewayExternalCapability, "", 0
		request.Tools = externalTools(input)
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
