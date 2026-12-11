package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"unicode/utf8"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/corgi"
	nodedomain "github.com/whippet/whippet/services/server/internal/node"
)

const corgiModelFrameLimit = 1 << 20

type corgiRoutes interface {
	ReadRoute(context.Context, string) (corgi.Route, error)
	ChangeRoute(context.Context, core.Actor, string, corgi.RouteUpdate) (corgi.Route, error)
}

type corgiWorker interface {
	ManagerID() string
	CallWorker(context.Context, string, string, string, string, corgi.WorkerRequest) (json.RawMessage, error)
	CheckWorker(context.Context, string, string, string) error
}

func (a *API) gatewayRouting(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	gateway := a.services.CorgiRoutes
	if gateway == nil {
		a.fail(w, corgi.ErrUnavailable)
		return
	}
	if !core.ValidID(r.PathValue("id")) {
		a.fail(w, core.ErrInvalid)
		return
	}
	ctx, workspace := r.Context(), r.PathValue("id")
	var route corgi.Route
	var err error
	if r.Method == http.MethodGet {
		route, err = gateway.ReadRoute(ctx, workspace)
	} else {
		var args corgi.RouteUpdate
		args.Fields, err = readManagementBody(w, r, &args)
		if err != nil || args.CorgiWorkspaceID == nil && args.Fields["corgiWorkspaceId"] != nil ||
			args.CorgiProjectID == nil && args.Fields["corgiProjectId"] != nil ||
			args.ProjectKey == nil && args.Fields["projectKey"] != nil {
			a.fail(w, core.ErrInvalid)
			return
		}
		route, err = gateway.ChangeRoute(ctx, core.ActorFromContext(ctx), workspace, args)
	}
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, route)
}

func (a *API) gatewayWorkerCall(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	gateway := a.services.CorgiWorker
	if gateway == nil || gateway.ManagerID() == "" || r.TLS == nil || a.engine == nil {
		a.fail(w, core.ErrNotFound)
		return
	}
	run, attempt := r.PathValue("id"), r.PathValue("attemptId")
	operation := r.PathValue("operation")
	if !core.ValidID(run) || !core.ValidID(attempt) || operation != "model" && operation != "tool-grant" {
		a.fail(w, core.ErrNotFound)
		return
	}
	node := nodedomain.PrincipalFromContext(r.Context())
	manager, epoch, ready := a.engine.ReadyManager(node.ID)
	if !ready || manager != gateway.ManagerID() || node.ID != manager {
		a.fail(w, core.ErrNotFound)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, corgiModelFrameLimit))
	if err != nil || !utf8.Valid(raw) || core.StrictJSONNoDuplicates(raw) != nil {
		a.fail(w, core.ErrInvalid)
		return
	}
	var body corgi.WorkerRequest
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&body) != nil || decoder.Decode(new(any)) != io.EOF || !core.ValidID(body.RequestID) {
		a.fail(w, core.ErrInvalid)
		return
	}
	ctx := r.Context()
	result, err := gateway.CallWorker(ctx, run, attempt, manager, operation, body)
	if err != nil {
		a.fail(w, err)
		return
	}
	if current, currentEpoch, ready := a.engine.ReadyManager(node.ID); !ready || current != manager || currentEpoch != epoch {
		a.fail(w, core.ErrNotFound)
		return
	}
	if err = gateway.CheckWorker(ctx, run, attempt, manager); err != nil {
		a.fail(w, core.ErrNotFound)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
