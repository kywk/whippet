package httpapi

import (
	"context"
	"net/http"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

type platformStore interface {
	CreatePlatformTest(context.Context, string, string, string, string, *string) (testcase.Test, error)
	SavePlatformDraft(context.Context, string, string, int, string, *testcase.Module, []testcase.Stage) (testcase.Draft, error)
	Catalog(context.Context, string) ([]testcase.CatalogModule, error)
}

func (a *API) catalog(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	p := a.services.Catalog
	if p == nil {
		a.fail(w, core.ErrConflict)
		return
	}
	items, err := p.Catalog(r.Context(), id)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}
