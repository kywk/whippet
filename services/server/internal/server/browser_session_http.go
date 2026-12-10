package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

type browserSessionService interface {
	CheckWorkspace(context.Context, string) error
	BrowserSessions(context.Context, string, string, string) ([]BrowserSessionItem, error)
	ResolveBrowserSessionCredentials(context.Context, string, string, string, string, string) (BrowserSessionCredentials, error)
	ResolveBrowserSessionAccountCredentials(context.Context, string, string, string, string, string, string, string) (BrowserSessionAccountCredentials, error)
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
	if a.browserSessions == nil || a.engine == nil {
		a.fail(w, ErrConflict)
		return
	}
	manager, epoch, ready := a.engine.workspaceBrowserEndpoint(r.Context(), workspace)
	if !ready {
		if err := a.browserSessions.CheckWorkspace(r.Context(), workspace); err != nil {
			a.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": []BrowserSessionItem{}})
		return
	}
	items, err := a.browserSessions.BrowserSessions(r.Context(), workspace, manager, epoch)
	if err != nil {
		a.fail(w, err)
		return
	}
	// The Manager may have reconnected while the database query was running.
	currentManager, currentEpoch, current := a.engine.credentialManager(manager)
	if !current || currentManager != manager || currentEpoch != epoch {
		items = []BrowserSessionItem{}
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
	if !ValidID(sessionID) || !ValidID(leaseID) {
		a.fail(w, ErrInvalid)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if err != nil || strictJSONNoDuplicates(raw) != nil {
		a.fail(w, ErrInvalid)
		return
	}
	var request struct {
		RoleID       string `json:"roleId"`
		CallID       string `json:"callId"`
		AccountID    string `json:"accountId"`
		TargetOrigin string `json:"targetOrigin"`
	}
	switch {
	case requiredJSONFields(raw, "roleId"):
		if json.Unmarshal(raw, &request) != nil || !ValidID(request.RoleID) {
			a.fail(w, ErrInvalid)
			return
		}
	case requiredJSONFields(raw, "callId", "accountId", "targetOrigin"):
		if json.Unmarshal(raw, &request) != nil || !ValidID(request.CallID) || !ValidID(request.AccountID) {
			a.fail(w, ErrInvalid)
			return
		}
		target, parseErr := workspacedomain.NormalizeOrigin(request.TargetOrigin)
		if parseErr != nil {
			a.fail(w, ErrInvalid)
			return
		}
		request.TargetOrigin, request.AccountID = target, strings.ToLower(request.AccountID)
	default:
		a.fail(w, ErrInvalid)
		return
	}
	if a.browserSessions == nil || a.engine == nil {
		a.fail(w, ErrCredentialUnavailable)
		return
	}
	node := nodeFromContext(r.Context())
	manager, epoch, ready := a.engine.credentialManager(node.ID)
	if !ready {
		a.fail(w, ErrCredentialUnavailable)
		return
	}
	var value any
	if request.RoleID != "" {
		value, err = a.browserSessions.ResolveBrowserSessionCredentials(r.Context(), manager, epoch, sessionID, leaseID, request.RoleID)
	} else {
		value, err = a.browserSessions.ResolveBrowserSessionAccountCredentials(r.Context(), manager, epoch, sessionID, leaseID, request.CallID, request.AccountID, request.TargetOrigin)
	}
	if err != nil {
		a.fail(w, err)
		return
	}
	currentManager, currentEpoch, current := a.engine.credentialManager(node.ID)
	if !current || currentManager != manager || currentEpoch != epoch {
		a.fail(w, ErrCredentialUnavailable)
		return
	}
	writeJSON(w, http.StatusOK, value)
}
