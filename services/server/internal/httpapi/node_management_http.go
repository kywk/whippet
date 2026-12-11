package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/node"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

const managementBodyLimit = core.ManagementBodyLimit

func decodeManagementJSON(raw []byte, dst any) error { return core.DecodeManagementJSON(raw, dst) }

func readManagementBody(w http.ResponseWriter, r *http.Request, dst any) (map[string]json.RawMessage, error) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, managementBodyLimit))
	if err != nil || decodeManagementJSON(raw, dst) != nil {
		return nil, core.ErrInvalid
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return nil, core.ErrInvalid
	}
	return fields, nil
}

func managementPageQuery(r *http.Request, optional ...string) (after string, limit int, err error) {
	query := r.URL.Query()
	for key, values := range query {
		if len(values) != 1 || key != "after" && key != "limit" && !slices.Contains(optional, key) {
			return "", 0, core.ErrInvalid
		}
	}
	limit = 50
	if query.Has("limit") {
		limit, err = strconv.Atoi(query.Get("limit"))
		if err != nil || limit < 1 || limit > 100 {
			return "", 0, core.ErrInvalid
		}
	}
	return query.Get("after"), limit, nil
}

func writeManagementError(w http.ResponseWriter, err error) bool {
	var code core.ManagementError
	if !errors.As(err, &code) {
		return false
	}
	status := http.StatusConflict
	message := "資源狀態已改變，請重新載入。"
	switch code {
	case errManagementUnsupported:
		status, message = http.StatusUnprocessableEntity, "執行端不支援這組設定。"
	case errManagementTransport:
		status, message = http.StatusBadRequest, "憑證操作需要 HTTPS 或直接 loopback 連線。"
	case errManagementDisabled:
		status, message = http.StatusServiceUnavailable, "MCP 尚未啟用。"
	case workspacedomain.ErrManagementArchiving:
		message = "工作區封存中，暫停接受新工作。"
	case workspacedomain.ErrManagementArchived:
		message = "工作區已封存。"
	case core.ErrManagementNotReady:
		message = "所選 Agent 尚未就緒。"
	case node.ErrManagementBusy:
		message = "請等候既有工作完成並確認資源回收。"
	case errManagementIdempotency:
		message = "相同請求識別已用於另一組輸入。"
	case node.ErrManagementAction:
		message = "此資源不支援該操作。"
	}
	writeError(w, status, string(code), message)
	return true
}

type nodeManagement interface {
	Resources(context.Context, string, int) (node.ResourcePage, error)
	Resource(context.Context, string) (node.Resource, error)
	ChangeManager(context.Context, string, string, int, []string) error
	AuditDenied(context.Context, string, string, string) error
}

type managementAPIHandler func(http.ResponseWriter, *http.Request, nodeManagement, core.Actor)

func (a *API) registerManagementRoutes(mux *http.ServeMux) {
	handle := func(pattern string, next managementAPIHandler) {
		mux.Handle(pattern, boundedRequest(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			actor, _, ok := a.authenticatePlatform(w, r, false)
			if !ok {
				return
			}
			if actor.User.Role != core.SuperAdmin {
				a.failNodeManagement(w, r, actor, core.ErrForbidden)
				return
			}
			if a.services.Nodes == nil {
				a.fail(w, core.ErrConflict)
				return
			}
			next(w, r, a.services.Nodes, actor)
		})))
	}
	handle("GET /api/admin/managers", a.managementResources)
	handle("GET /api/admin/managers/{resourceId}", a.managementResource)
	handle("POST /api/admin/managers/{resourceId}/actions/{action}", a.managementResourceAction)
}

