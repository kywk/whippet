package mcp

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/whippet/whippet/services/server/internal/browser"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/corgi"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

var mcpExposedTools = []string{
	"catalog_search", "catalog_get",
	"browser_session_open", "browser_session_status", "browser_session_close",
	"browser_navigate", "browser_snapshot", "browser_click", "browser_fill", "browser_login",
	"task_claim", "task_heartbeat", "task_tool_call", "task_submit",
	"draft_create", "draft_get", "author_start", "validation_request", "validation_report",
}

func mcpToolConnected(tool toolregistry.ToolDefinition) bool {
	switch tool.Name {
	case "catalog_search", "catalog_get", "browser_session_status":
		return tool.Side == "server" && tool.Effect == "read"
	case "browser_session_open", "browser_session_close":
		return tool.Side == "server" && tool.Effect == "queue"
	case "browser_navigate", "browser_snapshot", "browser_click", "browser_fill", "browser_login":
		return tool.Side == "worker" && tool.Effect == "browser"
	case core.BrowserLoginAccountTool:
		return browser.IsAccountTool(tool)
	case "task_claim", "task_heartbeat", "task_tool_call", "task_submit":
		return tool.Side == "server" && tool.Effect == "queue"
	case "draft_create", "author_start", "validation_request":
		return tool.Side == "server" && tool.Effect == "queue"
	case "draft_get", "validation_report":
		return tool.Side == "server" && tool.Effect == "read"
	}
	return false
}

func mcpToolError() *sdk.CallToolResult {
	return &sdk.CallToolResult{IsError: true, Content: []sdk.Content{&sdk.TextContent{Text: "tool unavailable"}}}
}

func mcpErrorCode(code string) *sdk.CallToolResult {
	return &sdk.CallToolResult{IsError: true, StructuredContent: map[string]any{"error": code}, Content: []sdk.Content{&sdk.TextContent{Text: code}}}
}

func mcpToolDenial(name string) *sdk.CallToolResult {
	if name == core.BrowserLoginAccountTool {
		return mcpErrorCode("tool_unavailable")
	}
	return mcpToolError()
}

func mcpWorkspaceWorkError(err error) *sdk.CallToolResult {
	if errors.Is(err, corgi.ErrUnavailable) {
		return mcpErrorCode("gateway_unavailable")
	}
	if errors.Is(err, core.ErrManagementClaimPaused) || errors.Is(err, core.ErrManagementNotReady) {
		return mcpErrorCode(err.Error())
	}
	if code := workspace.ErrorCode(err); code != "" {
		return mcpErrorCode(code)
	}
	return mcpToolError()
}

func mcpToolFailure(ctx context.Context) *sdk.CallToolResult {
	if state, ok := ctx.Value(mcpAuditStateKey{}).(*mcpAuditState); ok {
		state.failed = true
	}
	return mcpToolError()
}

func (s *Service) callTool(ctx context.Context, tool toolregistry.ToolDefinition, req *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
	if req == nil || req.Params == nil || req.Params.Name != tool.Name {
		return mcpToolError(), nil
	}
	token, err := s.recheckAgent(ctx)
	if err != nil {
		return mcpToolError(), nil
	}
	if len(req.Params.Arguments) > tool.Limits.MaxInputBytes || core.StrictJSONNoDuplicates(req.Params.Arguments) != nil {
		return mcpToolError(), nil
	}
	canonical, err := toolregistry.ValidateArguments(tool, req.Params.Arguments)
	if err != nil {
		return mcpToolError(), nil
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(tool.Limits.TimeoutMS)*time.Millisecond)
	defer cancel()
	if strings.HasPrefix(tool.Name, "browser_") {
		return s.callMCPBrowser(ctx, tool, token, req, canonical), nil
	}
	if strings.HasPrefix(tool.Name, "task_") {
		return s.callMCPTask(ctx, tool, token, canonical), nil
	}
	if tool.Name == "draft_create" || tool.Name == "draft_get" || tool.Name == "author_start" || tool.Name == "validation_request" || tool.Name == "validation_report" {
		return s.callMCPInteractive(ctx, tool, token, canonical), nil
	}
	var output any
	switch tool.Name {
	case "catalog_search":
		var tx *sql.Tx
		tx, err = s.store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return mcpToolFailure(ctx), nil
		}
		defer tx.Rollback()
		output, err = s.deps.Tests.SearchToolCatalog(ctx, tx, token.WorkspaceID, canonical)
		if err == nil {
			err = tx.Commit()
		}
	case "catalog_get":
		var args struct {
			ModuleVersionID string `json:"moduleVersionId"`
		}
		if json.Unmarshal(canonical, &args) != nil {
			return mcpToolError(), nil
		}
		version, readErr := s.deps.Tests.ReadPublishedCatalogVersion(ctx, args.ModuleVersionID, token.WorkspaceID)
		err = readErr
		output = map[string]any{"testId": version.TestID, "versionId": version.VersionID, "script": version.Script, "scriptOrigin": version.ScriptOrigin, "module": version.Module}
	default:
		return mcpToolError(), nil
	}
	if err != nil {
		return mcpToolFailure(ctx), nil
	}
	data, err := json.Marshal(output)
	if err != nil || len(data) > tool.Limits.MaxOutputBytes {
		return mcpToolFailure(ctx), nil
	}
	var structured map[string]any
	if json.Unmarshal(data, &structured) != nil {
		return mcpToolFailure(ctx), nil
	}
	return &sdk.CallToolResult{StructuredContent: structured, Content: []sdk.Content{&sdk.TextContent{Text: string(data)}}}, nil
}
