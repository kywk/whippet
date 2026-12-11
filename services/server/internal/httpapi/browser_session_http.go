package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	browserdomain "github.com/whippet/whippet/services/server/internal/browser"
	"github.com/whippet/whippet/services/server/internal/core"
	nodedomain "github.com/whippet/whippet/services/server/internal/node"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

type browserSessionService interface {
	CheckWorkspace(context.Context, string) error
	BrowserSessions(context.Context, string, string, string) ([]browserdomain.BrowserSessionItem, error)
	ResolveBrowserSessionCredentials(context.Context, string, string, string, string, string) (browserdomain.BrowserSessionCredentials, error)
	ResolveBrowserSessionAccountCredentials(context.Context, string, string, string, string, string, string, string) (browserdomain.BrowserSessionAccountCredentials, error)
}

func (a *API) listBrowserSessions(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if a.adminToken == "" {
		writeError(w, http.StatusServiceUnavailable, "disabled", "MCP is disabled")
		return
	}
	workspace, ok := a.id(w, r)
	if !ok {
		return
	}
	if a.services.BrowserSessions == nil || a.engine == nil {
		a.fail(w, core.ErrConflict)
		return
	}
	manager, epoch, ready := a.engine.WorkspaceBrowserEndpoint(r.Context(), workspace)
	if !ready {
		if err := a.services.BrowserSessions.CheckWorkspace(r.Context(), workspace); err != nil {
			a.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": []browserdomain.BrowserSessionItem{}})
		return
	}
	items, err := a.services.BrowserSessions.BrowserSessions(r.Context(), workspace, manager, epoch)
	if err != nil {
		a.fail(w, err)
		return
	}
	// The Manager may have reconnected while the database query was running.
	currentManager, currentEpoch, current := a.engine.ReadyManager(manager)
	if !current || currentManager != manager || currentEpoch != epoch {
		items = []browserdomain.BrowserSessionItem{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (a *API) resolveBrowserSessionCredentials(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if a.adminToken == "" {
		writeError(w, http.StatusServiceUnavailable, "disabled", "MCP is disabled")
		return
	}
	if r.TLS == nil {
		writeError(w, http.StatusBadRequest, "protected_transport_required", "Manager credential resolution requires TLS")
		return
	}
	sessionID, leaseID := r.PathValue("sessionId"), r.PathValue("leaseId")
	if !core.ValidID(sessionID) || !core.ValidID(leaseID) {
		a.fail(w, core.ErrInvalid)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if err != nil || core.StrictJSONNoDuplicates(raw) != nil {
		a.fail(w, core.ErrInvalid)
		return
	}
	var request struct {
		RoleID       string `json:"roleId"`
		CallID       string `json:"callId"`
		AccountID    string `json:"accountId"`
		TargetOrigin string `json:"targetOrigin"`
	}
	switch {
	case core.RequiredJSONFields(raw, "roleId"):
		if json.Unmarshal(raw, &request) != nil || !core.ValidID(request.RoleID) {
			a.fail(w, core.ErrInvalid)
			return
		}
	case core.RequiredJSONFields(raw, "callId", "accountId", "targetOrigin"):
		if json.Unmarshal(raw, &request) != nil || !core.ValidID(request.CallID) || !core.ValidID(request.AccountID) {
			a.fail(w, core.ErrInvalid)
			return
		}
		target, parseErr := workspacedomain.NormalizeOrigin(request.TargetOrigin)
		if parseErr != nil {
			a.fail(w, core.ErrInvalid)
			return
		}
		request.TargetOrigin, request.AccountID = target, strings.ToLower(request.AccountID)
	default:
		a.fail(w, core.ErrInvalid)
		return
	}
	if a.services.BrowserSessions == nil || a.engine == nil {
		a.fail(w, workspacedomain.ErrCredentialUnavailable)
		return
	}
	node := nodedomain.PrincipalFromContext(r.Context())
	manager, epoch, ready := a.engine.ReadyManager(node.ID)
	if !ready {
		a.fail(w, workspacedomain.ErrCredentialUnavailable)
		return
	}
	var value any
	if request.RoleID != "" {
		value, err = a.services.BrowserSessions.ResolveBrowserSessionCredentials(r.Context(), manager, epoch, sessionID, leaseID, request.RoleID)
	} else {
		value, err = a.services.BrowserSessions.ResolveBrowserSessionAccountCredentials(r.Context(), manager, epoch, sessionID, leaseID, request.CallID, request.AccountID, request.TargetOrigin)
	}
	if err != nil {
		a.fail(w, err)
		return
	}
	currentManager, currentEpoch, current := a.engine.ReadyManager(node.ID)
	if !current || currentManager != manager || currentEpoch != epoch {
		a.fail(w, workspacedomain.ErrCredentialUnavailable)
		return
	}
	writeJSON(w, http.StatusOK, value)
}
