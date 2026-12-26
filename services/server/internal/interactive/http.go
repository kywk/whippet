package interactive

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/identity"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
)

type service struct {
	db       *sql.DB
	verifier *identity.Verifier
	version  string

	cursors cipher.AEAD
	stream  http.Handler
	mu      sync.Mutex
	reviews *Reviews
	writes  map[string][]time.Time
	reads   map[string][]time.Time
}

type requestKey struct{}

func New(db *sql.DB, v *identity.Verifier, registry *toolregistry.ToolRegistry, reviews *Reviews) (http.Handler, error) {
	s := &service{reviews: reviews, writes: map[string][]time.Time{}, db: db, verifier: v, version: registry.Version, reads: map[string][]time.Time{}}
	secret := make([]byte, 32)
	rand.Read(secret)
	block, err := aes.NewCipher(secret)
	if err != nil {
		return nil, err
	}
	s.cursors, err = cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	server := sdk.NewServer(&sdk.Implementation{Name: "whippet-interactive", Version: s.version}, nil)
	// Only this allowlist is reachable. No automatic exposure of registry entries.
	server.AddReceivingMiddleware(func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
			result, err := next(ctx, method, req)
			if list, ok := result.(*sdk.ListToolsResult); ok && list != nil {
				r := ctx.Value(requestKey{}).(*request)
				list.Tools = slices.DeleteFunc(slices.Clone(list.Tools), func(t *sdk.Tool) bool { return !r.permits(t.Name) })
			}
			return result, err
		}
	})
	for _, name := range slices.Concat(identity.ReadTools, identity.WriteTools) {
		if registry.Version == "1.2" && slices.Contains(identity.ExecutionTools, name) {
			continue
		}
		write := slices.Contains(identity.WriteTools, name)
		effect := "read"
		if write {
			effect = "candidate"
			if identity.Executes(name) {
				effect = "queue"
			}
		}
		def, ok := registry.Tool(name)
		if !ok || def.Side != "server" || def.Effect != effect {
			return nil, core.ErrInvalid
		}
		server.AddTool(&sdk.Tool{Name: name, Description: def.Description, InputSchema: def.InputSchema}, func(ctx context.Context, call *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			r := ctx.Value(requestKey{}).(*request)
			r.tool = name
			args := call.Params.Arguments
			if len(args) == 0 {
				args = []byte("{}")
			}
			canonical, err := toolregistry.ValidateArguments(def, args)
			var out any
			var refs []resource
			var code string
			switch {
			case !s.allow(r.user, write):
				code = "rate_limited"
			case !r.permits(name):
				code = "not_found"
			case err != nil:
				code = "invalid_input"
			case write || name == "plan_get" || name == "draft_get":
				out, refs, code = s.proposal(r, canonical, write)
			default:
				out, refs, code = s.read(r, canonical)
			}
			if len(core.JSONText(out)) > def.Limits.MaxOutputBytes || !fits(out) {
				code = "temporarily_unavailable"
				refs = nil
			}
			if write && code == "" {
				if s.event(ctx, r.tx, r, code, refs) != nil || r.tx.Commit() != nil {
					code = "temporarily_unavailable"
				}
			}
			_ = r.tx.Rollback()
			if (!write || code != "") && s.event(ctx, s.db, r, code, refs) != nil {
				code = "temporarily_unavailable"
			}
			if code != "" {
				detail := fields{"code": code, "correlationId": r.id, "retryable": code == "temporarily_unavailable" || code == "rate_limited"}
				if code == "rate_limited" {
					detail["retryAfterSeconds"] = 60
				}
				out = fields{"error": detail}
			}
			return &sdk.CallToolResult{IsError: code != "", StructuredContent: out, Content: []sdk.Content{&sdk.TextContent{Text: core.JSONText(out)}}}, nil
		})
	}
	s.stream = sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return server }, &sdk.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	return s, nil
}

func (s *service) allow(user string, write bool) bool {
	bucket, limit := s.reads, 60
	if write {
		bucket, limit = s.writes, 10
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for id, times := range bucket {
		for len(times) > 0 && now.Sub(times[0]) >= time.Minute {
			times = times[1:]
		}
		if len(times) == 0 {
			delete(bucket, id)
		} else {
			bucket[id] = times
		}
	}
	if len(bucket[user]) >= limit {
		return false
	}
	bucket[user] = append(bucket[user], now)
	return true
}

func (s *service) ServeHTTP(w http.ResponseWriter, h *http.Request) {
	r := &request{id: core.NewID(), started: time.Now(), tool: "unknown"}
	ctx, cancel := context.WithTimeout(h.Context(), 10*time.Second)
	defer cancel()
	r.ctx = ctx
	defer func() {
		if r.tx != nil {
			_ = r.tx.Rollback()
		}
	}()
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Correlation-ID", r.id)
	deny := func(status int, code string) {
		if status == 401 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="whippet"`)
		}
		_ = s.event(ctx, s.db, r, code, nil)
		http.Error(w, code, status)
	}
	if len(h.Header.Values("Origin")) > 0 {
		deny(403, "forbidden")
		return
	}
	auth := h.Header.Values("Authorization")
	if len(auth) != 1 || !strings.HasPrefix(auth[0], "Bearer ") || len(h.Header.Values("X-Whippet-Admin-Token")) != 0 {
		deny(401, "unauthorized")
		return
	}
	p, status := s.verifier.Verify(ctx, strings.TrimPrefix(auth[0], "Bearer "))
	r.profile = p.Profile.ID
	if status == 401 {
		deny(status, "unauthorized")
		return
	}
	if status == 403 {
		deny(status, "insufficient_scope")
		return
	}
	if h.Method != http.MethodPost {
		w.WriteHeader(405)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, h.Body, 128<<10))
	if err != nil {
		deny(413, "invalid_input")
		return
	}
	var envelope struct {
		Method string `json:"method"`
		Params struct {
			ProtocolVersion string `json:"protocolVersion"`
			Name            string `json:"name"`
		} `json:"params"`
	}
	if core.StrictJSONNoDuplicates(body) != nil || json.Unmarshal(body, &envelope) != nil {
		deny(400, "invalid_input")
		return
	}
	switch envelope.Method {
	case "initialize":
		if !slices.Contains([]string{"2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25"}, envelope.Params.ProtocolVersion) {
			deny(400, "invalid_input")
			return
		}
		r.tool = "initialize"
	case "tools/call":
		if !slices.Contains(p.Profile.Tools, envelope.Params.Name) || !allowsScope(envelope.Params.Name, p.Propose, p.Execute) {
			deny(403, "forbidden")
			return
		}
		r.tool = envelope.Params.Name
	case "tools/list", "notifications/initialized", "ping":
		r.tool = envelope.Method
	default:
		deny(400, "invalid_input")
		return
	}
	if status = s.authorize(ctx, p, r); status != 200 {
		if r.tx != nil {
			_ = r.tx.Rollback()
		}
		if status == 503 {
			deny(status, "temporarily_unavailable")
		} else {
			deny(status, "forbidden")
		}
		return
	}
	if envelope.Method != "tools/call" {
		_ = r.tx.Rollback()
	}
	if envelope.Method != "tools/call" && s.event(ctx, s.db, r, "", nil) != nil {
		http.Error(w, "temporarily_unavailable", 503)
		return
	}
	h.Body = io.NopCloser(bytes.NewReader(body))
	s.stream.ServeHTTP(w, h.WithContext(context.WithValue(ctx, requestKey{}, r)))
}
