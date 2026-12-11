package server

import (
	"context"
	"encoding/json"

	"github.com/whippet/whippet/services/server/internal/browser"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/node"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func (e *Engine) BrowserEndpoint() (string, string, bool) {
	return e.ReadyManager("")
}

func (e *Engine) WorkspaceBrowserEndpoint(ctx context.Context, workspace string) (string, string, bool) {
	if e.browser == nil {
		return e.BrowserEndpoint()
	}
	return e.browser.WorkspaceBrowserEndpoint(ctx, workspace)
}

func (e *Engine) browserBinding(ctx context.Context, session, lease string, start bool) (node.BrowserSessionTarget, error) {
	if start {
		return e.browser.BrowserSessionLiveTarget(ctx, session, lease)
	}
	current, err := e.browser.BrowserLeaseBySession(ctx, session)
	return node.BrowserSessionTarget{LeaseID: current.LeaseID, ManagerID: current.ManagerID, ManagerEpoch: current.ManagerEpoch}, err
}

const browserIdleTimeoutMS = 600000
const browserMaxLifetimeMS = 1800000

var browserAllowedTools = []string{"browser_navigate", "browser_snapshot", "browser_click", "browser_fill", "browser_login"}

func (e *Engine) SendBrowserOpen(ctx context.Context, lease browser.BrowserLease) error {
	return e.Engine.SendBrowserOpen(ctx, browserLeaseBinding(lease), func(ctx context.Context) (any, error) {
		if e.browser != nil {
			// A close can overtake an admitted lease before its open is sent.
			// The node lock prevents opening it after the close frame is sent.
			if ready, err := e.browser.OpenPending(ctx, lease.SessionID); err != nil || !ready {
				return nil, err
			}
		}
		allowed := browserAllowedTools
		snapshot, err := workspacedomain.DecodeContext(lease.WorkspaceContext)
		if err != nil {
			return nil, err
		}
		if snapshot != nil && len(snapshot.AccountBindings) != 0 && browserAccountToolPinned(lease) {
			allowed = append(append([]string(nil), allowed...), core.BrowserLoginAccountTool)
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

func browserAccountToolPinned(lease browser.BrowserLease) bool {
	registry, err := toolregistry.Load()
	return err == nil && browser.PinRegistry(registry).MatchesAccountTool(lease)
}

func (e *Engine) SendBrowserCall(lease browser.BrowserLease, callID, name string, args json.RawMessage) (*node.BrowserCall, error) {
	return e.Engine.SendBrowserCall(browserLeaseBinding(lease), callID, name, args)
}

func browserLeaseBinding(lease browser.BrowserLease) node.BrowserLease {
	return node.BrowserLease{SessionID: lease.SessionID, LeaseID: lease.LeaseID,
		ManagerID: lease.ManagerID, ManagerEpoch: lease.ManagerEpoch, State: lease.State, Reclaimed: lease.Reclaimed}
}

type BrowserTransport interface {
	WorkspaceBrowserEndpoint(context.Context, string) (string, string, bool)
	BrowserSessionLiveTarget(context.Context, string, string) (node.BrowserSessionTarget, error)
	OpenPending(context.Context, string) (bool, error)
	BrowserLeaseBySession(context.Context, string) (browser.BrowserLease, error)
	BrowserLeasesToClose(context.Context, string) ([]browser.BrowserLease, error)
	MarkBrowserLeaseReclaimPending(context.Context, string) error
	MarkBrowserCloseSent(context.Context, string) error
	BrowserReady(context.Context, string, string, string, string) error
	BrowserOpenRejected(context.Context, string, string, string, string) error
	BrowserClosed(context.Context, string, string, string, bool) error
	CompleteBrowserCall(context.Context, string, string, string) error
}

type browserTransport struct{ BrowserTransport }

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
