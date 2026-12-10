package server

import (
	"context"
	"net/http"
)

type testArchiveStore interface {
	ArchiveTest(context.Context, string) error
	ArchivedTests(context.Context, string) ([]Test, error)
}

func (a *API) archivedTests(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	store, ok := a.store.(testArchiveStore)
	if !ok {
		a.fail(w, ErrConflict)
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
		a.fail(w, ErrInvalid)
		return
	}
	store, ok := a.store.(testArchiveStore)
	if !ok {
		a.fail(w, ErrConflict)
		return
	}
	if err := store.ArchiveTest(r.Context(), id); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
