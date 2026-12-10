package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type teamMCPPrincipalKey struct{}

var teamSupervisorTools = []string{"team_register", "team_status", "team_heartbeat", "team_probe_start", "team_probe_report",
	"team_list_workers", "team_list_tasks", "team_launch", "team_dispatch", "team_set_accepting", "team_cancel", "team_stop"}

func (a *API) newTeamMCPHandler(p *Postgres, registry *ToolRegistry) http.Handler {
	if registry == nil || registry.Version != "1.0" {
		return nil
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "whippet", Version: "0.16"}, nil)
	for _, name := range teamSupervisorTools {
		tool, found := registry.tool(name)
		expectedEffect := "queue"
		if name == "team_status" || name == "team_list_workers" || name == "team_list_tasks" {
			expectedEffect = "read"
		}
		if !found || tool.Side != "server" || tool.Effect != expectedEffect {
			return nil
		}
		server.AddTool(&mcp.Tool{Name: name, Description: tool.Description, InputSchema: tool.InputSchema}, func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return a.callTeamMCP(ctx, p, tool, request), nil
		})
	}
	server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, request mcp.Request) (mcp.Result, error) {
			if method == "tools/call" {
				params, ok := request.GetParams().(*mcp.CallToolParamsRaw)
				if !ok || !slices.Contains(teamSupervisorTools, params.Name) {
					principal, _ := ctx.Value(teamMCPPrincipalKey{}).(teamSupervisorPrincipal)
					name := "unknown"
					if ok {
						if _, known := registry.tool(params.Name); known {
							name = params.Name
						}
					}
					return a.denyTeamMCP(ctx, p, principal, name, "tool_unavailable"), nil
				}
			}
			return next(ctx, method, request)
		}
	})
	return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
}

func (a *API) serveTeamMCP(w http.ResponseWriter, r *http.Request, p *Postgres, sdk http.Handler, principal teamSupervisorPrincipal) {
	if sdk == nil {
		writeError(w, http.StatusServiceUnavailable, "disabled", "Team MCP unavailable")
		return
	}
	if !a.agentLimiter.allow(principal.CredentialID, time.Now()) {
		code := "rate_limited"
		_ = auditTeamSupervisor(r.Context(), p.DB, principal, "unknown", "denied", nil, &code)
		w.Header().Set("Retry-After", "1")
		writeError(w, http.StatusTooManyRequests, code, "Agent rate limit exceeded")
		return
	}
	if r.Method == http.MethodPost {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, managementBodyLimit))
		var envelope map[string]json.RawMessage
		if err != nil || !utf8.Valid(body) || json.Unmarshal(body, &envelope) != nil || envelope == nil || strictJSONNoDuplicates(body) != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", "invalid MCP request")
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
	}
	ctx := context.WithValue(r.Context(), teamMCPPrincipalKey{}, principal)
	sdk.ServeHTTP(w, r.WithContext(ctx))
}

func (a *API) denyTeamMCP(ctx context.Context, p *Postgres, principal teamSupervisorPrincipal, tool, code string, details ...teamAuditRequest) *mcp.CallToolResult {
	if principal.SupervisorID != "" {
		entry := managementAudit{actorKind: "supervisor", actorID: principal.SupervisorID, action: tool, target: "supervisor",
			targetID: principal.SupervisorID, workspace: &principal.WorkspaceID}
		if len(details) > 0 {
			entry.team, entry.requestID = details[0].refs(), auditUUID(details[0].RequestID)
			if entry.team.worker != nil {
				entry.target, entry.targetID = "worker", *entry.team.worker
			}
		}
		entry.team.supervisor = &principal.SupervisorID
		a.recordTeamDenial(ctx, p, entry, code)
	}
	return mcpErrorCode(code)
}

func (a *API) callTeamMCP(ctx context.Context, p *Postgres, tool ToolDefinition, req *mcp.CallToolRequest) *mcp.CallToolResult {
	principal, ok := ctx.Value(teamMCPPrincipalKey{}).(teamSupervisorPrincipal)
	if !ok || req == nil || req.Params == nil || req.Params.Name != tool.Name {
		return mcpErrorCode("tool_unavailable")
	}
	raw := req.Params.Arguments
	if len(raw) > tool.Limits.MaxInputBytes || strictJSONNoDuplicates(raw) != nil {
		return a.denyTeamMCP(ctx, p, principal, tool.Name, "invalid_request")
	}
	args, err := validateToolArguments(tool, raw)
	if err != nil {
		return a.denyTeamMCP(ctx, p, principal, tool.Name, "invalid_request")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(tool.Limits.TimeoutMS)*time.Millisecond)
	defer cancel()
	output, err := a.executeTeamMCP(ctx, p, principal, tool.Name, args)
	if err != nil {
		return a.denyTeamMCP(ctx, p, principal, tool.Name, teamErrorCode(err), teamAuditDetails(args))
	}
	data, err := json.Marshal(output)
	if err != nil || len(data) > tool.Limits.MaxOutputBytes {
		return a.denyTeamMCP(ctx, p, principal, tool.Name, "internal_error")
	}
	var structured map[string]any
	if json.Unmarshal(data, &structured) != nil {
		return a.denyTeamMCP(ctx, p, principal, tool.Name, "internal_error")
	}
	return &mcp.CallToolResult{StructuredContent: structured, Content: []mcp.Content{&mcp.TextContent{Text: string(data)}}}
}

