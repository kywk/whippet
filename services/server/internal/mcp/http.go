package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
)

type agentAuthContextKey struct{}
type agentAuthContext struct {
	secret string
	token  core.AgentToken
}
type mcpAuditStateKey struct{}
type mcpAuditState struct{ failed bool }

const MaxHTTPBodyBytes = 1100 << 10

type HTTPConfig struct {
	AdminToken   string
	ManagerToken string
	PublicOrigin string
}

func (s *Service) Handler(config HTTPConfig) http.Handler {
	agents := s.deps.Agents
	registry, err := toolregistry.Load()
	if err != nil {
		return unavailable()
	}
	exposed := append([]string(nil), mcpExposedTools...)
	if tool, found := registry.Tool(core.BrowserLoginAccountTool); s.deps.Workspaces.ReadyForWorkspaceLogin() && found && mcpToolConnected(tool) {
		exposed = append(exposed, tool.Name)
	}
	for _, name := range exposed {
		tool, found := registry.Tool(name)
		if !found || !mcpToolConnected(tool) {
			return unavailable()
		}
	}
	server := sdk.NewServer(&sdk.Implementation{Name: "whippet", Version: "0.11"}, nil)
	server.AddReceivingMiddleware(func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, method string, request sdk.Request) (sdk.Result, error) {
			if method != "tools/call" {
				return next(ctx, method, request)
			}
			auth, ok := ctx.Value(agentAuthContextKey{}).(agentAuthContext)
			if !ok {
				return nil, core.ErrHistoryUnavailable
			}
			name := "unknown"
			if params, ok := request.GetParams().(*sdk.CallToolParamsRaw); ok {
				for _, tool := range exposed {
					if params.Name == tool {
						name = tool
						break
					}
				}
			}
			if name == "unknown" {
				if auditErr := agents.RecordAgentToolAudit(ctx, auth.token, name, "denied"); auditErr != nil {
					return nil, core.ErrHistoryUnavailable
				}
				return mcpToolError(), nil
			}
			state := &mcpAuditState{}
			result, err := next(context.WithValue(ctx, mcpAuditStateKey{}, state), method, request)
			decision := "allowed"
			if err != nil {
				decision = "failed"
			} else if toolResult, ok := result.(*sdk.CallToolResult); ok && toolResult.IsError {
				decision = "denied"
			}
			if state.failed {
				decision = "failed"
			}
			if auditErr := agents.RecordAgentToolAudit(ctx, auth.token, name, decision); auditErr != nil {
				return nil, core.ErrHistoryUnavailable
			}
			return result, err
		}
	})
	for _, name := range exposed {
		tool, found := registry.Tool(name)
		if !found {
			continue
		}
		definition := tool
		server.AddTool(&sdk.Tool{Name: tool.Name, Description: tool.Description, InputSchema: tool.InputSchema}, func(ctx context.Context, request *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			return s.callTool(ctx, definition, request)
		})
	}
	if !s.addResources(server, registry) {
		return unavailable()
	}
	handler := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return server }, &sdk.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if config.AdminToken == "" {
			writeError(w, http.StatusServiceUnavailable, "disabled", "MCP is disabled")
			return
		}
		if !config.originAllowed(r) {
			writeError(w, http.StatusForbidden, "forbidden", "origin not allowed")
			return
		}
		if len(r.Header.Values("X-Whippet-Admin-Token")) != 0 {
			writeError(w, http.StatusUnauthorized, "unauthorized", "Agent bearer token required")
			return
		}
		headers := r.Header.Values("Authorization")
		if len(headers) != 1 || !strings.HasPrefix(headers[0], "Bearer ") {
			writeError(w, http.StatusUnauthorized, "unauthorized", "Agent bearer token required")
			return
		}
		secret := strings.TrimPrefix(headers[0], "Bearer ")
		if secret == "" || secret == config.ManagerToken || secret == config.AdminToken {
			writeError(w, http.StatusUnauthorized, "unauthorized", "Agent bearer token required")
			return
		}
		token, err := agents.AuthorizeAgentToken(r.Context(), secret)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "unauthorized", "Agent bearer token required")
			return
		}
		if !s.limiter.allow(token.ID, time.Now()) {
			_ = agents.RecordAgentToolAudit(r.Context(), token, "unknown", "rate_limited")
			w.Header().Set("Retry-After", "1")
			writeError(w, http.StatusTooManyRequests, "rate_limited", "Agent rate limit exceeded")
			return
		}
		if r.Method == http.MethodPost {
			if r.ContentLength > MaxHTTPBodyBytes {
				writeError(w, http.StatusRequestEntityTooLarge, "request_too_large", "MCP request exceeds limit")
				return
			}
			body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxHTTPBodyBytes))
			if err != nil {
				writeError(w, http.StatusRequestEntityTooLarge, "request_too_large", "MCP request exceeds limit")
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
		}
		ctx := context.WithValue(r.Context(), agentAuthContextKey{}, agentAuthContext{secret: secret, token: token})
		handler.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (config HTTPConfig) originAllowed(r *http.Request) bool {
	origins := r.Header.Values("Origin")
	return len(origins) == 0 || (len(origins) == 1 && config.PublicOrigin != "" && origins[0] == config.PublicOrigin)
}

// seatAuthKey marks a call made for a Bridge attempt. Its Token is a hidden seat
// Token, so the recheck is "still not revoked" rather than a bearer lookup.
type seatAuthKey struct{}

func (s *Service) recheckAgent(ctx context.Context) (core.AgentToken, error) {
	if seat, ok := ctx.Value(seatAuthKey{}).(core.AgentToken); ok {
		var live bool
		if err := s.store.db.QueryRowContext(ctx, `SELECT revoked_at IS NULL FROM agent_tokens WHERE id=$1 AND workspace_id=$2 AND seat`, seat.ID, seat.WorkspaceID).Scan(&live); err != nil || !live {
			return core.AgentToken{}, core.ErrNotFound
		}
		return seat, nil
	}
	auth, ok := ctx.Value(agentAuthContextKey{}).(agentAuthContext)
	if !ok {
		return core.AgentToken{}, core.ErrNotFound
	}
	token, err := s.deps.Agents.AuthorizeAgentToken(ctx, auth.secret)
	if err != nil || token.ID != auth.token.ID || token.WorkspaceID != auth.token.WorkspaceID {
		return core.AgentToken{}, core.ErrNotFound
	}
	return token, nil
}

func unavailable() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusServiceUnavailable, "disabled", "MCP unavailable")
	})
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code, "message": message}})
}
