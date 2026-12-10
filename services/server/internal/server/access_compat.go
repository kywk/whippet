package server

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/access/audit"
	"github.com/whippet/whippet/services/server/internal/core"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

// Bridge the domains still in server to access while their packages move out.
const (
	developmentAdmin          = access.DevelopmentAdmin
	developmentWorkspaceAdmin = access.DevelopmentWorkspaceAdmin
	developmentQA             = access.DevelopmentQA

	superAdmin = core.SuperAdmin
	siteAdmin  = core.SiteAdmin
	noSiteRole = core.NoSiteRole

	workspaceAdmin = access.WorkspaceAdmin
	workspaceQA    = access.WorkspaceQA
	noMemberRole   = access.NoMemberRole
)

var errLastSuper = access.ErrLastSuper

type (
	platformUser         = core.PlatformUser
	siteRole             = core.SiteRole
	memberRole           = access.MemberRole
	workspaceMember      = access.WorkspaceMember
	workspacePermissions = core.WorkspacePermissions
	AgentToolAudit       = access.AgentToolAudit
)

type platformActor struct {
	user      platformUser
	bootstrap bool
}

func (a platformActor) identity() core.Actor {
	return core.Actor{User: a.user, Bootstrap: a.bootstrap}
}

func presentUser(id, name string, role siteRole) platformUser {
	return access.PresentUser(id, name, role)
}

func isSiteAdmin(role siteRole) bool { return access.IsSiteAdmin(role) }

func permissionsForWorkspace(site siteRole, member memberRole) workspacePermissions {
	return access.PermissionsForWorkspace(site, member)
}

type workspaceRoleStore interface {
	LockActorSiteRole(context.Context, *sql.Tx, core.Actor) (siteRole, error)
	RequireSuperAdmin(context.Context, *sql.Tx, core.Actor) error
	RequireSiteManager(context.Context, *sql.Tx, core.Actor) error
	SeedWorkspaceMemberships(context.Context, *sql.Tx, string) error
	ReadSiteRole(context.Context, queryDB, string) (siteRole, error)
	ReadMemberRole(context.Context, queryDB, string, string) (memberRole, error)
}

type tokenStateStore interface {
	AgentTokenActive(context.Context, queryDB, string, string) (bool, error)
	FindAgentTokenForUpdate(context.Context, *sql.Tx, string, string) (AgentToken, error)
	LockActiveAgentToken(context.Context, *sql.Tx, string, string) error
	LockScopedAgentToken(context.Context, *sql.Tx, AgentToken, bool) error
}

type transactionAuditAppender interface {
	Append(context.Context, core.Execer, audit.Entry, string, *string) error
}

func (p *Postgres) WithAccess(service *access.Service, roles workspaceRoleStore, tokens tokenStateStore, audits transactionAuditAppender) *Postgres {
	p.Service, p.accessRoles, p.accessTokens, p.accessAudits = service, roles, tokens, audits
	return p
}

func platformAudit(actor platformActor, action, target, targetID string, workspace *string) audit.Entry {
	return audit.ForActor(actor.identity(), action, target, targetID, workspace)
}

func (p *Postgres) ResourceWorkspace(ctx context.Context, kind, id string) (string, error) {
	workspace, _, err := p.ResolveWorkspace(ctx, kind, id)
	return workspace, err
}

func (p *Postgres) RequireActiveWorkspace(ctx context.Context, tx *sql.Tx, id string) error {
	return workspacedomain.RequireActiveWorkspace(ctx, tx, id)
}

func (p *Postgres) LockWorkspaceForTokenRevocation(ctx context.Context, tx *sql.Tx, id string) error {
	_, err := workspacedomain.LockWorkStatus(ctx, tx, id)
	return err
}
