package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/whippet/whippet/services/server/internal/browser"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/corgi"
	"github.com/whippet/whippet/services/server/internal/node"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func mcpBrowserResult(value any, limit int) *sdk.CallToolResult {
	data, err := json.Marshal(value)
	if err != nil || len(data) > limit {
		return mcpToolError()
	}
	var structured map[string]any
	if json.Unmarshal(data, &structured) != nil || structured == nil {
		return mcpToolError()
	}
	return &sdk.CallToolResult{StructuredContent: structured, Content: []sdk.Content{&sdk.TextContent{Text: string(data)}}}
}

func mcpBrowserError(code string) *sdk.CallToolResult {
	if !node.ValidBrowserError(code) {
		code = "session_unavailable"
	}
	return mcpErrorCode(code)
}

func mcpBrowserMeta(req *sdk.CallToolRequest) (string, string, string, bool) {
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
	if !sOK || !lOK || !cOK || !core.ValidID(sessionID) || !core.ValidID(leaseID) || !core.ValidID(callID) {
		return "", "", "", false
	}
	return sessionID, leaseID, callID, true
}

func (s *Service) callMCPBrowser(ctx context.Context, tool toolregistry.ToolDefinition, token core.AgentToken, req *sdk.CallToolRequest, canonical []byte) *sdk.CallToolResult {
	switch tool.Name {
	case "browser_session_open":
		var args struct {
			RequestID string `json:"requestId"`
		}
		if json.Unmarshal(canonical, &args) != nil || !core.ValidID(args.RequestID) {
			return mcpToolError()
		}
		previous, err := s.deps.Browser.BrowserLeaseByRequest(ctx, token.ID, args.RequestID)
		if err == nil {
			return s.browserLeaseResult(ctx, previous, tool.Limits.MaxOutputBytes)
		}
		if !errors.Is(err, core.ErrNotFound) || s.deps.Runtime == nil {
			return mcpToolFailure(ctx)
		}
		workspace, err := s.deps.Workspaces.Workspace(ctx, token.WorkspaceID)
		if err != nil {
			return mcpToolFailure(ctx)
		}
		if err := workspace.Management.State.WorkError(); err != nil {
			return mcpWorkspaceWorkError(err)
		}
		if err := s.deps.Browser.RequireBrowserTarget(ctx, token.WorkspaceID); errors.Is(err, corgi.ErrUnavailable) {
			return mcpWorkspaceWorkError(err)
		} else if err != nil {
			return mcpToolFailure(ctx)
		}
		managerID, epoch, ready := s.deps.Runtime.WorkspaceBrowserEndpoint(ctx, token.WorkspaceID)
		if !ready {
			return mcpToolError()
		}
		registry, err := toolregistry.Load()
		if err != nil {
			return mcpToolFailure(ctx)
		}
		lease, existed, err := s.deps.Browser.OpenBrowserLease(ctx, token, args.RequestID, managerID, epoch, browser.PinRegistry(registry), workspace)
		if err != nil {
			return mcpWorkspaceWorkError(err)
		}
		if existed {
			return s.browserLeaseResult(ctx, lease, tool.Limits.MaxOutputBytes)
		}
		if err := s.deps.Runtime.SendBrowserOpen(ctx, lease); err != nil {
			_ = s.deps.Browser.MarkBrowserLeaseReclaimPending(ctx, lease.ManagerID)
			s.deps.Runtime.Wake()
			lease.State = "reclaim_pending"
			return s.browserLeaseResult(ctx, lease, tool.Limits.MaxOutputBytes)
		}
		wait, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for lease.State == "opening" {
			select {
			case <-wait.Done():
				return s.browserLeaseResult(ctx, lease, tool.Limits.MaxOutputBytes)
			case <-ticker.C:
				current, err := s.deps.Browser.BrowserLeaseOwned(wait, token, lease.SessionID, lease.LeaseID)
				if err != nil {
					return mcpToolFailure(ctx)
				}
				lease = current
			}
		}
		return s.browserLeaseResult(ctx, lease, tool.Limits.MaxOutputBytes)
	case "browser_session_status", "browser_session_close":
		var args struct {
			SessionID string `json:"sessionId"`
			LeaseID   string `json:"leaseId"`
		}
		if json.Unmarshal(canonical, &args) != nil || !core.ValidID(args.SessionID) || !core.ValidID(args.LeaseID) {
			return mcpToolError()
		}
		var lease browser.BrowserLease
		var err error
		if tool.Name == "browser_session_status" {
			lease, err = s.deps.Browser.BrowserLeaseOwned(ctx, token, args.SessionID, args.LeaseID)
		} else {
			lease, err = s.deps.Browser.CloseBrowserLease(ctx, token, args.SessionID, args.LeaseID)
			if err == nil && s.deps.Runtime != nil {
				s.deps.Runtime.EndLiveBrowserSession(args.SessionID)
				s.deps.Runtime.Wake()
			}
		}
		if err != nil {
			return mcpToolError()
		}
		return s.browserLeaseResult(ctx, lease, tool.Limits.MaxOutputBytes)
	case "browser_navigate", "browser_snapshot", "browser_click", "browser_fill", "browser_login", core.BrowserLoginAccountTool:
		return s.callMCPBrowserAction(ctx, tool, token, req, canonical)
	default:
		return mcpToolError()
	}
}

