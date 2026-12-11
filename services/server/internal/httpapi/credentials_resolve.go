package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/whippet/whippet/services/server/internal/core"
	nodedomain "github.com/whippet/whippet/services/server/internal/node"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func (a *API) resolveCredentials(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.TLS == nil {
		writeError(w, 400, "protected_transport_required", "Manager credential resolution requires TLS")
		return
	}
	id, attempt := r.PathValue("id"), r.PathValue("attemptId")
	if !core.ValidID(id) || !core.ValidID(attempt) {
		a.fail(w, core.ErrInvalid)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if err != nil || core.StrictJSONNoDuplicates(raw) != nil {
		a.fail(w, core.ErrInvalid)
		return
	}
	var account workspacedomain.AccountCredentialRequest
	var roleRequest workspacedomain.CredentialRequest
	switch {
	case core.RequiredJSONFields(raw, "accountId", "targetOrigin", "secretRef", "secretVersion"):
		if json.Unmarshal(raw, &account) != nil || !core.ValidID(account.AccountID) || !core.ValidID(account.SecretRef) || account.SecretVersion < 1 {
			a.fail(w, core.ErrInvalid)
			return
		}
		target, err := workspacedomain.NormalizeOrigin(account.TargetOrigin)
		if err != nil {
			a.fail(w, core.ErrInvalid)
			return
		}
		account.TargetOrigin, account.AccountID = target, strings.ToLower(account.AccountID)
		account.SecretRef = strings.ToLower(account.SecretRef)
	case core.RequiredJSONFields(raw, "roleId", "secretRef", "secretVersion"):
		if json.Unmarshal(raw, &roleRequest) != nil || !core.ValidID(roleRequest.RoleID) || !core.ValidID(roleRequest.SecretRef) || roleRequest.SecretVersion < 1 {
			a.fail(w, core.ErrInvalid)
			return
		}
	default:
		a.fail(w, core.ErrInvalid)
		return
	}
	if a.engine == nil {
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
	if account.AccountID != "" {
		service := a.services.AccountCredentials
		if service == nil {
			a.fail(w, workspacedomain.ErrCredentialUnavailable)
			return
		}
		value, err = service.ResolveRunAccountCredentials(r.Context(), manager, id, attempt, account)
	} else {
		value, err = a.services.Workspace.ResolveWorkspaceCredentials(r.Context(), manager, id, attempt, roleRequest)
	}
	if err != nil {
		a.fail(w, err)
		return
	}
	current, currentEpoch, ready := a.engine.ReadyManager(node.ID)
	if !ready || manager != current || epoch != currentEpoch {
		a.fail(w, workspacedomain.ErrCredentialUnavailable)
		return
	}
	writeJSON(w, 200, value)
}