func (a *API) failNodeManagement(w http.ResponseWriter, r *http.Request, actor core.Actor, err error) {
	if a.services.Nodes != nil && browserWrite(r.Method) {
		outcome, code := "denied", "internal_error"
		var siteError core.ManagementError
		switch {
		case errors.As(err, &siteError):
			code = string(siteError)
		case errors.Is(err, core.ErrForbidden):
			code = "forbidden"
		case errors.Is(err, core.ErrInvalid):
			code = "invalid_request"
		case errors.Is(err, core.ErrNotFound):
			code = "not_found"
		case errors.Is(err, core.ErrConflict):
			code = "conflict"
		case errors.Is(err, workspacedomain.ErrCredentialUnavailable):
			code = "credential_unavailable"
		case errors.Is(err, workspacedomain.ErrSecretsUnavailable):
			outcome, code = "failed", "secrets_unavailable"
		default:
			outcome = "failed"
		}
		if err := a.services.Nodes.AuditDenied(core.WithActor(r.Context(), actor), r.PathValue("resourceId"), outcome, code); err != nil {
			a.log.Error("Manager audit failed", "action", "resource_action", "code", code)
		}
	}
	a.fail(w, err)
}

func (a *API) managementResources(w http.ResponseWriter, r *http.Request, nodes nodeManagement, _ core.Actor) {
	after, limit, err := managementPageQuery(r)
	if after != "" {
		_, _, ok := node.ResourceID(after)
		if !ok {
			err = core.ErrInvalid
		}
	}
	if err != nil {
		a.fail(w, err)
		return
	}
	items, err := nodes.Resources(r.Context(), after, limit)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (a *API) managementResource(w http.ResponseWriter, r *http.Request, nodes nodeManagement, _ core.Actor) {
	if len(r.URL.Query()) != 0 {
		a.fail(w, core.ErrInvalid)
		return
	}
	item, err := nodes.Resource(r.Context(), r.PathValue("resourceId"))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (a *API) managementResourceAction(w http.ResponseWriter, r *http.Request, nodes nodeManagement, actor core.Actor) {
	resource, action := r.PathValue("resourceId"), r.PathValue("action")
	source, id, valid := node.ResourceID(resource)
	if !valid {
		a.failNodeManagement(w, r, actor, core.ErrInvalid)
		return
	}
	if source != "manager" {
		a.fail(w, core.ErrNotFound)
		return
	}
	err := a.changeManagementManager(w, r, nodes, actor, id, action)
	if err != nil {
		a.failNodeManagement(w, r, actor, err)
		return
	}
	a.wakeManagement(r)
	item, err := nodes.Resource(r.Context(), resource)
	if err != nil {
		a.fail(w, err)
		return
	}
	status := http.StatusOK
	if action == "drain_remove" && item.Control == "draining" {
		status = http.StatusAccepted
	}
	writeJSON(w, status, item)
}

func (a *API) changeManagementManager(w http.ResponseWriter, r *http.Request, nodes nodeManagement, actor core.Actor, id, action string) error {
	var request struct {
		Revision   int      `json:"revision"`
		Workspaces []string `json:"workspaceIds"`
	}
	keys, err := readManagementBody(w, r, &request)
	if err != nil || request.Revision < 1 {
		return core.ErrInvalid
	}
	switch action {
	case "assign":
		if keys["workspaceIds"] == nil || len(request.Workspaces) > 100 || request.Workspaces != nil && len(request.Workspaces) == 0 {
			return core.ErrInvalid
		}
		for i, id := range request.Workspaces {
			if !core.ValidID(id) {
				return core.ErrInvalid
			}
			request.Workspaces[i] = strings.ToLower(id)
		}
		slices.Sort(request.Workspaces)
		for i := 1; i < len(request.Workspaces); i++ {
			if request.Workspaces[i] == request.Workspaces[i-1] {
				return core.ErrInvalid
			}
		}
	case "pause_dispatch", "resume_dispatch", "drain_remove":
		if len(keys) != 1 {
			return core.ErrInvalid
		}
	default:
		return node.ErrManagementAction
	}
	return nodes.ChangeManager(core.WithActor(r.Context(), actor), id, action, request.Revision, request.Workspaces)
}

func (a *API) wakeManagement(r *http.Request) {
	if a.engine != nil {
		a.engine.RefreshLive(r.Context())
		a.engine.Wake()
	}
}
