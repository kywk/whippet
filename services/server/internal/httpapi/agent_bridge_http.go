package httpapi

import (
	"context"
	"net/http"

	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/bridge"
	"github.com/whippet/whippet/services/server/internal/core"
)

// AgentBridge is the management side of Bridge pairing plus the Bridge wire
// handler itself (B = /api/agent/v1, authenticated by instance Bearer only).
type AgentBridge interface {
	CreatePairing(ctx context.Context, actor agentaccess.Actor, sourceID, workspace, origin string, req bridge.PairingRequest) (bridge.Pairing, error)
	ListInstances(ctx context.Context, actor agentaccess.Actor, sourceID, workspace string) ([]bridge.InstanceView, error)
	Revoke(ctx context.Context, actor agentaccess.Actor, sourceID, workspace, id, requestID string) (bridge.RevokeResult, error)
	Handler() http.Handler
}

// WithAgentBridge enables pairing, instance listing/revocation and the Bridge
// endpoints. Call once before Handler.
func (a *API) WithAgentBridge(b AgentBridge) *API {
	a.agentBridge = b
	return a
}

func (a *API) registerAgentBridgeRoutes(mux *http.ServeMux) {
	if a.agentBridge == nil {
		return
	}
	mux.Handle("/api/agent/v1/", a.agentBridge.Handler())
	handle := func(p string, next http.HandlerFunc) { mux.Handle(p, boundedRequest(next)) }
	siteRead := func(next http.HandlerFunc) http.HandlerFunc { return a.siteAPI(manageSiteWorkspaces, next) }
	siteWrite := func(next http.HandlerFunc) http.HandlerFunc { return a.siteAPI(manageExecutionNodes, next) }
	ws := func(next http.HandlerFunc) http.HandlerFunc {
		return a.workspaceAPI(workspaceByID, core.ManageSettings, next)
	}
	handle("POST /api/admin/agent-sources/{sourceId}/pairings", siteWrite(a.bridgePairing(true)))
	handle("GET /api/admin/agent-sources/{sourceId}/instances", siteRead(a.bridgeInstances(true)))
	handle("POST /api/admin/agent-sources/{sourceId}/instances/{instanceId}/revoke", siteWrite(a.bridgeRevoke(true)))
	handle("POST /api/workspaces/{id}/agent-sources/{sourceId}/pairings", ws(a.bridgePairing(false)))
	handle("GET /api/workspaces/{id}/agent-sources/{sourceId}/instances", ws(a.bridgeInstances(false)))
	handle("POST /api/workspaces/{id}/agent-sources/{sourceId}/instances/{instanceId}/revoke", ws(a.bridgeRevoke(false)))
}

func (a *API) bridgeScope(r *http.Request, site bool) (agentaccess.Actor, string) {
	if site {
		return agentActor(r, false), ""
	}
	return agentActor(r, true), core.WorkspaceGrantFromContext(r.Context()).WorkspaceID
}

func (a *API) bridgePairing(site bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req bridge.PairingRequest
		if _, err := readAgentBody(w, r, &req); err != nil {
			a.failAgent(w, err)
			return
		}
		actor, ws := a.bridgeScope(r, site)
		p, err := a.agentBridge.CreatePairing(r.Context(), actor, r.PathValue("sourceId"), ws, a.publicOrigin, req)
		if err != nil {
			a.failAgent(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusCreated, p)
	}
}

func (a *API) bridgeInstances(site bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, ws := a.bridgeScope(r, site)
		items, err := a.agentBridge.ListInstances(r.Context(), actor, r.PathValue("sourceId"), ws)
		if err != nil {
			a.failAgent(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
	}
}

func (a *API) bridgeRevoke(site bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			RequestID string `json:"requestId"`
		}
		if _, err := readAgentBody(w, r, &req); err != nil {
			a.failAgent(w, err)
			return
		}
		actor, ws := a.bridgeScope(r, site)
		res, err := a.agentBridge.Revoke(r.Context(), actor, r.PathValue("sourceId"), ws, r.PathValue("instanceId"), req.RequestID)
		if err != nil {
			a.failAgent(w, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}
}
