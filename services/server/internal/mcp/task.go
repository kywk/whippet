package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/browser"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/corgi"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func (s *Service) callMCPTask(ctx context.Context, tool toolregistry.ToolDefinition, token core.AgentToken, canonical []byte) *sdk.CallToolResult {
	switch tool.Name {
	case "task_claim":
		var args struct {
			RequestID string `json:"requestId"`
		}
		if json.Unmarshal(canonical, &args) != nil || !core.ValidID(args.RequestID) {
			return mcpToolError()
		}
		if err := s.deps.Author.ExpireExternalClaims(ctx); err != nil {
			return mcpToolFailure(ctx)
		}
		task, err := s.deps.Author.ClaimExternalAuthor(ctx, token, args.RequestID)
		if err != nil {
			if errors.Is(err, core.ErrSkillUnavailable) {
				return mcpErrorCode("skill_unavailable")
			}
			return mcpWorkspaceWorkError(err)
		}
		return mcpBrowserResult(map[string]any{"task": task}, tool.Limits.MaxOutputBytes)
	case "task_heartbeat":
		var args struct {
			RunID     string `json:"runId"`
			AttemptID string `json:"attemptId"`
			LeaseID   string `json:"leaseId"`
		}
		if json.Unmarshal(canonical, &args) != nil || !validExternalIDs(args.RunID, args.AttemptID, args.LeaseID) {
			return mcpToolError()
		}
		result, err := s.deps.Author.HeartbeatExternalAuthor(ctx, token, args.RunID, args.AttemptID, args.LeaseID)
		if err != nil {
			return mcpToolError()
		}
		return mcpBrowserResult(result, tool.Limits.MaxOutputBytes)
	case "task_tool_call":
		var args struct {
			RunID     string          `json:"runId"`
			AttemptID string          `json:"attemptId"`
			LeaseID   string          `json:"leaseId"`
			CallID    string          `json:"callId"`
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if json.Unmarshal(canonical, &args) != nil || !validExternalIDs(args.RunID, args.AttemptID, args.LeaseID) || !core.ValidID(args.CallID) {
			return mcpToolError()
		}
		return s.callExternalTool(ctx, token, tool, args.RunID, args.AttemptID, args.LeaseID, args.CallID, args.Name, args.Arguments)
	case "task_submit":
		var args struct {
			RunID     string          `json:"runId"`
			AttemptID string          `json:"attemptId"`
			LeaseID   string          `json:"leaseId"`
			SubmitID  string          `json:"submitId"`
			Output    json.RawMessage `json:"output"`
		}
		if json.Unmarshal(canonical, &args) != nil || !validExternalIDs(args.RunID, args.AttemptID, args.LeaseID) || !core.ValidID(args.SubmitID) {
			return mcpToolError()
		}
		if _, err := s.deps.Author.ValidateExternalAuthorSubmission(ctx, token, args.RunID, args.Output); err != nil {
			return mcpToolError()
		}
		// A task-owned anonymous browser is closed before the formal validation can run.
		sessionID, err := s.deps.Author.ExternalBrowser(ctx, token, args.RunID, args.AttemptID, args.LeaseID)
		if err != nil {
			// A committed identical retry must remain readable after the claim turned terminal.
			result, e := s.deps.Author.SubmitExternalAuthor(ctx, token, args.RunID, args.AttemptID, args.LeaseID, args.SubmitID, args.Output)
			if e != nil {
				if errors.Is(e, corgi.ErrExternalPending) {
					return mcpBrowserError("busy")
				}
				return mcpToolError()
			}
			return mcpBrowserResult(result, tool.Limits.MaxOutputBytes)
		}
		if sessionID != nil {
			lease, e := s.deps.Browser.BrowserLeaseBySession(ctx, *sessionID)
			if e != nil || lease.TokenID != token.ID || lease.WorkspaceID != token.WorkspaceID {
				return mcpToolError()
			}
			if !lease.Reclaimed {
				_, e = s.deps.Browser.CloseBrowserLease(ctx, token, lease.SessionID, lease.LeaseID)
				if e != nil {
					return mcpToolFailure(ctx)
				}
				if s.deps.Runtime != nil {
					s.deps.Runtime.Wake()
				}
				return mcpBrowserError("busy")
			}
		}
		result, err := s.deps.Author.SubmitExternalAuthor(ctx, token, args.RunID, args.AttemptID, args.LeaseID, args.SubmitID, args.Output)
		if err != nil {
			if errors.Is(err, corgi.ErrExternalPending) {
				return mcpBrowserError("busy")
			}
			return mcpToolError()
		}
		if s.deps.Runtime != nil {
			s.deps.Runtime.Wake()
		}
		return mcpBrowserResult(result, tool.Limits.MaxOutputBytes)
	}
	return mcpToolError()
}

func validExternalIDs(runID, attemptID, leaseID string) bool {
	return core.ValidID(runID) && core.ValidID(attemptID) && core.ValidID(leaseID)
}

func (s *Service) callExternalTool(ctx context.Context, token core.AgentToken, outer toolregistry.ToolDefinition, runID, attemptID, leaseID, callID, name string, args []byte) *sdk.CallToolResult {
	registry, err := toolregistry.Load()
	if err != nil {
		return mcpToolFailure(ctx)
	}
	nested, ok := registry.Tool(name)
	if !ok {
		return mcpToolDenial(name)
	}
	canonical, err := toolregistry.ValidateArguments(nested, args)
	if err != nil {
		return mcpToolError()
	}
	receipt, ok := s.runExternalToolCall(ctx, token, runID, attemptID, leaseID, callID, name, canonical, nested, registry, outer.Limits.MaxOutputBytes)
	if !ok {
		return mcpToolDenial(name)
	}
	return externalToolMCPResult(receipt, name, outer.Limits.MaxOutputBytes)
}

// runExternalToolCall is the one reservation, execution and completion path for
// claim-scoped tools. MCP task_tool_call and Bridge tool calls (through a seat
// claim) both use it. ok=false means the reservation was refused.
func (s *Service) runExternalToolCall(ctx context.Context, token core.AgentToken, runID, attemptID, leaseID, callID, name string, canonical []byte, nested toolregistry.ToolDefinition, registry *toolregistry.ToolRegistry, outerLimit int) (author.ExternalToolReceipt, bool) {
	c, prior, replay, err := s.deps.Author.ReserveExternalToolCall(ctx, token, runID, attemptID, leaseID, callID, name, canonical, registry)
	if err != nil {
		return author.ExternalToolReceipt{}, false
	}
	if replay {
		return prior, true
	}
	toolCtx, cancel := context.WithTimeout(ctx, time.Duration(nested.Limits.TimeoutMS)*time.Millisecond)
	defer cancel()
	receipt := s.executeExternalTool(toolCtx, token, c, nested, callID, canonical)
	if len(receipt.Value) > outerLimit || len(receipt.Value) > nested.Limits.MaxOutputBytes {
		receipt = author.ExternalToolReceipt{Error: "tool_unavailable"}
	}
	cleanupCtx, done := context.WithTimeout(context.Background(), 3*time.Second)
	if err = s.deps.Author.CompleteExternalToolCall(cleanupCtx, runID, callID, receipt); err != nil {
		receipt = author.ExternalToolReceipt{Error: "unknown_result"}
	}
	done()
	return receipt, true
}

// ExecuteExternalTool serves one claim-scoped tool for a Bridge attempt whose
// seat claim already exists. The result is the shared receipt.
func (s *Service) ExecuteExternalTool(ctx context.Context, token core.AgentToken, runID, attemptID, leaseID, callID, name string, args []byte) author.ExternalToolReceipt {
	ctx = context.WithValue(ctx, seatAuthKey{}, token)
	registry, err := toolregistry.Load()
	if err != nil {
		return author.ExternalToolReceipt{Error: "tool_unavailable"}
	}
	nested, ok := registry.Tool(name)
	if !ok {
		return author.ExternalToolReceipt{Error: "tool_unavailable"}
	}
	canonical, err := toolregistry.ValidateArguments(nested, args)
	if err != nil {
		return author.ExternalToolReceipt{Error: "tool_unavailable"}
	}
	receipt, ok := s.runExternalToolCall(ctx, token, runID, attemptID, leaseID, callID, name, canonical, nested, registry, nested.Limits.MaxOutputBytes)
	if !ok {
		return author.ExternalToolReceipt{Error: "tool_unavailable"}
	}
	return receipt
}

func externalToolMCPResult(receipt author.ExternalToolReceipt, name string, limit int) *sdk.CallToolResult {
	if receipt.Error != "" {
		switch receipt.Error {
		case "busy", "unknown_result", "workspace_archiving", "workspace_archived":
			return mcpErrorCode(receipt.Error)
		case "tool_unavailable":
			return mcpToolDenial(name)
		}
		return mcpToolError()
	}
	if len(receipt.Value) == 0 {
		return mcpToolError()
	}
	return mcpBrowserResult(json.RawMessage(receipt.Value), limit)
}

func (s *Service) executeExternalTool(ctx context.Context, token core.AgentToken, c author.ExternalClaim, tool toolregistry.ToolDefinition, callID string, canonical []byte) author.ExternalToolReceipt {
	switch tool.Name {
	case "read_module_draft", "read_usecase_draft", "read_plan", "catalog_search", "catalog_next_page", "catalog_get", "propose_plan",
		"propose_custom_report", "request_custom_report_preview", "read_custom_report_preview":
		registry, err := toolregistry.Load()
		if err != nil {
			return author.ExternalToolReceipt{Error: "tool_unavailable"}
		}
		value, err := s.deps.Author.HarnessPlatformExternal(ctx, token, c, author.HarnessToolRequest{CallID: callID, Name: tool.Name, Arguments: canonical}, registry)
		if err != nil {
			return author.ExternalToolReceipt{Error: "tool_unavailable"}
		}
		raw, err := json.Marshal(value)
		if err != nil {
			return author.ExternalToolReceipt{Error: "tool_unavailable"}
		}
		if tool.Name == "request_custom_report_preview" && s.deps.Runtime != nil {
			s.deps.Runtime.Wake()
		}
		return author.ExternalToolReceipt{Value: raw}
	case "read_draft", "read_author_snapshot", "read_validation_report", "read_conversation_history":
		receipt, _ := s.deps.Author.ExternalReadTool(ctx, c, tool.Name, canonical)
		return receipt
	case "browser_navigate", "browser_snapshot", "browser_click", "browser_fill", "browser_login", core.BrowserLoginAccountTool:
		if s.deps.Runtime == nil {
			return author.ExternalToolReceipt{Error: "tool_unavailable", Reason: "browser_unavailable"}
		}
		var lease browser.BrowserLease
		var err error
		if c.BrowserSessionID == nil {
			status, statusErr := s.deps.Workspaces.ReadWorkStatus(ctx, c.WorkspaceID)
			if statusErr != nil {
				return author.ExternalToolReceipt{Error: "tool_unavailable"}
			}
			if code := workspacedomain.ErrorCode(status.WorkError()); code != "" {
				return author.ExternalToolReceipt{Error: code}
			}
			manager, epoch, ready := s.deps.Browser.WorkspaceBrowserEndpoint(ctx, c.WorkspaceID)
			if !ready {
				// No online browser-capable Manager with a free seat for this Workspace.
				return author.ExternalToolReceipt{Error: "busy", Reason: "browser_unavailable", Retryable: true}
			}
			registry, e := toolregistry.Load()
			if e != nil {
				return author.ExternalToolReceipt{Error: "tool_unavailable"}
			}
			var existed bool
			lease, existed, err = s.deps.Browser.OpenExternalBrowserLease(ctx, token, browser.ClaimKey{RunID: c.RunID, AttemptID: c.AttemptID, LeaseID: c.LeaseID}, manager, epoch, browser.PinRegistry(registry))
			if err != nil {
				if code := workspacedomain.ErrorCode(err); code != "" {
					return author.ExternalToolReceipt{Error: code}
				}
				if errors.Is(err, browser.ErrScopeInvalid) {
					return author.ExternalToolReceipt{Error: "tool_unavailable"}
				}
				return author.ExternalToolReceipt{Error: "busy", Retryable: true}
			}
			if !existed {
				if err = s.deps.Runtime.SendBrowserOpen(ctx, lease); err != nil {
					_ = s.deps.Browser.MarkBrowserLeaseReclaimPending(ctx, lease.ManagerID)
					s.deps.Runtime.Wake()
					return author.ExternalToolReceipt{Error: "unknown_result"}
				}
			}
		} else {
			lease, err = s.deps.Browser.BrowserLeaseBySession(ctx, *c.BrowserSessionID)
			if err != nil {
				return author.ExternalToolReceipt{Error: "tool_unavailable"}
			}
		}
		if lease.State == "opening" {
			wait, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			ticker := time.NewTicker(100 * time.Millisecond)
			defer ticker.Stop()
			for lease.State == "opening" {
				select {
				case <-wait.Done():
					return author.ExternalToolReceipt{Error: "busy", Retryable: true}
				case <-ticker.C:
					lease, err = s.deps.Browser.BrowserLeaseOwned(wait, token, lease.SessionID, lease.LeaseID)
					if err != nil {
						return author.ExternalToolReceipt{Error: "tool_unavailable"}
					}
				}
			}
		}
		if lease.State != "ready" || lease.Reclaimed {
			return author.ExternalToolReceipt{Error: "tool_unavailable"}
		}
		if bound, err := s.deps.Author.ExternalBrowser(ctx, token, c.RunID, c.AttemptID, c.LeaseID); err != nil || bound == nil || *bound != lease.SessionID {
			return author.ExternalToolReceipt{Error: "tool_unavailable"}
		}
		response := s.callMCPBrowserActionOwned(ctx, tool, token, lease.SessionID, lease.LeaseID, callID, canonical, &c.RunID)
		if response == nil {
			return author.ExternalToolReceipt{Error: "unknown_result"}
		}
		if response.IsError {
			if structured, ok := response.StructuredContent.(map[string]any); ok {
				if code, ok := structured["error"].(string); ok && (code == "busy" || code == "unknown_result") {
					return author.ExternalToolReceipt{Error: code}
				}
			}
			return author.ExternalToolReceipt{Error: "tool_unavailable"}
		}
		raw, err := json.Marshal(response.StructuredContent)
		if err != nil {
			return author.ExternalToolReceipt{Error: "unknown_result"}
		}
		return author.ExternalToolReceipt{Value: raw}
	}
	return author.ExternalToolReceipt{Error: "tool_unavailable"}
}
