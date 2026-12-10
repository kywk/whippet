package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/whippet/whippet/services/server/internal/access/audit"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

type managementAuditAppender interface {
	AppendManagementAudit(context.Context, audit.Entry, string, *string) error
}

func (a *API) failManagement(w http.ResponseWriter, r *http.Request, actor platformActor, err error) {
	audits, ok := a.store.(managementAuditAppender)
	if !ok || actor.user.ID == "" {
		a.fail(w, err)
		return
	}
	id := r.PathValue("id")
	var workspace *string
	if ValidID(id) {
		workspace = &id
	}
	var entry audit.Entry
	switch r.Pattern {
	case "PATCH /api/users/{userId}/role":
		entry = platformAudit(actor, "set_site_role", "user", r.PathValue("userId"), nil)
	case "PUT /api/workspaces/{id}/members/{userId}":
		entry = platformAudit(actor, "set_workspace_member", "user", r.PathValue("userId"), workspace)
	case "PATCH /api/admin/workspaces/{id}":
		entry = platformAudit(actor, "rename_workspace", "workspace", id, workspace)
	case "POST /api/admin/workspaces/{id}/archive":
		entry = platformAudit(actor, "archive_workspace", "workspace", id, workspace)
	case "POST /api/admin/workspaces/{id}/restore":
		entry = platformAudit(actor, "restore_workspace", "workspace", id, workspace)
	case "POST /api/runs/{id}/cancel":
		entry = platformAudit(actor, "cancel_run", "run", id, nil)
	case "POST /api/workspaces/{id}/agent-tokens":
		entry = platformAudit(actor, "create_agent_token", "workspace", id, workspace)
	case "DELETE /api/workspaces/{id}/agent-tokens/{tokenId}":
		entry = platformAudit(actor, "revoke_agent_token", "agent_token", r.PathValue("tokenId"), workspace)
	default:
		a.fail(w, err)
		return
	}
	outcome, code := "denied", "internal_error"
	switch {
	case errors.Is(err, errForbidden):
		code = "forbidden"
	case errors.Is(err, ErrNotFound):
		code = "not_found"
	case errors.Is(err, ErrInvalid):
		code = "invalid_request"
	case errors.Is(err, errLastSuper):
		code = "last_super_admin"
	case errors.Is(err, errManagementRevision):
		code = "stale_revision"
	case workspacedomain.ErrorCode(err) != "":
		code = workspacedomain.ErrorCode(err)
	case errors.Is(err, ErrConflict):
		code = "conflict"
	default:
		outcome = "failed"
	}
	if auditErr := audits.AppendManagementAudit(r.Context(), entry, outcome, &code); auditErr != nil {
		a.log.Error("site management audit failed", "action", entry.Action, "code", code)
	}
	a.fail(w, err)
}
