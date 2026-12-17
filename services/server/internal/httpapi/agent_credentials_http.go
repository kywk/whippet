package httpapi

import (
	"context"
	"net/http"

	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

// CredentialsView is the secret-free data of the account-mode page: delegable
// account/site pairs and the delivery audit of one instance.
type CredentialsView struct {
	Sites []workspace.AgentLoginSite    `json:"sites"`
	Audit []agentaccess.CredentialAudit `json:"audit"`
}

// AgentCredentials serves the W page. Agents and MCP tokens have no route here.
type AgentCredentials interface {
	CredentialsView(ctx context.Context, workspaceID, instanceID string) (CredentialsView, error)
}

func (a *API) WithAgentCredentials(c AgentCredentials) *API {
	a.agentCredentials = c
	return a
}

func (a *API) registerAgentCredentialRoutes(mux *http.ServeMux) {
	if a.agentCredentials == nil || a.agentAdmin == nil || a.agentAdmin.Admin == nil {
		return
	}
	mux.Handle("GET /api/workspaces/{id}/agent-credentials/{instanceId}", boundedRequest(a.workspaceAPI(workspaceByID, core.ManageSettings, a.credentialsGet)))
}

func (a *API) credentialsGet(w http.ResponseWriter, r *http.Request) {
	view, err := a.agentCredentials.CredentialsView(r.Context(), core.WorkspaceGrantFromContext(r.Context()).WorkspaceID, r.PathValue("instanceId"))
	if err != nil {
		a.failAgent(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, view)
}
