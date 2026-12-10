package core

import (
	"context"
	"time"
)

type SiteRole string

const (
	SuperAdmin SiteRole = "superadmin"
	SiteAdmin  SiteRole = "site_admin"
	NoSiteRole SiteRole = "none"
)

type SitePermissions struct {
	CreateWorkspace      bool `json:"createWorkspace"`
	ManageUsers          bool `json:"manageUsers"`
	ManageSuperAdmins    bool `json:"manageSuperAdmins"`
	ManageSiteRoles      bool `json:"manageSiteRoles"`
	ManageSiteWorkspaces bool `json:"manageSiteWorkspaces"`
	ManageExecutionNodes bool `json:"manageExecutionNodes"`
}

type PlatformUser struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Role        SiteRole        `json:"role"`
	Permissions SitePermissions `json:"permissions"`
}

type Actor struct {
	User      PlatformUser
	Bootstrap bool
}

type WorkspaceAccess int

const (
	UseTests WorkspaceAccess = iota
	ManageSettings
	ManageMembers
	ManageAgentTokens
)

type WorkspacePermissions struct {
	ManageTests           bool `json:"manageTests"`
	ManageSettings        bool `json:"manageSettings"`
	ManageMembers         bool `json:"manageMembers"`
	ManageWorkspaceAdmins bool `json:"manageWorkspaceAdmins"`
	ManageAgentTokens     bool `json:"manageAgentTokens"`
}

type WorkspaceGrant struct {
	WorkspaceID string
	Operation   WorkspaceAccess
	Permissions WorkspacePermissions
}

type AgentToken struct {
	ID          string     `json:"id"`
	WorkspaceID string     `json:"workspaceId"`
	Name        string     `json:"name"`
	CreatedAt   time.Time  `json:"createdAt"`
	RevokedAt   *time.Time `json:"revokedAt"`
	LastUsedAt  *time.Time `json:"lastUsedAt"`
}

type actorKey struct{}
type workspaceGrantKey struct{}
type agentTokenKey struct{}

func WithActor(ctx context.Context, actor Actor) context.Context {
	return context.WithValue(ctx, actorKey{}, actor)
}

func ActorFromContext(ctx context.Context) Actor {
	actor, _ := ctx.Value(actorKey{}).(Actor)
	return actor
}

func WithWorkspaceGrant(ctx context.Context, grant WorkspaceGrant) context.Context {
	return context.WithValue(ctx, workspaceGrantKey{}, grant)
}

func WorkspaceGrantFromContext(ctx context.Context) WorkspaceGrant {
	grant, _ := ctx.Value(workspaceGrantKey{}).(WorkspaceGrant)
	return grant
}

// Internal Harness calls use their own attempt/token authority. HTTP calls
// already have a grant and must resolve to the same Workspace in the store.
func AuthorizeWorkspace(ctx context.Context, id string) error {
	if grant, ok := ctx.Value(workspaceGrantKey{}).(WorkspaceGrant); ok && grant.WorkspaceID != id {
		return ErrNotFound
	}
	return nil
}

// WithAgentToken binds the authenticated Token identity for a delegated
// operation. Callers perform transport authentication before binding it.
func WithAgentToken(ctx context.Context, token AgentToken) context.Context {
	return context.WithValue(ctx, agentTokenKey{}, token)
}

func AgentTokenFromContext(ctx context.Context) AgentToken {
	token, _ := ctx.Value(agentTokenKey{}).(AgentToken)
	return token
}
