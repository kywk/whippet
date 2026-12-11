package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/whippet/whippet/services/server/internal/core"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

type workspaceLoginService interface {
	ChangeProposalCredentials(context.Context, string, string, string, int, int, *workspacedomain.CredentialValues) (workspacedomain.AccountCredentialStatus, error)
	QueueWorkspaceLogin(context.Context, string, string, workspacedomain.WorkspaceLoginRequest) (rundomain.Run, error)
	PatchTestAccount(context.Context, string, string, workspacedomain.TestAccountPatch) (workspacedomain.Workspace, error)
}

func readWorkspaceLoginBody(w http.ResponseWriter, r *http.Request, dst any, keys ...string) error {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if err != nil || !utf8.Valid(raw) || core.StrictJSONNoDuplicates(raw) != nil || !core.RequiredJSONFields(raw, keys...) || json.Unmarshal(raw, dst) != nil {
		return core.ErrInvalid
	}
	return nil
}

func (a *API) workspaceProposalCredentials(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	workspace, ok := a.id(w, r)
	if !ok {
		return
	}
	proposalID, accountID := r.PathValue("proposalId"), strings.ToLower(r.PathValue("accountId"))
	if !core.ValidID(proposalID) || !core.ValidID(accountID) {
		a.fail(w, core.ErrInvalid)
		return
	}
	if !protectedCredentialTransport(r) {
		writeError(w, 400, "protected_transport_required", "credentials require HTTPS or a direct loopback connection")
		return
	}
	service := a.services.WorkspaceLogin
	if service == nil {
		a.fail(w, workspacedomain.ErrSecretsUnavailable)
		return
	}
	var request struct {
		BaseRevision int    `json:"baseRevision"`
		Expected     int    `json:"expectedSecretVersion"`
		Username     string `json:"username"`
		Password     string `json:"password"`
		Confirmed    bool   `json:"confirmed"`
	}
	var values *workspacedomain.CredentialValues
	if r.Method == http.MethodPut {
		if err := readWorkspaceLoginBody(w, r, &request, "baseRevision", "expectedSecretVersion", "username", "password"); err != nil {
			a.fail(w, err)
			return
		}
		values = &workspacedomain.CredentialValues{Username: request.Username, Password: request.Password}
	} else {
		if err := readWorkspaceLoginBody(w, r, &request, "baseRevision", "expectedSecretVersion", "confirmed"); err != nil || !request.Confirmed {
			a.fail(w, core.ErrInvalid)
			return
		}
	}
	if request.BaseRevision < 1 || request.Expected < 0 {
		a.fail(w, core.ErrInvalid)
		return
	}
	status, err := service.ChangeProposalCredentials(r.Context(), workspace, proposalID, accountID, request.BaseRevision, request.Expected, values)
	if err != nil {
		a.fail(w, err)
		return
	}
	a.engine.Wake()
	writeJSON(w, 200, status)
}

func (a *API) verifyWorkspaceLogin(w http.ResponseWriter, r *http.Request) {
	workspace, ok := a.id(w, r)
	if !ok {
		return
	}
	proposalID := r.PathValue("proposalId")
	var request workspacedomain.WorkspaceLoginRequest
	if !core.ValidID(proposalID) || readWorkspaceLoginBody(w, r, &request, "baseRevision", "requestId", "accountId", "targetOrigin") != nil {
		a.fail(w, core.ErrInvalid)
		return
	}
	service := a.services.WorkspaceLogin
	if service == nil {
		a.fail(w, workspacedomain.ErrSecurityUnavailable)
		return
	}
	run, err := service.QueueWorkspaceLogin(r.Context(), workspace, proposalID, request)
	if err != nil {
		a.fail(w, err)
		return
	}
	a.engine.Wake()
	writeJSON(w, 202, map[string]rundomain.Run{"run": run})
}

func (a *API) patchWorkspaceTestAccount(w http.ResponseWriter, r *http.Request) {
	workspace, ok := a.id(w, r)
	if !ok {
		return
	}
	accountID := strings.ToLower(r.PathValue("accountId"))
	var request workspacedomain.TestAccountPatch
	if !core.ValidID(accountID) || readWorkspaceLoginBody(w, r, &request, "revision", "name", "role", "purpose") != nil {
		a.fail(w, core.ErrInvalid)
		return
	}
	service := a.services.WorkspaceLogin
	if service == nil {
		a.fail(w, core.ErrNotFound)
		return
	}
	item, err := service.PatchTestAccount(r.Context(), workspace, accountID, request)
	if err != nil {
		a.fail(w, err)
		return
	}
	a.engine.Wake()
	writeJSON(w, 200, workspacedomain.Present(item, core.WorkspaceGrantFromContext(r.Context()).Permissions))
}
