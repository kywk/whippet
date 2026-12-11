package assembly

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/browser"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func (p *services) WithBrowser() *services {
	p.BrowserService = browser.NewService(p.DB, browser.Dependencies{
		Workspace: browserWorkspace{workspaceRef{&p.WorkspaceService}}, Tokens: p.accessTokens, Audits: p.accessAudits,
		Nodes: p.Nodes, Corgi: p.Corgi, Author: browserAuthor{&p.AuthorService},
		LoadRegistry: loadBrowserRegistryPin,
	})
	return p
}

func loadBrowserRegistryPin() (browser.RegistryPin, error) {
	registry, err := toolregistry.Load()
	if err != nil {
		return browser.RegistryPin{}, err
	}
	return browser.PinRegistry(registry), nil
}

type browserWorkspace struct{ workspaceRef }

func (w browserWorkspace) ReadCore(ctx context.Context, q core.QueryDB, id string, lock bool) (workspacedomain.Workspace, *string, error) {
	return workspacedomain.ReadCore(ctx, q, id, lock)
}

func (w browserWorkspace) FillWorkspace(ctx context.Context, q core.QueryDB, workspace workspacedomain.Workspace, proposal *string, secrets bool, tls ...bool) (workspacedomain.Workspace, error) {
	return workspacedomain.FillWorkspace(ctx, q, workspace, proposal, secrets, tls...)
}

func (w browserWorkspace) LockScopeForRead(ctx context.Context, tx *sql.Tx, id string) (workspacedomain.Workspace, error) {
	return workspacedomain.LockScopeForRead(ctx, tx, id)
}

func (w browserWorkspace) LockWorkStatus(ctx context.Context, tx *sql.Tx, id string) (workspacedomain.ArchiveStatus, error) {
	return workspacedomain.LockWorkStatus(ctx, tx, id)
}

func (w browserWorkspace) FormalAccountBindingAllowed(ctx context.Context, q core.QueryDB, workspace workspacedomain.Workspace, binding workspacedomain.LoginBinding) error {
	return workspacedomain.FormalAccountBindingAllowed(ctx, q, workspace, binding)
}

func (w browserWorkspace) RecordResolvedAccount(ctx context.Context, tx *sql.Tx, run, attempt string, binding workspacedomain.LoginBinding) error {
	return workspacedomain.RecordResolvedAccount(ctx, tx, run, attempt, binding)
}

type browserAuthor struct{ authoring **author.Service[run.Run] }

func (a browserAuthor) LockLiveClaim(ctx context.Context, tx *sql.Tx, token core.AgentToken, key browser.ClaimKey) (browser.LiveClaim, error) {
	claim, err := (*a.authoring).LockExternalClaim(ctx, tx, token, key.RunID, key.AttemptID, key.LeaseID)
	if err != nil {
		return browser.LiveClaim{}, err
	}
	if err := (*a.authoring).ExternalLive(ctx, tx, claim); err != nil {
		return browser.LiveClaim{}, err
	}
	return browser.LiveClaim{RunID: claim.RunID, BrowserSessionID: claim.BrowserSessionID, DeadlineAt: claim.DeadlineAt}, nil
}

func (a browserAuthor) BindBrowser(ctx context.Context, tx *sql.Tx, run, session string) error {
	return author.BindBrowser(ctx, tx, run, session)
}
