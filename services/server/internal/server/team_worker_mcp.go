package server

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (a *API) newTeamWorkerMCPHandler(p *Postgres, team, author *ToolRegistry) http.Handler {
	if team == nil || team.Version != "1.0" {
		return nil
	}
	worker := mcp.NewServer(&mcp.Implementation{Name: "whippet", Version: "0.16"}, nil)
	names := []string{"team_worker_register", "team_worker_heartbeat", "task_claim", "task_heartbeat", "task_tool_call", "task_submit"}
	for _, name := range names {
		registry := author
		if strings.HasPrefix(name, "team_") {
			registry = team
		}
		tool, found := registry.tool(name)
		if !found || tool.Side != "server" || tool.Effect != "queue" {
			return nil
		}
		worker.AddTool(&mcp.Tool{Name: name, Description: tool.Description, InputSchema: tool.InputSchema}, func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			if strings.HasPrefix(tool.Name, "task_") {
				return a.callMCPTool(ctx, p, tool, request)
			}
			return a.callWorkerTeamTool(ctx, p, tool, request), nil
		})
	}
	worker.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, request mcp.Request) (mcp.Result, error) {
			if method == "tools/call" {
				params, ok := request.GetParams().(*mcp.CallToolParamsRaw)
				if !ok || !slices.Contains(names, params.Name) {
					if token, err := a.recheckAgent(ctx, p); err == nil && token.TeamWorkerID != "" && ok {
						if _, known := team.tool(params.Name); known {
							a.recordTeamWorkerDenial(ctx, p, token, params.Name, "tool_unavailable", teamAuditRequest{})
						}
					}
					return mcpErrorCode("tool_unavailable"), nil
				}
			}
			return next(ctx, method, request)
		}
	})
	if !addMCPResources(worker, author, a, p) {
		return nil
	}
	return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return worker },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
}

func (a *API) callWorkerTeamTool(ctx context.Context, p *Postgres, tool ToolDefinition, request *mcp.CallToolRequest) *mcp.CallToolResult {
	token, err := a.recheckAgent(ctx, p)
	if err != nil || token.TeamWorkerID == "" || request == nil || request.Params == nil {
		return mcpErrorCode("tool_unavailable")
	}
	raw := request.Params.Arguments
	if len(raw) > tool.Limits.MaxInputBytes || strictJSONNoDuplicates(raw) != nil {
		return mcpErrorCode("invalid_request")
	}
	args, err := validateToolArguments(tool, raw)
	if err != nil {
		return mcpErrorCode("invalid_request")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(tool.Limits.TimeoutMS)*time.Millisecond)
	defer cancel()
	var reply teamWorkerRegistrationReply
	details := teamAuditDetails(args)
	var attempt *teamClaimKey
	if tool.Name == "team_worker_register" {
		var reg teamWorkerRegisterRequest
		if decodeManagementJSON(args, &reg) != nil {
			return mcpErrorCode("invalid_request")
		}
		reply, err = p.registerTeamWorker(ctx, token, reg)
		attempt = reg.Attempt
	} else {
		var heartbeat teamWorkerHeartbeatRequest
		if decodeManagementJSON(args, &heartbeat) != nil {
			return mcpErrorCode("invalid_request")
		}
		reply, err = p.heartbeatTeamWorker(ctx, token, heartbeat)
		attempt = heartbeat.Attempt
	}
	if err != nil {
		code := teamErrorCode(err)
		if attempt != nil {
			details.RunID, details.AttemptID = attempt.RunID, attempt.AttemptID
		}
		a.recordTeamWorkerDenial(ctx, p, token, tool.Name, code, details)
		return mcpErrorCode(code)
	}
	if a.engine != nil {
		a.engine.Wake()
	}
	return mcpBrowserResult(reply, tool.Limits.MaxOutputBytes)
}

func (p *Postgres) teamWorkerResourceAllowed(ctx context.Context, token AgentToken, skill string) bool {
	var allowed bool
	err := p.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM external_author_claims c JOIN team_dispatches d ON d.attempt_id=c.attempt_id
 JOIN runs r ON r.id=c.run_id WHERE c.token_id=$1 AND d.worker_id=$2 AND c.workspace_id=$3 AND c.state='active'
 AND c.expires_at>clock_timestamp() AND c.deadline_at>clock_timestamp() AND r.status='running'
 AND EXISTS(SELECT FROM jsonb_array_elements(r.author_payload->'skills') s WHERE s->>'id'=$4))`,
		token.ID, token.TeamWorkerID, token.WorkspaceID, skill).Scan(&allowed)
	return err == nil && allowed
}
