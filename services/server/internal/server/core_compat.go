package server

import (
	"context"

	"github.com/whippet/whippet/services/server/internal/core"
)

// Keep existing callers on the same values while domain packages move out.
var (
	ErrNotFound  = core.ErrNotFound
	ErrConflict  = core.ErrConflict
	ErrInvalid   = core.ErrInvalid
	errForbidden = core.ErrForbidden
)

type (
	queryDB          = core.QueryDB
	scanner          = core.Scanner
	managementExecer = core.Execer
	AgentToken       = core.AgentToken
	ActiveAttempt    = core.ActiveAttempt
	ChatMessage      = core.ChatMessage
	Envelope         = core.Envelope
	Event            = core.Event
	ManagerHello     = core.ManagerHello
	ModuleABI        = core.ModuleABI
	SourceVersion    = core.SourceVersion
)

func NewID() string          { return core.NewID() }
func ValidID(id string) bool { return core.ValidID(id) }

func NewEnvelope(kind, managerID, runID, attemptID string, payload any) Envelope {
	return core.NewEnvelope(kind, managerID, runID, attemptID, payload)
}

func Terminal(status string) bool        { return core.Terminal(status) }
func dbError(err error) error            { return core.DBError(err) }
func stringPointer(value string) *string { return core.StringPointer(value) }
func stringValue(value *string) string   { return core.StringValue(value) }

func withActor(ctx context.Context, actor platformActor) context.Context {
	user := actor.user
	return core.WithActor(ctx, core.Actor{
		User: core.PlatformUser{
			ID:          user.ID,
			Name:        user.Name,
			Role:        core.SiteRole(user.Role),
			Permissions: core.SitePermissions(user.Permissions),
		},
		Bootstrap: actor.bootstrap,
	})
}

func actorFromContext(ctx context.Context) platformActor {
	actor := core.ActorFromContext(ctx)
	return platformActor{
		user: platformUser{
			ID:          actor.User.ID,
			Name:        actor.User.Name,
			Role:        siteRole(actor.User.Role),
			Permissions: sitePermissions(actor.User.Permissions),
		},
		bootstrap: actor.Bootstrap,
	}
}

type workspaceAccess = core.WorkspaceAccess

const (
	useTests          = core.UseTests
	manageSettings    = core.ManageSettings
	manageMembers     = core.ManageMembers
	manageAgentTokens = core.ManageAgentTokens
)

func withWorkspaceGrant(ctx context.Context, grant workspaceGrant) context.Context {
	return core.WithWorkspaceGrant(ctx, core.WorkspaceGrant{
		WorkspaceID: grant.workspaceID,
		Operation:   grant.operation,
		Permissions: core.WorkspacePermissions(grant.permissions),
	})
}

func workspaceGrantFromContext(ctx context.Context) workspaceGrant {
	grant := core.WorkspaceGrantFromContext(ctx)
	return workspaceGrant{
		workspaceID: grant.WorkspaceID,
		operation:   grant.Operation,
		permissions: workspacePermissions(grant.Permissions),
	}
}

func authorizeWorkspace(ctx context.Context, id string) error {
	return core.AuthorizeWorkspace(ctx, id)
}

func withGatewayToken(ctx context.Context, token AgentToken) context.Context {
	return core.WithAgentToken(ctx, token)
}

func gatewayTokenFromContext(ctx context.Context) AgentToken {
	return core.AgentTokenFromContext(ctx)
}
