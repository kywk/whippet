package server

import workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"

import "net/http"

func (a *API) workspace(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	item, err := a.store.Workspace(r.Context(), id)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, workspacedomain.Present(item, workspaceGrantFromContext(r.Context()).permissions))
}

func (a *API) patchWorkspace(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.id(w, r); !ok {
		return
	}
	a.fail(w, ErrProposalRequired)
}
