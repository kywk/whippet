package httpapi

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	"github.com/whippet/whippet/services/server/internal/core"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

type workspaceManagementService interface {
	ManagedWorkspaces(context.Context, core.SiteRole, string, string, int) ([]workspacedomain.Summary, *string, error)
	ManagedWorkspace(context.Context, string, core.SiteRole) (workspacedomain.ManagedWorkspace, error)
	RenameManagedWorkspace(context.Context, core.Actor, string, int, string) (workspacedomain.ManagedWorkspace, error)
	ArchiveWorkspace(context.Context, core.Actor, string, int, string) (workspacedomain.ManagedWorkspace, error)
	RestoreWorkspace(context.Context, core.Actor, string, int) (workspacedomain.ManagedWorkspace, error)
}

const managementJSONLimit = 16 << 10

func (a *API) listManagedWorkspaces(w http.ResponseWriter, r *http.Request) {
	state, after, limit, err := managedWorkspaceFilter(r.URL.RawQuery)
	if err != nil {
		a.fail(w, err)
		return
	}
	service := a.services.WorkspaceManagement
	if service == nil {
		a.fail(w, core.ErrConflict)
		return
	}
	ctx := r.Context()
	items, next, err := service.ManagedWorkspaces(ctx, core.ActorFromContext(ctx).User.Role, state, after, limit)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "nextAfter": next})
}

func managedWorkspaceFilter(raw string) (state, after string, limit int, err error) {
	values, err := url.ParseQuery(raw)
	if err != nil {
		return "", "", 0, core.ErrInvalid
	}
	state, limit = "all", 50
	for key, value := range values {
		if len(value) != 1 {
			return "", "", 0, core.ErrInvalid
		}
		switch key {
		case "state":
			state = value[0]
			switch state {
			case "all", "active", "archiving", "archived":
			default:
				return "", "", 0, core.ErrInvalid
			}
		case "after":
			after = value[0]
			if !core.ValidID(after) {
				return "", "", 0, core.ErrInvalid
			}
		case "limit":
			limit, err = strconv.Atoi(value[0])
			if err != nil || limit < 1 || limit > 100 {
				return "", "", 0, core.ErrInvalid
			}
		default:
			return "", "", 0, core.ErrInvalid
		}
	}
	return state, after, limit, nil
}

func (a *API) managedWorkspace(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	service := a.services.WorkspaceManagement
	if service == nil {
		a.fail(w, core.ErrConflict)
		return
	}
	ctx := r.Context()
	item, err := service.ManagedWorkspace(ctx, id, core.ActorFromContext(ctx).User.Role)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (a *API) renameWorkspaceHTTP(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	service := a.services.WorkspaceManagement
	if service == nil {
		a.fail(w, core.ErrConflict)
		return
	}
	var body struct {
		Revision int    `json:"revision"`
		Name     string `json:"name"`
	}
	ctx := r.Context()
	actor := core.ActorFromContext(ctx)
	if err := decodeManagementBody(w, r, &body, managementJSONLimit, false); err != nil {
		a.failManagement(w, r, actor, err)
		return
	}
	item, err := service.RenameManagedWorkspace(ctx, actor, id, body.Revision, body.Name)
	if err != nil {
		a.failManagement(w, r, actor, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (a *API) archiveWorkspaceHTTP(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	service := a.services.WorkspaceManagement
	if service == nil {
		a.fail(w, core.ErrConflict)
		return
	}
	var body struct {
		Revision int    `json:"revision"`
		Mode     string `json:"mode"`
	}
	ctx := r.Context()
	actor := core.ActorFromContext(ctx)
	if err := decodeManagementBody(w, r, &body, managementJSONLimit, false); err != nil {
		a.failManagement(w, r, actor, err)
		return
	}
	item, err := service.ArchiveWorkspace(ctx, actor, id, body.Revision, body.Mode)
	if err != nil {
		a.failManagement(w, r, actor, err)
		return
	}
	if a.engine != nil {
		a.engine.Wake()
	}
	status := http.StatusOK
	if item.Workspace.Management.State == workspacedomain.Archiving {
		status = http.StatusAccepted
	}
	writeJSON(w, status, item)
}

func (a *API) restoreWorkspaceHTTP(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	service := a.services.WorkspaceManagement
	if service == nil {
		a.fail(w, core.ErrConflict)
		return
	}
	var body struct {
		Revision int `json:"revision"`
	}
	ctx := r.Context()
	actor := core.ActorFromContext(ctx)
	if err := decodeManagementBody(w, r, &body, managementJSONLimit, false); err != nil {
		a.failManagement(w, r, actor, err)
		return
	}
	item, err := service.RestoreWorkspace(ctx, actor, id, body.Revision)
	if err != nil {
		a.failManagement(w, r, actor, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}
