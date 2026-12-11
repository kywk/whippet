package httpapi

import (
	"net/http"

	"github.com/whippet/whippet/services/server/internal/core"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func (a *API) workspace(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	item, err := a.services.Workspace.Workspace(r.Context(), id)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, workspacedomain.Present(item, core.WorkspaceGrantFromContext(r.Context()).Permissions))
}

func (a *API) patchWorkspace(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.id(w, r); !ok {
		return
	}
	a.fail(w, workspacedomain.ErrProposalRequired)
}
