package httpapi

import (
	"net/http"

	"github.com/whippet/whippet/services/server/internal/mcp"
)

type mcpService interface {
	Handler(mcp.HTTPConfig) http.Handler
}

func (a *API) mcpHandler() http.Handler {
	if a.services.MCP == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			writeError(w, http.StatusServiceUnavailable, "disabled", "MCP unavailable")
		})
	}
	return a.services.MCP.Handler(mcp.HTTPConfig{AdminToken: a.adminToken, ManagerToken: a.token, PublicOrigin: a.publicOrigin})
}
