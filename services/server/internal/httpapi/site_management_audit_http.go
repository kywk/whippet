package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/access/audit"
	"github.com/whippet/whippet/services/server/internal/core"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

type managementAuditAppender interface {
	AppendManagementAudit(context.Context, audit.Entry, string, *string) error
}

func (a *API) failManagement(w http.ResponseWriter, r *http.Request, actor core.Actor, err error) {
	audits := a.services.ManagementAudits
	if audits == nil || actor.User.ID == "" {
		a.fail(w, err)
		return
	}
	id := r.PathValue("id")
	var workspace *string
	if core.ValidID(id) {
		workspace = &id
	}
	var entry audit.Entry
	switch r.Pattern {
	case "PATCH /api/users/{userId}/role":
		entry = audit.ForActor(actor, "set_site_role", "user", r.PathValue("userId"), nil)
	case "PUT /api/workspaces/{id}/members/{userId}":
		entry = audit.ForActor(actor, "set_workspace_member", "user", r.PathValue("userId"), workspace)
	case "PATCH /api/admin/workspaces/{id}":
		entry = audit.ForActor(actor, "rename_workspace", "workspace", id, workspace)
	case "POST /api/admin/workspaces/{id}/archive":
		entry = audit.ForActor(actor, "archive_workspace", "workspace", id, workspace)
	case "POST /api/admin/workspaces/{id}/restore":
		entry = audit.ForActor(actor, "restore_workspace", "workspace", id, workspace)
	case "POST /api/runs/{id}/cancel":
		entry = audit.ForActor(actor, "cancel_run", "run", id, nil)
	case "POST /api/workspaces/{id}/agent-tokens":
		entry = audit.ForActor(actor, "create_agent_token", "workspace", id, workspace)
	case "DELETE /api/workspaces/{id}/agent-tokens/{tokenId}":
		entry = audit.ForActor(actor, "revoke_agent_token", "agent_token", r.PathValue("tokenId"), workspace)
	default:
		a.fail(w, err)
		return
	}
	outcome, code := "denied", "internal_error"
	switch {
	case errors.Is(err, core.ErrForbidden):
		code = "forbidden"
	case errors.Is(err, core.ErrNotFound):
		code = "not_found"
	case errors.Is(err, core.ErrInvalid):
		code = "invalid_request"
	case errors.Is(err, access.ErrLastSuper):
		code = "last_super_admin"
	case errors.Is(err, workspacedomain.ErrManagementRevision):
		code = "stale_revision"
	case workspacedomain.ErrorCode(err) != "":
		code = workspacedomain.ErrorCode(err)
	case errors.Is(err, core.ErrConflict):
		code = "conflict"
	default:
		outcome = "failed"
	}
	if auditErr := audits.AppendManagementAudit(r.Context(), entry, outcome, &code); auditErr != nil {
		a.log.Error("site management audit failed", "action", entry.Action, "code", code)
	}
	a.fail(w, err)
}
