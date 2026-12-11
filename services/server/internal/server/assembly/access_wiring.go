package assembly

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/access/audit"
	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/browser"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/run"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

type workspaceRoleStore interface {
	LockActorSiteRole(context.Context, *sql.Tx, core.Actor) (core.SiteRole, error)
	RequireSuperAdmin(context.Context, *sql.Tx, core.Actor) error
	RequireSiteManager(context.Context, *sql.Tx, core.Actor) error
	SeedWorkspaceMemberships(context.Context, *sql.Tx, string) error
	ReadSiteRole(context.Context, core.QueryDB, string) (core.SiteRole, error)
	ReadMemberRole(context.Context, core.QueryDB, string, string) (access.MemberRole, error)
}

type tokenStateStore interface {
	AgentTokenActive(context.Context, core.QueryDB, string, string) (bool, error)
	FindAgentTokenForUpdate(context.Context, *sql.Tx, string, string) (core.AgentToken, error)
	LockActiveAgentToken(context.Context, *sql.Tx, string, string) error
	LockScopedAgentToken(context.Context, *sql.Tx, core.AgentToken, bool) error
}

type transactionAuditAppender interface {
	Append(context.Context, core.Execer, audit.Entry, string, *string) error
}

func (p *services) WithAccess(service *access.Service, roles workspaceRoleStore, tokens tokenStateStore, audits transactionAuditAppender) *services {
	p.AccessService, p.accessRoles, p.accessTokens, p.accessAudits = service, roles, tokens, audits
	return p
}

type accessWorkspace struct{}

func (accessWorkspace) RequireActiveWorkspace(ctx context.Context, tx *sql.Tx, id string) error {
	return workspacedomain.RequireActiveWorkspace(ctx, tx, id)
}

func (accessWorkspace) LockWorkspaceForTokenRevocation(ctx context.Context, tx *sql.Tx, id string) error {
	_, err := workspacedomain.LockWorkStatus(ctx, tx, id)
	return err
}

type accessRevocations struct {
	browser   **browser.Service
	authoring **author.Service[run.Run]
}

func (r accessRevocations) RevokeTokenBrowserLeases(ctx context.Context, tx *sql.Tx, token, workspace string) error {
	return (*r.browser).RevokeTokenBrowserLeases(ctx, tx, token, workspace)
}

func (r accessRevocations) RevokeExternalClaims(ctx context.Context, tx *sql.Tx, token string) error {
	return (*r.authoring).RevokeExternalClaims(ctx, tx, token)
}
