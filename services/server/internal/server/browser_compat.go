package server

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/browser"
	"github.com/whippet/whippet/services/server/internal/core"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

type (
	BrowserService                   = browser.Service
	BrowserLease                     = browser.BrowserLease
	BrowserSessionItem               = browser.BrowserSessionItem
	BrowserSessionTarget             = browser.BrowserSessionTarget
	BrowserSessionCredentials        = browser.BrowserSessionCredentials
	BrowserSessionAccountCredentials = browser.BrowserSessionAccountCredentials
)

func (p *Postgres) WithBrowser() *Postgres {
	p.BrowserService = browser.NewService(p.DB, browser.Dependencies{
		Workspace: browserWorkspace{p}, Tokens: p.accessTokens, Audits: p.accessAudits,
		Nodes: p.Nodes, Corgi: p.Corgi, Author: browserAuthor{p},
		LoadRegistry: loadBrowserRegistryPin,
	})
	return p
}

func loadBrowserRegistryPin() (browser.RegistryPin, error) {
	registry, err := loadToolRegistry()
	if err != nil {
		return browser.RegistryPin{}, err
	}
	return registry.browserPin(), nil
}

func (r *ToolRegistry) browserPin() browser.RegistryPin {
	tool, ok := r.tool(browserLoginAccountTool)
	return browser.RegistryPin{Version: r.Version, SHA256: r.SHA256, AccountTool: ok && mcpToolConnected(tool)}
}

type browserWorkspace struct{ *Postgres }

func (w browserWorkspace) ReadCore(ctx context.Context, q core.QueryDB, id string, lock bool) (Workspace, *string, error) {
	return workspacedomain.ReadCore(ctx, q, id, lock)
}

func (w browserWorkspace) FillWorkspace(ctx context.Context, q core.QueryDB, workspace Workspace, proposal *string, secrets bool, tls ...bool) (Workspace, error) {
	return workspacedomain.FillWorkspace(ctx, q, workspace, proposal, secrets, tls...)
}

func (w browserWorkspace) LockScopeForRead(ctx context.Context, tx *sql.Tx, id string) (Workspace, error) {
	return workspacedomain.LockScopeForRead(ctx, tx, id)
}

func (w browserWorkspace) LockWorkStatus(ctx context.Context, tx *sql.Tx, id string) (workspaceArchiveStatus, error) {
	return workspacedomain.LockWorkStatus(ctx, tx, id)
}

func (w browserWorkspace) FormalAccountBindingAllowed(ctx context.Context, q core.QueryDB, workspace Workspace, binding LoginBinding) error {
	return workspacedomain.FormalAccountBindingAllowed(ctx, q, workspace, binding)
}

func (w browserWorkspace) HasSecretVault() bool { return w.SecretVault() != nil }

func (w browserWorkspace) RecordResolvedAccount(ctx context.Context, tx *sql.Tx, run, attempt string, binding LoginBinding) error {
	return workspacedomain.RecordResolvedAccount(ctx, tx, run, attempt, binding)
}

type browserAuthor struct{ store *Postgres }

func (a browserAuthor) LockLiveClaim(ctx context.Context, tx *sql.Tx, token core.AgentToken, key browser.ClaimKey) (browser.LiveClaim, error) {
	claim, err := a.store.lockExternalClaim(ctx, tx, token, key.RunID, key.AttemptID, key.LeaseID)
	if err != nil {
		return browser.LiveClaim{}, err
	}
	if err := a.store.externalLive(ctx, tx, claim); err != nil {
		return browser.LiveClaim{}, err
	}
	return browser.LiveClaim{RunID: claim.RunID, BrowserSessionID: claim.BrowserSessionID, DeadlineAt: claim.DeadlineAt}, nil
}

func (a browserAuthor) BindBrowser(ctx context.Context, tx *sql.Tx, run, session string) error {
	_, err := tx.ExecContext(ctx, `UPDATE external_author_claims SET browser_session_id=$2 WHERE run_id=$1`, run, session)
	return err
}
