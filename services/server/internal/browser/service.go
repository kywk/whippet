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

type corgiBrowser interface {
	Configured() bool
	ManagerID() string
	RequireTarget(context.Context, core.QueryDB, string, bool) error
	ReserveBrowser(context.Context, *sql.Tx, string, string, string, *string) error
	BrowserReservationReady(context.Context, core.QueryDB, string) (bool, error)
	RenewBrowser(context.Context, string, string, string) error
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
	Corgi        corgiBrowser
	Author       externalAuthor
	LoadRegistry func() (RegistryPin, error)
}

type Service struct {
	db           *sql.DB
	workspace    workspaceAccess
	tokens       tokenState
	audits       auditAppender
	nodes        nodeCapacity
	corgi        corgiBrowser
	author       externalAuthor
	loadRegistry func() (RegistryPin, error)
}

func NewService(db *sql.DB, deps Dependencies) *Service {
	return &Service{
		db: db, workspace: deps.Workspace, tokens: deps.Tokens, audits: deps.Audits,
		nodes: deps.Nodes, corgi: deps.Corgi, author: deps.Author, loadRegistry: deps.LoadRegistry,
	}
}

func (p *Service) RequireBrowserTarget(ctx context.Context, workspace string) error {
	return p.corgi.RequireTarget(ctx, p.db, workspace, false)
}

func (p *Service) RenewBrowser(ctx context.Context, lease BrowserLease) error {
	return p.corgi.RenewBrowser(ctx, lease.SessionID, lease.WorkspaceID, lease.TokenID)
}

// WorkspaceBrowserEndpoint picks the Manager that serves a Workspace's managed
// browser. A configured Corgi node pins one Manager; without Corgi any online,
// browser-capable local Manager that the Workspace may use and that has a free
// seat qualifies, preferring the one with the most free seats.
func (p *Service) WorkspaceBrowserEndpoint(ctx context.Context, workspace string) (string, string, bool) {
	if p.corgi.Configured() {
		manager, err := p.nodes.DispatchState(ctx, p.db, p.corgi.ManagerID(), false)
		if err != nil || !manager.Allows(workspace) {
			return "", "", false
		}
		conn := p.nodes.Connection(manager.ID)
		return manager.ID, conn.Epoch, conn.GatewayAuthor && conn.Online(time.Now())
	}
	var best node.Connection
	bestFree := 0
	for _, conn := range p.nodes.Connections() {
		if !conn.GatewayAuthor || !conn.Online(time.Now()) {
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

func (p *Service) OpenPending(ctx context.Context, session string) (bool, error) {
	current, err := p.BrowserLeaseBySession(ctx, session)
	if err != nil || current.Reclaimed || current.State != "opening" {
		return false, err
	}
	return p.corgi.BrowserReservationReady(ctx, p.db, session)
}
