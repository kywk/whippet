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

func Terminal(status string) bool             { return core.Terminal(status) }
func dbError(err error) error                 { return core.DBError(err) }
func stringPointer(value string) *string      { return core.StringPointer(value) }
func stringValue(value *string) string        { return core.StringValue(value) }
func strictJSONNoDuplicates(raw []byte) error { return core.StrictJSONNoDuplicates(raw) }

func withActor(ctx context.Context, actor platformActor) context.Context {
	return core.WithActor(ctx, actor.identity())
}

func actorFromContext(ctx context.Context) platformActor {
	actor := core.ActorFromContext(ctx)
	return platformActor{user: actor.User, bootstrap: actor.Bootstrap}
}

type workspaceAccess = core.WorkspaceAccess

const (
	useTests          = core.UseTests
	manageSettings    = core.ManageSettings
	manageMembers     = core.ManageMembers
	manageAgentTokens = core.ManageAgentTokens
)

func withWorkspaceGrant(ctx context.Context, grant workspaceGrant) context.Context {
	return core.WithWorkspaceGrant(ctx, grant.identity())
}

func (grant workspaceGrant) identity() core.WorkspaceGrant {
	return core.WorkspaceGrant{
		WorkspaceID: grant.workspaceID,
		Operation:   grant.operation,
		Permissions: grant.permissions,
	}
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
