package corgi

import (
	"context"
	"database/sql"
	"errors"

	"github.com/whippet/whippet/services/server/internal/access/audit"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/node"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

type roles interface {
	RequireSuperAdmin(context.Context, *sql.Tx, core.Actor) error
}

type tokenState interface {
	AgentTokenActive(context.Context, core.QueryDB, string, string) (bool, error)
	FindAgentTokenForUpdate(context.Context, *sql.Tx, string, string) (core.AgentToken, error)
}

type auditAppender interface {
	Append(context.Context, core.Execer, audit.Entry, string, *string) error
}

type nodes interface {
	Connection(string) node.Connection
	DispatchState(context.Context, core.QueryDB, string, bool) (node.DispatchState, error)
	Occupancy(context.Context, core.QueryDB, string) (int, error)
}

type browserLifecycle interface {
	ReclaimUnopened(context.Context, core.Execer, string) error
	StopOpeningOrReady(context.Context, core.Execer, string) error
	CloseForAuthorRun(context.Context, core.Execer, string) error
}

type Dependencies struct {
	Browser                browserLifecycle
	LockWorkspace          func(context.Context, *sql.Tx, string) error
	RequireActiveWorkspace func(context.Context, *sql.Tx, string) error
	Roles                  roles
	Tokens                 tokenState
	Audits                 auditAppender
	Nodes                  nodes
	Vault                  func() *workspace.SecretVault
	Author                 AuthorCallbacks
	Runs                   RunCallbacks
}

// Runtime connects the background reconciler to the running transports.
type Runtime struct {
	Wake        func()
	OpenBrowser func(context.Context, string) error
}

type Service struct {
	browser                browserLifecycle
	lockWorkspace          func(context.Context, *sql.Tx, string) error
	requireActiveWorkspace func(context.Context, *sql.Tx, string) error
	db                     *sql.DB
	roles                  roles
	tokens                 tokenState
	audits                 auditAppender
	nodes                  nodes
	vault                  func() *workspace.SecretVault
	author                 AuthorCallbacks
	runs                   RunCallbacks
	gateway                *gatewayIntegration
}

func NewService(db *sql.DB, deps Dependencies) *Service {
	return &Service{
		db: db, lockWorkspace: deps.LockWorkspace, requireActiveWorkspace: deps.RequireActiveWorkspace, roles: deps.Roles, tokens: deps.Tokens, audits: deps.Audits,
		nodes: deps.Nodes, browser: deps.Browser, vault: deps.Vault, author: deps.Author, runs: deps.Runs,
	}
}

func (p *Service) Configured() bool {
	return p != nil && p.gateway != nil
}

func (p *Service) ManagerID() string {
	if !p.Configured() {
		return ""
	}
	return p.gateway.config.ManagerID
}

// RequireTarget checks the target used by either external authoring or an independent browser lease.
func (p *Service) RequireTarget(ctx context.Context, q core.QueryDB, workspace string, external bool) error {
	config, err := readWorkspaceConfig(ctx, q, workspace, nil)
	if errors.Is(err, core.ErrNotFound) || !p.Configured() || external && p.gateway.external == nil {
		return ErrUnavailable
	}
	if err != nil {
		return err
	}
	if external && config.ExternalTarget == nil || !external && config.BrowserTarget == nil {
		return ErrUnavailable
	}
	return nil
}

func affected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return core.ErrConflict
	}
	return nil
}

// SetManagerID binds the managed side of the configured Corgi node to a Manager.
func (p *Service) SetManagerID(id string) {
	p.gateway.config.ManagerID = id
}
