package server

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/whippet/whippet/services/server/internal/node"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func mcpBrowserResult(value any, limit int) *mcp.CallToolResult {
	data, err := json.Marshal(value)
	if err != nil || len(data) > limit {
		return mcpToolError()
	}
	var structured map[string]any
	if json.Unmarshal(data, &structured) != nil || structured == nil {
		return mcpToolError()
	}
	return &mcp.CallToolResult{StructuredContent: structured, Content: []mcp.Content{&mcp.TextContent{Text: string(data)}}}
}

func mcpBrowserError(code string) *mcp.CallToolResult {
	if !node.ValidBrowserError(code) {
		code = "session_unavailable"
	}
	return mcpErrorCode(code)
}

func mcpBrowserMeta(req *mcp.CallToolRequest) (string, string, string, bool) {
	if req == nil || req.Params == nil {
		return "", "", "", false
	}
	whippet, ok := req.Params.GetMeta()["whippet"].(map[string]any)
	if !ok || len(whippet) != 3 {
		return "", "", "", false
	}
	sessionID, sOK := whippet["sessionId"].(string)
	leaseID, lOK := whippet["leaseId"].(string)
	callID, cOK := whippet["callId"].(string)
	if !sOK || !lOK || !cOK || !ValidID(sessionID) || !ValidID(leaseID) || !ValidID(callID) {
		return "", "", "", false
	}
	return sessionID, leaseID, callID, true
}

func (a *API) callMCPBrowser(ctx context.Context, p *Postgres, tool ToolDefinition, token AgentToken, req *mcp.CallToolRequest, canonical []byte) *mcp.CallToolResult {
	switch tool.Name {
	case "browser_session_open":
		var args struct {
			RequestID string `json:"requestId"`
		}
		if json.Unmarshal(canonical, &args) != nil || !ValidID(args.RequestID) {
			return mcpToolError()
		}
		previous, err := p.BrowserLeaseByRequest(ctx, token.ID, args.RequestID)
		if err == nil {
			return p.browserLeaseResult(ctx, previous, tool.Limits.MaxOutputBytes)
		}
		if !errors.Is(err, ErrNotFound) || a.engine == nil {
			return mcpToolFailure(ctx)
		}
		workspace, err := p.Workspace(ctx, token.WorkspaceID)
		if err != nil {
			return mcpToolFailure(ctx)
		}
		if err := workspace.Management.State.WorkError(); err != nil {
			return mcpWorkspaceWorkError(err)
		}
		config, err := readGatewayWorkspaceConfig(ctx, p.DB, token.WorkspaceID, nil)
		if errors.Is(err, ErrNotFound) || p.gateway == nil || err == nil && config.BrowserTarget == nil {
			return mcpWorkspaceWorkError(errGatewayUnavailable)
		}
		if err != nil {
			return mcpToolFailure(ctx)
		}
		managerID, epoch, ready := a.engine.workspaceBrowserEndpoint(ctx, token.WorkspaceID)
		if !ready {
			return mcpToolError()
		}
		registry, err := loadToolRegistry()
		if err != nil {
			return mcpToolFailure(ctx)
		}
		lease, existed, err := p.OpenBrowserLease(ctx, token, args.RequestID, managerID, epoch, registry, workspace)
		if err != nil {
			return mcpWorkspaceWorkError(err)
		}
		if existed {
			return p.browserLeaseResult(ctx, lease, tool.Limits.MaxOutputBytes)
		}
		if err := a.engine.SendBrowserOpen(ctx, lease); err != nil {
			_ = p.MarkBrowserLeaseReclaimPending(ctx, lease.ManagerID)
			a.engine.Wake()
			lease.State = "reclaim_pending"
			return p.browserLeaseResult(ctx, lease, tool.Limits.MaxOutputBytes)
		}
		wait, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for lease.State == "opening" {
			select {
			case <-wait.Done():
				return p.browserLeaseResult(ctx, lease, tool.Limits.MaxOutputBytes)
			case <-ticker.C:
				current, err := p.BrowserLeaseOwned(wait, token, lease.SessionID, lease.LeaseID)
				if err != nil {
					return mcpToolFailure(ctx)
				}
				lease = current
			}
		}
		return p.browserLeaseResult(ctx, lease, tool.Limits.MaxOutputBytes)
	case "browser_session_status", "browser_session_close":
		var args struct {
			SessionID string `json:"sessionId"`
			LeaseID   string `json:"leaseId"`
		}
		if json.Unmarshal(canonical, &args) != nil || !ValidID(args.SessionID) || !ValidID(args.LeaseID) {
			return mcpToolError()
		}
		var lease BrowserLease
		var err error
		if tool.Name == "browser_session_status" {
			lease, err = p.BrowserLeaseOwned(ctx, token, args.SessionID, args.LeaseID)
		} else {
			lease, err = p.CloseBrowserLease(ctx, token, args.SessionID, args.LeaseID)
			if err == nil && a.engine != nil {
				a.engine.EndLiveBrowserSession(args.SessionID)
				a.engine.Wake()
			}
		}
		if err != nil {
			return mcpToolError()
		}
		return p.browserLeaseResult(ctx, lease, tool.Limits.MaxOutputBytes)
	case "browser_navigate", "browser_snapshot", "browser_click", "browser_fill", "browser_login", browserLoginAccountTool:
		return a.callMCPBrowserAction(ctx, p, tool, token, req, canonical)
	default:
		return mcpToolError()
	}
}

