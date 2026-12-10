package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"unicode/utf8"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/corgi"
)

const corgiModelFrameLimit = 1 << 20

type corgiRoutes interface {
	ReadCorgiRoute(context.Context, string) (corgi.Route, error)
	ChangeCorgiRoute(context.Context, core.Actor, string, corgi.RouteUpdate) (corgi.Route, error)
}

type corgiWorker interface {
	CorgiManagerID() string
	CallCorgiWorker(context.Context, string, string, string, string, corgi.WorkerRequest) (json.RawMessage, error)
	CheckCorgiWorker(context.Context, string, string, string) error
}

func (a *API) gatewayRouting(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	gateway, ok := a.store.(corgiRoutes)
	if !ok {
		a.fail(w, errGatewayUnavailable)
		return
	}
	if !ValidID(r.PathValue("id")) {
		a.fail(w, ErrInvalid)
		return
	}
	ctx, workspace := r.Context(), r.PathValue("id")
	var route corgi.Route
	var err error
	if r.Method == http.MethodGet {
		route, err = gateway.ReadCorgiRoute(ctx, workspace)
	} else {
		var args corgi.RouteUpdate
		args.Fields, err = readManagementBody(w, r, &args)
		if err != nil || args.CorgiWorkspaceID == nil && args.Fields["corgiWorkspaceId"] != nil ||
			args.CorgiProjectID == nil && args.Fields["corgiProjectId"] != nil ||
			args.ProjectKey == nil && args.Fields["projectKey"] != nil {
			a.fail(w, ErrInvalid)
			return
		}
		route, err = gateway.ChangeCorgiRoute(ctx, actorFromContext(ctx).identity(), workspace, args)
	}
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, route)
}

func (a *API) gatewayWorkerCall(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	gateway, ok := a.store.(corgiWorker)
	if !ok || gateway.CorgiManagerID() == "" || r.TLS == nil || a.engine == nil {
		a.fail(w, ErrNotFound)
		return
	}
	run, attempt := r.PathValue("id"), r.PathValue("attemptId")
	operation := r.PathValue("operation")
	if !ValidID(run) || !ValidID(attempt) || operation != "model" && operation != "tool-grant" {
		a.fail(w, ErrNotFound)
		return
	}
	node := nodeFromContext(r.Context())
	manager, epoch, ready := a.engine.credentialManager(node.ID)
	if !ready || manager != gateway.CorgiManagerID() || node.ID != manager {
		a.fail(w, ErrNotFound)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, corgiModelFrameLimit))
	if err != nil || !utf8.Valid(raw) || core.StrictJSONNoDuplicates(raw) != nil {
		a.fail(w, ErrInvalid)
		return
	}
	var body corgi.WorkerRequest
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&body) != nil || decoder.Decode(new(any)) != io.EOF || !ValidID(body.RequestID) {
		a.fail(w, ErrInvalid)
		return
	}
	ctx := r.Context()
	result, err := gateway.CallCorgiWorker(ctx, run, attempt, manager, operation, body)
	if err != nil {
		a.fail(w, err)
		return
	}
	if current, currentEpoch, ready := a.engine.credentialManager(node.ID); !ready || current != manager || currentEpoch != epoch {
		a.fail(w, ErrNotFound)
		return
	}
	if err = gateway.CheckCorgiWorker(ctx, run, attempt, manager); err != nil {
		a.fail(w, ErrNotFound)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
