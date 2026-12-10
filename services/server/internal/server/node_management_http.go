package server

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
)

const managementBodyLimit = core.ManagementBodyLimit

func decodeManagementJSON(raw []byte, dst any) error { return core.DecodeManagementJSON(raw, dst) }

func readManagementBody(w http.ResponseWriter, r *http.Request, dst any) (map[string]json.RawMessage, error) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, managementBodyLimit))
	if err != nil || decodeManagementJSON(raw, dst) != nil {
		return nil, ErrInvalid
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return nil, ErrInvalid
	}
	return fields, nil
}

func managementPageQuery(r *http.Request, optional ...string) (after string, limit int, err error) {
	query := r.URL.Query()
	for key, values := range query {
		if len(values) != 1 || key != "after" && key != "limit" && !slices.Contains(optional, key) {
			return "", 0, ErrInvalid
		}
	}
	limit = 50
	if query.Has("limit") {
		limit, err = strconv.Atoi(query.Get("limit"))
		if err != nil || limit < 1 || limit > 100 {
			return "", 0, ErrInvalid
		}
	}
	return query.Get("after"), limit, nil
}

func writeManagementError(w http.ResponseWriter, err error) bool {
	var code managementError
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
	case errManagementArchiving:
		message = "工作區封存中，暫停接受新工作。"
	case errManagementArchived:
		message = "工作區已封存。"
	case errManagementNotReady:
		message = "所選 Agent 尚未就緒。"
	case errManagementBusy:
		message = "請等候既有工作完成並確認資源回收。"
	case errManagementIdempotency:
		message = "相同請求識別已用於另一組輸入。"
	case errManagementAction:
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

type managementAPIHandler func(http.ResponseWriter, *http.Request, nodeManagement, platformActor)

func (a *API) registerManagementRoutes(mux *http.ServeMux) {
	handle := func(pattern string, next managementAPIHandler) {
		mux.Handle(pattern, boundedRequest(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			actor, _, ok := a.authenticatePlatform(w, r, false)
			if !ok {
				return
			}
			if actor.user.Role != superAdmin {
				a.failNodeManagement(w, r, actor, errForbidden)
				return
			}
			if a.nodes == nil {
				a.fail(w, ErrConflict)
				return
			}
			next(w, r, a.nodes, actor)
		})))
	}
	handle("GET /api/admin/managers", a.managementResources)
	handle("GET /api/admin/managers/{resourceId}", a.managementResource)
	handle("POST /api/admin/managers/{resourceId}/actions/{action}", a.managementResourceAction)
}

func (a *API) failNodeManagement(w http.ResponseWriter, r *http.Request, actor platformActor, err error) {
	if a.nodes != nil && browserWrite(r.Method) {
		outcome, code := "denied", "internal_error"
		var siteError managementError
		switch {
		case errors.As(err, &siteError):
			code = string(siteError)
		case errors.Is(err, errForbidden):
			code = "forbidden"
		case errors.Is(err, ErrInvalid):
			code = "invalid_request"
		case errors.Is(err, ErrNotFound):
			code = "not_found"
		case errors.Is(err, ErrConflict):
			code = "conflict"
		case errors.Is(err, ErrCredentialUnavailable):
			code = "credential_unavailable"
		case errors.Is(err, ErrSecretsUnavailable):
			outcome, code = "failed", "secrets_unavailable"
		default:
			outcome = "failed"
		}
		if err := a.nodes.AuditDenied(withActor(r.Context(), actor), r.PathValue("resourceId"), outcome, code); err != nil {
			a.log.Error("Manager audit failed", "action", "resource_action", "code", code)
		}
	}
	a.fail(w, err)
}

func (a *API) managementResources(w http.ResponseWriter, r *http.Request, nodes nodeManagement, _ platformActor) {
	after, limit, err := managementPageQuery(r)
	if after != "" {
		_, _, ok := node.ResourceID(after)
		if !ok {
			err = ErrInvalid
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

func (a *API) managementResource(w http.ResponseWriter, r *http.Request, nodes nodeManagement, _ platformActor) {
	if len(r.URL.Query()) != 0 {
		a.fail(w, ErrInvalid)
		return
	}
	item, err := nodes.Resource(r.Context(), r.PathValue("resourceId"))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (a *API) managementResourceAction(w http.ResponseWriter, r *http.Request, nodes nodeManagement, actor platformActor) {
	resource, action := r.PathValue("resourceId"), r.PathValue("action")
	source, id, valid := node.ResourceID(resource)
	if !valid {
		a.failNodeManagement(w, r, actor, ErrInvalid)
		return
	}
	if source != "manager" {
		a.fail(w, ErrNotFound)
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

func (a *API) changeManagementManager(w http.ResponseWriter, r *http.Request, nodes nodeManagement, actor platformActor, id, action string) error {
	var request struct {
		Revision   int      `json:"revision"`
		Workspaces []string `json:"workspaceIds"`
	}
	keys, err := readManagementBody(w, r, &request)
	if err != nil || request.Revision < 1 {
		return ErrInvalid
	}
	switch action {
	case "assign":
		if keys["workspaceIds"] == nil || len(request.Workspaces) > 100 || request.Workspaces != nil && len(request.Workspaces) == 0 {
			return ErrInvalid
		}
		for i, id := range request.Workspaces {
			if !ValidID(id) {
				return ErrInvalid
			}
			request.Workspaces[i] = strings.ToLower(id)
		}
		slices.Sort(request.Workspaces)
		for i := 1; i < len(request.Workspaces); i++ {
			if request.Workspaces[i] == request.Workspaces[i-1] {
				return ErrInvalid
			}
		}
	case "pause_dispatch", "resume_dispatch", "drain_remove":
		if len(keys) != 1 {
			return ErrInvalid
		}
	default:
		return errManagementAction
	}
	return nodes.ChangeManager(withActor(r.Context(), actor), id, action, request.Revision, request.Workspaces)
}

func (a *API) wakeManagement(r *http.Request) {
	if a.engine != nil {
		a.engine.RefreshLive(r.Context())
		a.engine.Wake()
	}
}
