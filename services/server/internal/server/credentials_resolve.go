package server

import workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

func (e *Engine) credentialManager(id string) (string, string, bool) {
	return e.ReadyManager(id)
}

func (a *API) resolveCredentials(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.TLS == nil {
		writeError(w, 400, "protected_transport_required", "Manager credential resolution requires TLS")
		return
	}
	id, attempt := r.PathValue("id"), r.PathValue("attemptId")
	if !ValidID(id) || !ValidID(attempt) {
		a.fail(w, ErrInvalid)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if err != nil || strictJSONNoDuplicates(raw) != nil {
		a.fail(w, ErrInvalid)
		return
	}
	var account AccountCredentialRequest
	var roleRequest CredentialRequest
	switch {
	case requiredJSONFields(raw, "accountId", "targetOrigin", "secretRef", "secretVersion"):
		if json.Unmarshal(raw, &account) != nil || !ValidID(account.AccountID) || !ValidID(account.SecretRef) || account.SecretVersion < 1 {
			a.fail(w, ErrInvalid)
			return
		}
		target, err := workspacedomain.NormalizeOrigin(account.TargetOrigin)
		if err != nil {
			a.fail(w, ErrInvalid)
			return
		}
		account.TargetOrigin, account.AccountID = target, strings.ToLower(account.AccountID)
		account.SecretRef = strings.ToLower(account.SecretRef)
	case requiredJSONFields(raw, "roleId", "secretRef", "secretVersion"):
		if json.Unmarshal(raw, &roleRequest) != nil || !ValidID(roleRequest.RoleID) || !ValidID(roleRequest.SecretRef) || roleRequest.SecretVersion < 1 {
			a.fail(w, ErrInvalid)
			return
		}
	default:
		a.fail(w, ErrInvalid)
		return
	}
	if a.engine == nil {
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
	if account.AccountID != "" {
		service, ok := a.store.(interface {
			ResolveRunAccountCredentials(context.Context, string, string, string, AccountCredentialRequest) (AccountCredentialResolution, error)
		})
		if !ok {
			a.fail(w, ErrCredentialUnavailable)
			return
		}
		value, err = service.ResolveRunAccountCredentials(r.Context(), manager, id, attempt, account)
	} else {
		value, err = a.store.ResolveWorkspaceCredentials(r.Context(), manager, id, attempt, roleRequest)
	}
	if err != nil {
		a.fail(w, err)
		return
	}
	current, currentEpoch, ready := a.engine.credentialManager(node.ID)
	if !ready || manager != current || epoch != currentEpoch {
		a.fail(w, ErrCredentialUnavailable)
		return
	}
	writeJSON(w, 200, value)
}