func (s *Service) browserLeaseResult(ctx context.Context, lease browser.BrowserLease, limit int) *sdk.CallToolResult {
	lease, err := s.deps.Browser.WithTestAccounts(ctx, lease)
	if err != nil {
		return mcpToolFailure(ctx)
	}
	return mcpBrowserResult(lease, limit)
}

func (s *Service) callMCPBrowserAction(ctx context.Context, tool toolregistry.ToolDefinition, token core.AgentToken, req *sdk.CallToolRequest, canonical []byte) *sdk.CallToolResult {
	sessionID, leaseID, callID, ok := mcpBrowserMeta(req)
	if !ok {
		return mcpToolError()
	}
	return s.callMCPBrowserActionOwned(ctx, tool, token, sessionID, leaseID, callID, canonical, nil)
}

func (s *Service) callMCPBrowserActionOwned(ctx context.Context, tool toolregistry.ToolDefinition, token core.AgentToken, sessionID, leaseID, callID string, canonical []byte, authorRunID *string) *sdk.CallToolResult {
	if s.deps.Runtime == nil {
		return mcpToolDenial(tool.Name)
	}
	if tool.Name == core.BrowserLoginAccountTool {
		account, target, err := workspacedomain.DecodeAccountToolArguments(canonical)
		if err != nil {
			return mcpToolError()
		}
		canonical = browser.AccountToolPayload(account, target)
	}
	lease, err := s.deps.Browser.BrowserLeaseOwned(ctx, token, sessionID, leaseID)
	if err != nil || lease.State != "ready" || lease.Reclaimed {
		return mcpToolDenial(tool.Name)
	}
	if err = s.deps.Browser.RenewBrowser(ctx, lease); err != nil {
		return mcpToolDenial(tool.Name)
	}
	existed, err := s.deps.Browser.ReserveBrowserCall(ctx, token, lease, callID, tool.Name, canonical, authorRunID)
	if err != nil {
		if errors.Is(err, browser.ErrScopeInvalid) {
			_, _ = s.deps.Browser.CloseBrowserLease(ctx, token, sessionID, leaseID)
			s.deps.Runtime.EndLiveBrowserSession(sessionID)
			s.deps.Runtime.Wake()
		}
		if errors.Is(err, browser.ErrBusy) {
			return mcpBrowserError("busy")
		}
		return mcpToolDenial(tool.Name)
	}
	if existed {
		result, code, found, complete := s.deps.Runtime.BrowserCachedCall(sessionID, callID)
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
	if _, err := s.recheckAgent(ctx); err != nil {
		_ = s.deps.Browser.UnknownBrowserCall(ctx, sessionID, callID)
		return mcpToolDenial(tool.Name)
	}
	flight, err := s.deps.Runtime.SendBrowserCall(lease, callID, tool.Name, json.RawMessage(canonical))
	if err != nil {
		_ = s.deps.Browser.UnknownBrowserCall(ctx, sessionID, callID)
		_ = s.deps.Browser.MarkBrowserLeaseReclaimPending(ctx, lease.ManagerID)
		s.deps.Runtime.Wake()
		return mcpBrowserError("unknown_result")
	}
	result, code := s.deps.Runtime.AwaitBrowserCall(ctx, flight)
	if code != "" || len(result) == 0 {
		if code == "unknown_result" {
			cleanupCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			_ = s.deps.Browser.UnknownBrowserCall(cleanupCtx, sessionID, callID)
			_, _ = s.deps.Browser.CloseBrowserLease(cleanupCtx, token, sessionID, leaseID)
			cancel()
			s.deps.Runtime.Wake()
		}
		if code == "" {
			code = "unknown_result"
		}
		return mcpBrowserError(code)
	}
	if _, err := s.recheckAgent(ctx); err != nil {
		return mcpToolDenial(tool.Name)
	}
	return mcpBrowserResult(json.RawMessage(result), tool.Limits.MaxOutputBytes)
}
