package httpapi

import (
	"context"
	"net/http"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

type testArchiveStore interface {
	ArchiveTest(context.Context, string) error
	ArchivedTests(context.Context, string) ([]testcase.Test, error)
}

func (a *API) archivedTests(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	store := a.services.ArchivedTests
	if store == nil {
		a.fail(w, core.ErrConflict)
		return
	}
	items, err := store.ArchivedTests(r.Context(), id)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (a *API) archiveTest(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	var body struct {
		Confirmed bool `json:"confirmed"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		a.fail(w, err)
		return
	}
	if !body.Confirmed {
		a.fail(w, core.ErrInvalid)
		return
	}
	store := a.services.ArchivedTests
	if store == nil {
		a.fail(w, core.ErrConflict)
		return
	}
	if err := store.ArchiveTest(r.Context(), id); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