func (p *Postgres) browserLeaseResult(ctx context.Context, lease BrowserLease, limit int) *mcp.CallToolResult {
	lease.TestAccounts = []AccountDescriptor{}
	if lease.State == "ready" && !lease.Reclaimed && lease.DeadlineAt.After(time.Now()) &&
		p.ReadyForWorkspaceLogin() && lease.accountToolPinned() {
		w, _, err := workspacedomain.ReadCore(ctx, p.DB, lease.WorkspaceID, false)
		if err != nil {
			return mcpToolFailure(ctx)
		}
		snapshot, err := browserLeaseScope(ctx, p.DB, w, lease)
		if err == nil {
			for _, descriptor := range snapshot.TestAccounts {
				filtered := descriptor
				filtered.Sites = []AccountSiteDescriptor{}
				for _, site := range descriptor.Sites {
					binding := workspacedomain.SnapshotAccountBinding(snapshot, w.ID, descriptor.AccountID, site.TargetOrigin)
					if binding != nil && workspacedomain.FormalAccountBindingAllowed(ctx, p.DB, w, *binding) == nil {
						filtered.Sites = append(filtered.Sites, site)
					}
				}
				if len(filtered.Sites) > 0 {
					lease.TestAccounts = append(lease.TestAccounts, filtered)
				}
			}
		}
	}
	return mcpBrowserResult(lease, limit)
}

func (a *API) callMCPBrowserAction(ctx context.Context, p *Postgres, tool ToolDefinition, token AgentToken, req *mcp.CallToolRequest, canonical []byte) *mcp.CallToolResult {
	sessionID, leaseID, callID, ok := mcpBrowserMeta(req)
	if !ok {
		return mcpToolError()
	}
	return a.callMCPBrowserActionOwned(ctx, p, tool, token, sessionID, leaseID, callID, canonical, nil)
}

func (a *API) callMCPBrowserActionOwned(ctx context.Context, p *Postgres, tool ToolDefinition, token AgentToken, sessionID, leaseID, callID string, canonical []byte, authorRunID *string) *mcp.CallToolResult {
	if a.engine == nil {
		return mcpToolDenial(tool.Name)
	}
	if tool.Name == browserLoginAccountTool {
		account, target, err := workspacedomain.DecodeAccountToolArguments(canonical)
		if err != nil {
			return mcpToolError()
		}
		canonical = accountToolPayload(account, target)
	}
	lease, err := p.BrowserLeaseOwned(ctx, token, sessionID, leaseID)
	if err != nil || lease.State != "ready" || lease.Reclaimed {
		return mcpToolDenial(tool.Name)
	}
	if err = p.gatewayBrowserAction(ctx, lease); err != nil {
		return mcpToolDenial(tool.Name)
	}
	existed, err := p.ReserveBrowserCall(ctx, token, lease, callID, tool.Name, canonical, authorRunID)
	if err != nil {
		if errors.Is(err, errBrowserScopeInvalid) {
			_, _ = p.CloseBrowserLease(ctx, token, sessionID, leaseID)
			a.engine.EndLiveBrowserSession(sessionID)
			a.engine.Wake()
		}
		if errors.Is(err, errBrowserBusy) {
			return mcpBrowserError("busy")
		}
		return mcpToolDenial(tool.Name)
	}
	if existed {
		result, code, found, complete := a.engine.BrowserCachedCall(sessionID, callID)
		if !found {
			return mcpBrowserError("unknown_result")
		}
		if !complete {
			return mcpBrowserError("busy")
		}
		if code != "" {
			return mcpBrowserError(code)
		}
		return mcpBrowserResult(json.RawMessage(result), tool.Limits.MaxOutputBytes)
	}
	if _, err := a.recheckAgent(ctx, p); err != nil {
		_ = p.UnknownBrowserCall(ctx, sessionID, callID)
		return mcpToolDenial(tool.Name)
	}
	flight, err := a.engine.SendBrowserCall(lease, callID, tool.Name, json.RawMessage(canonical))
	if err != nil {
		_ = p.UnknownBrowserCall(ctx, sessionID, callID)
		_ = p.MarkBrowserLeaseReclaimPending(ctx, lease.ManagerID)
		a.engine.Wake()
		return mcpBrowserError("unknown_result")
	}
	result, code := a.engine.AwaitBrowserCall(ctx, flight)
	if code != "" || len(result) == 0 {
		if code == "unknown_result" {
			cleanupCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			_ = p.UnknownBrowserCall(cleanupCtx, sessionID, callID)
			_, _ = p.CloseBrowserLease(cleanupCtx, token, sessionID, leaseID)
			cancel()
			a.engine.Wake()
		}
		if code == "" {
			code = "unknown_result"
		}
		return mcpBrowserError(code)
	}
	if _, err := a.recheckAgent(ctx, p); err != nil {
		return mcpToolDenial(tool.Name)
	}
	return mcpBrowserResult(json.RawMessage(result), tool.Limits.MaxOutputBytes)
}
