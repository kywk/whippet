package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"

	"github.com/whippet/whippet/services/server/internal/core"
)

type agentTokenService interface {
	CreateAgentToken(context.Context, string, string) (core.AgentToken, string, error)
	AgentTokens(context.Context, string) ([]core.AgentToken, error)
	RevokeAgentToken(context.Context, string, string) error
}

func (a *API) createAgentToken(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	workspace, ok := a.id(w, r)
	if !ok {
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2048))
	if err != nil || core.StrictJSONNoDuplicates(raw) != nil {
		a.fail(w, core.ErrInvalid)
		return
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&body) != nil || decoder.Decode(new(any)) != io.EOF {
		a.fail(w, core.ErrInvalid)
		return
	}
	store := a.services.AgentTokens
	if store == nil {
		a.fail(w, core.ErrConflict)
		return
	}
	item, secret, err := store.CreateAgentToken(r.Context(), workspace, body.Name)
	if err != nil {
		a.failManagement(w, r, core.ActorFromContext(r.Context()), err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"token": secret, "agentToken": item})
}

func (a *API) listAgentTokens(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	workspace, ok := a.id(w, r)
	if !ok {
		return
	}
	store := a.services.AgentTokens
	if store == nil {
		a.fail(w, core.ErrConflict)
		return
	}
	items, err := store.AgentTokens(r.Context(), workspace)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (a *API) revokeAgentToken(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	workspace, ok := a.id(w, r)
	if !ok {
		return
	}
	id := r.PathValue("tokenId")
	if !core.ValidID(id) {
		a.fail(w, core.ErrInvalid)
		return
	}
	store := a.services.AgentTokens
	if store == nil {
		a.fail(w, core.ErrConflict)
		return
	}
	if err := store.RevokeAgentToken(r.Context(), workspace, id); err != nil {
		a.failManagement(w, r, core.ActorFromContext(r.Context()), err)
		return
	}
	if a.engine != nil {
		a.engine.RefreshLive(r.Context())
		a.engine.Wake()
	}
	w.WriteHeader(http.StatusNoContent)
}