func (a *API) executeTeamMCP(ctx context.Context, p *Postgres, principal teamSupervisorPrincipal, name string, raw []byte) (any, error) {
	switch name {
	case "team_status":
		return p.teamSupervisorStatus(ctx, principal)
	case "team_register":
		var args struct {
			Version      int                        `json:"version"`
			RequestID    string                     `json:"requestId"`
			Capabilities teamSupervisorCapabilities `json:"capabilities"`
		}
		if decodeManagementJSON(raw, &args) != nil || args.Version != 1 {
			return nil, ErrInvalid
		}
		reply, err := p.registerTeamSupervisor(ctx, principal, strings.ToLower(args.RequestID), args.Capabilities)
		if err == nil && a.engine != nil {
			a.engine.Wake()
		}
		return reply, err
	case "team_heartbeat":
		var args teamSupervisorHeartbeatArgs
		if decodeManagementJSON(raw, &args) != nil {
			return nil, ErrInvalid
		}
		args.RegistrationID = strings.ToLower(args.RegistrationID)
		return p.heartbeatTeamSupervisor(ctx, principal, args)
	case "team_probe_start":
		var args teamProbeStartArgs
		if decodeManagementJSON(raw, &args) != nil {
			return nil, ErrInvalid
		}
		args.RegistrationID, args.RequestID = strings.ToLower(args.RegistrationID), strings.ToLower(args.RequestID)
		reply, err := p.startTeamSupervisorProbe(ctx, platformActor{}, principal, args)
		if err == nil && a.engine != nil {
			a.engine.Wake()
		}
		return reply, err
	case "team_probe_report":
		var args teamProbeReportArgs
		if decodeManagementJSON(raw, &args) != nil {
			return nil, ErrInvalid
		}
		args.RegistrationID, args.ProbeID = strings.ToLower(args.RegistrationID), strings.ToLower(args.ProbeID)
		workspace, err := p.finishTeamSupervisorProbe(ctx, principal, args)
		return map[string]teamSupervisorWorkspace{"workspace": workspace}, err
	case "team_list_workers", "team_list_tasks":
		var args teamListRequest
		if decodeManagementJSON(raw, &args) != nil {
			return nil, ErrInvalid
		}
		return p.listTeamForSupervisor(ctx, principal, args, name == "team_list_tasks")
	case "team_launch":
		var args teamLaunchRequest
		if decodeManagementJSON(raw, &args) != nil {
			return nil, ErrInvalid
		}
		worker, err := p.launchTeamWorker(ctx, principal, args)
		if err == nil && a.engine != nil {
			a.engine.Wake()
		}
		return map[string]teamWorker{"worker": worker}, err
	case "team_dispatch":
		var args teamDispatchRequest
		if decodeManagementJSON(raw, &args) != nil {
			return nil, ErrInvalid
		}
		reply, err := p.dispatchTeamRun(ctx, principal, args)
		if err == nil && a.engine != nil {
			a.engine.Wake()
		}
		return reply, err
	case "team_set_accepting":
		var args struct {
			teamWorkerCommand
			Accepting bool `json:"accepting"`
		}
		if decodeManagementJSON(raw, &args) != nil {
			return nil, ErrInvalid
		}
		worker, err := p.setTeamWorkerAccepting(ctx, teamWorkerActor{supervisor: &principal}, args.teamWorkerCommand, args.Accepting)
		return map[string]teamWorker{"worker": worker}, err
	case "team_cancel":
		var args teamCancelRequest
		if decodeManagementJSON(raw, &args) != nil {
			return nil, ErrInvalid
		}
		reply, err := p.cancelTeamWorkerAttempt(ctx, teamWorkerActor{supervisor: &principal}, args)
		if err == nil && a.engine != nil {
			a.engine.Wake()
		}
		return reply, err
	case "team_stop":
		var args teamStopRequest
		if decodeManagementJSON(raw, &args) != nil {
			return nil, ErrInvalid
		}
		worker, err := p.stopTeamWorker(ctx, teamWorkerActor{supervisor: &principal}, args)
		if err == nil && a.engine != nil {
			a.engine.Wake()
		}
		return map[string]teamWorker{"worker": worker}, err
	default:
		return nil, errForbidden
	}
}
