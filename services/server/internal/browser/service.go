// Package browser owns MCP browser leases, call receipts and credential authorization.
package browser

import (
	"context"
	"database/sql"
	"time"

	"github.com/whippet/whippet/services/server/internal/access/audit"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/node"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

type workspaceAccess interface {
	Workspace(context.Context, string) (workspace.Workspace, error)
	ReadCore(context.Context, core.QueryDB, string, bool) (workspace.Workspace, *string, error)
	FillWorkspace(context.Context, core.QueryDB, workspace.Workspace, *string, bool, ...bool) (workspace.Workspace, error)
	LockScopeForRead(context.Context, *sql.Tx, string) (workspace.Workspace, error)
	LockWorkStatus(context.Context, *sql.Tx, string) (workspace.ArchiveStatus, error)
	FormalAccountBindingAllowed(context.Context, core.QueryDB, workspace.Workspace, workspace.LoginBinding) error
	HasSecretVault() bool
	CredentialTransportProtected() bool
	ReadyForWorkspaceLogin() bool
	ResolveBrowserRole(context.Context, *sql.Tx, workspace.Workspace, *workspace.WorkspaceContext, workspace.CredentialRequest) (workspace.CredentialValues, string, error)
	OpenAccountSecret(context.Context, core.QueryDB, string, workspace.LoginBinding) (workspace.CredentialValues, error)
	RecordResolvedAccount(context.Context, *sql.Tx, string, string, workspace.LoginBinding) error
}

type tokenState interface {
	LockActiveAgentToken(context.Context, *sql.Tx, string, string) error
	LockScopedAgentToken(context.Context, *sql.Tx, core.AgentToken, bool) error
}

type auditAppender interface {
	Append(context.Context, core.Execer, audit.Entry, string, *string) error
}

type nodeCapacity interface {
	DispatchState(context.Context, core.QueryDB, string, bool) (node.DispatchState, error)
	Occupancy(context.Context, core.QueryDB, string) (int, error)
	Connection(string) node.Connection
	Connections() []node.Connection
}

type externalAuthor interface {
	LockLiveClaim(context.Context, *sql.Tx, core.AgentToken, ClaimKey) (LiveClaim, error)
	BindBrowser(context.Context, *sql.Tx, string, string) error
}

type ClaimKey struct {
	RunID, AttemptID, LeaseID string
}

type LiveClaim struct {
	RunID            string
	BrowserSessionID *string
	DeadlineAt       time.Time
}

type RegistryPin struct {
	Version, SHA256 string
	AccountTool     bool
}

func IsAccountTool(tool toolregistry.ToolDefinition) bool {
	return tool.Name == core.BrowserLoginAccountTool && tool.Side == "worker" && tool.Effect == "browser"
}

func PinRegistry(registry *toolregistry.ToolRegistry) RegistryPin {
	tool, ok := registry.Tool(core.BrowserLoginAccountTool)
	return RegistryPin{Version: registry.Version, SHA256: registry.SHA256, AccountTool: ok && IsAccountTool(tool)}
}

func (pin RegistryPin) MatchesAccountTool(lease BrowserLease) bool {
	return pin.Version == lease.RegistryVersion && pin.SHA256 == lease.RegistrySHA256 && pin.AccountTool
}

type Dependencies struct {
	Workspace    workspaceAccess
	Tokens       tokenState
	Audits       auditAppender
	Nodes        nodeCapacity
	Author       externalAuthor
	LoadRegistry func() (RegistryPin, error)
}

type Service struct {
	db           *sql.DB
	workspace    workspaceAccess
	tokens       tokenState
	audits       auditAppender
	nodes        nodeCapacity
	author       externalAuthor
	loadRegistry func() (RegistryPin, error)
}

func NewService(db *sql.DB, deps Dependencies) *Service {
	return &Service{
		db: db, workspace: deps.Workspace, tokens: deps.Tokens, audits: deps.Audits,
		nodes: deps.Nodes, author: deps.Author, loadRegistry: deps.LoadRegistry,
	}
}

// WorkspaceBrowserEndpoint picks the Manager that serves a Workspace's managed
// browser: any online Manager advertising managedBrowser that the Workspace may
// use and that has a free seat qualifies, preferring the one with the most free seats.
func (p *Service) WorkspaceBrowserEndpoint(ctx context.Context, workspace string) (string, string, bool) {
	var best node.Connection
	bestFree := 0
	for _, conn := range p.nodes.Connections() {
		if !conn.ManagedBrowser || !conn.Online(time.Now()) {
			continue
		}
		state, err := p.nodes.DispatchState(ctx, p.db, conn.ManagerID, false)
		if err != nil || !state.Allows(workspace) {
			continue
		}
		occupied, err := p.nodes.Occupancy(ctx, p.db, conn.ManagerID)
		if err != nil {
			continue
		}
		free := conn.Available(state.Capacity, occupied)
		if free > bestFree || (free == bestFree && free > 0 && conn.ManagerID < best.ManagerID) {
			best, bestFree = conn, free
		}
	}
	if bestFree == 0 {
		return "", "", false
	}
	return best.ManagerID, best.Epoch, true
}

func (p *Service) CheckWorkspace(ctx context.Context, workspace string) error {
	_, err := p.workspace.Workspace(ctx, workspace)
	return err
}

// OpenPending reports whether the lease still awaits its open command.
func (p *Service) OpenPending(ctx context.Context, session string) (bool, error) {
	current, err := p.BrowserLeaseBySession(ctx, session)
	if err != nil || current.Reclaimed || current.State != "opening" {
		return false, err
	}
	return true, nil
}
