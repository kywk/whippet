package server

import (
	"context"
	"net/http"
)

type platformStore interface {
	CreatePlatformTest(context.Context, string, string, string, string, *string) (Test, error)
	SavePlatformDraft(context.Context, string, string, int, string, *Module, []Stage) (Draft, error)
	Catalog(context.Context, string) ([]CatalogModule, error)
}

func (a *API) catalog(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	p, ok := a.store.(platformStore)
	if !ok {
		a.fail(w, ErrConflict)
		return
	}
	items, err := p.Catalog(r.Context(), id)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}
