package server

import (
	"context"
	"encoding/json"
	"time"

	"github.com/whippet/whippet/services/server/internal/corgi"
	"github.com/whippet/whippet/services/server/internal/node"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func (e *Engine) BrowserEndpoint() (string, string, bool) {
	return e.credentialManager("")
}

func (e *Engine) workspaceBrowserEndpoint(ctx context.Context, workspace string) (string, string, bool) {
	p, ok := e.store.(*Postgres)
	if !ok {
		return e.BrowserEndpoint()
	}
	if !p.Corgi.Configured() {
		return "", "", false
	}
	manager, err := p.Nodes.DispatchState(ctx, p.DB, p.Corgi.ManagerID(), false)
	if err != nil || !manager.Allows(workspace) {
		return "", "", false
	}
	conn := p.Nodes.Connection(manager.ID)
	return manager.ID, conn.Epoch, conn.GatewayAuthor && conn.Online(time.Now())
}

func (e *Engine) externalBrowserEndpoint(ctx context.Context, p *Postgres, claim externalClaim) (string, string, bool) {
	return e.workspaceBrowserEndpoint(ctx, claim.WorkspaceID)
}

func (e *Engine) SendBrowserOpen(ctx context.Context, lease BrowserLease) error {
	return e.Engine.SendBrowserOpen(ctx, browserLeaseBinding(lease), func(ctx context.Context) (any, error) {
		if p, ok := e.store.(*Postgres); ok {
			current, err := p.BrowserLeaseBySession(ctx, lease.SessionID)
			if err != nil {
				return nil, err
			}
			// A close can overtake an admitted lease before its open is sent.
			// The node lock prevents opening it after the close frame is sent.
			if current.Reclaimed || current.State != "opening" {
				return nil, nil
			}
			if ready, err := corgi.BrowserReady(ctx, p.DB, current.SessionID); err != nil || !ready {
				return nil, err // The Gateway reservation is reconciled before opening.
			}
		}
		allowed := browserAllowedTools
		snapshot, err := workspacedomain.DecodeContext(lease.WorkspaceContext)
		if err != nil {
			return nil, err
		}
		if snapshot != nil && len(snapshot.AccountBindings) != 0 && lease.accountToolPinned() {
			allowed = append(append([]string(nil), allowed...), browserLoginAccountTool)
		}
		payload := struct {
			SessionID           string          `json:"sessionId"`
			LeaseID             string          `json:"leaseId"`
			WorkspaceID         string          `json:"workspaceId"`
			WorkspaceContext    json.RawMessage `json:"workspaceContext"`
			AllowedTools        []string        `json:"allowedTools"`
			ToolRegistryVersion string          `json:"toolRegistryVersion"`
			ToolRegistrySHA256  string          `json:"toolRegistrySha256"`
			IdleTimeoutMS       int             `json:"idleTimeoutMs"`
			MaxLifetimeMS       int             `json:"maxLifetimeMs"`
		}{lease.SessionID, lease.LeaseID, lease.WorkspaceID, lease.WorkspaceContext, allowed,
			lease.RegistryVersion, lease.RegistrySHA256, browserIdleTimeoutMS, browserMaxLifetimeMS}
		return payload, nil
	})
}

func (e *Engine) SendBrowserCall(lease BrowserLease, callID, name string, args json.RawMessage) (*node.BrowserCall, error) {
	return e.Engine.SendBrowserCall(browserLeaseBinding(lease), callID, name, args)
}

func browserLeaseBinding(lease BrowserLease) node.BrowserLease {
	return node.BrowserLease{SessionID: lease.SessionID, LeaseID: lease.LeaseID,
		ManagerID: lease.ManagerID, ManagerEpoch: lease.ManagerEpoch, State: lease.State, Reclaimed: lease.Reclaimed}
}

type browserLeaseStore interface {
	BrowserLeaseBySession(context.Context, string) (BrowserLease, error)
	BrowserLeasesToClose(context.Context, string) ([]BrowserLease, error)
	MarkBrowserLeaseReclaimPending(context.Context, string) error
	MarkBrowserCloseSent(context.Context, string) error
	BrowserReady(context.Context, string, string, string, string) error
	BrowserOpenRejected(context.Context, string, string, string, string) error
	BrowserClosed(context.Context, string, string, string, bool) error
	CompleteBrowserCall(context.Context, string, string, string) error
}

type browserTransport struct{ browserLeaseStore }

func (s browserTransport) BrowserLeaseBinding(ctx context.Context, id string) (node.BrowserLease, error) {
	lease, err := s.BrowserLeaseBySession(ctx, id)
	return browserLeaseBinding(lease), err
}

func (s browserTransport) BrowserCloseBindings(ctx context.Context, id string) ([]node.BrowserLease, error) {
	leases, err := s.BrowserLeasesToClose(ctx, id)
	if err != nil {
		return nil, err
	}
	bindings := make([]node.BrowserLease, 0, len(leases))
	for _, lease := range leases {
		bindings = append(bindings, browserLeaseBinding(lease))
	}
	return bindings, nil
}
