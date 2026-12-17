//go:build integration

package assembly

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/corgi"
	"github.com/whippet/whippet/services/server/internal/httpapi"
	"github.com/whippet/whippet/services/server/internal/modelchannel"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

// Real PostgreSQL through the HTTP routes: first Corgi selection answers 202
// with a linkId and writes only the intent (the upstream here is unreachable on
// purpose, so any call from the request path would surface as a failure), a
// repeat reuses the link, changing the parent is refused with an impact list,
// and only Superadmin can register.
func TestCorgiAdminHTTPPostgres(t *testing.T) {
	p, ctx := workspaceTestDB(t)
	vault, err := workspace.NewSecretVault(base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32))))
	if err != nil || vault == nil {
		t.Fatal(err)
	}
	skills, _ := filepath.Abs("../../../../../runtimes/worker/skills")
	subs := corgi.NewSubprojects(p.DB, corgi.VaultKeyOpener(p.DB, func() corgi.ModelKeyVault { return vault }, modelchannel.KeyAAD), skills)
	defer subs.Close()
	deps := p.httpDependencies(nil)
	deps.Sessions = access.NewSessions()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	api := httpapi.New(deps, nil, nil, "fixture-manager", log).WithAdminAccess(fixtureAdminKey, "").WithCorgi(subs, skills)
	api = api.WithAgentAdmin(httpapi.AgentAdmin{
		Admin:   agentaccess.NewService(p.DB),
		Secrets: agentSecretStore{db: p.DB, vault: func() *workspace.SecretVault { return vault }},
	})
	handler := api.Handler(nil)
	ws, err := p.WorkspaceService.CreateWorkspace(ctx, "corgi http")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range [][3]string{{ws.ID, "dev-workspace-admin", "workspace_admin"}, {ws.ID, "dev-qa", "qa"}} {
		if _, err := p.DB.ExecContext(ctx, `INSERT INTO workspace_memberships(workspace_id,user_id,role) VALUES($1,$2,$3)`, m[0], m[1], m[2]); err != nil {
			t.Fatal(err)
		}
	}
	login := func(user string) *http.Cookie {
		r := httptest.NewRequest("POST", "http://localhost/api/dev-login", strings.NewReader(`{"userId":"`+user+`"}`))
		r.Header.Set("Origin", "http://localhost")
		r.Header.Set("X-Whippet-Admin-Token", fixtureAdminKey)
		r.RemoteAddr = "127.0.0.1:1"
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("login %s: %d %s", user, w.Code, w.Body)
		}
		return w.Result().Cookies()[0]
	}
	wsAdmin, qa := login("dev-workspace-admin"), login("dev-qa")
	call := func(cookie *http.Cookie, method, path string, body any) (int, string) {
		var rd io.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			rd = strings.NewReader(string(raw))
		}
		r := httptest.NewRequest(method, "http://localhost"+path, rd)
		r.RemoteAddr = "127.0.0.1:1"
		r.Header.Set("Origin", "http://localhost")
		if cookie == nil {
			r.Header.Set("X-Whippet-Admin-Token", fixtureAdminKey)
		} else {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}

	// A workspace admin can not create a Corgi parent; Superadmin can, over a
	// non-https Gateway only for loopback, never with userinfo.
	cfg := func(url string) map[string]any {
		return map[string]any{"baseURL": url, "config": map[string]any{"project": "testing"}, "secret": "wk-integration-secret"}
	}
	create := func(req, url string) (int, string) {
		return call(nil, "POST", "/api/admin/agent-sources", map[string]any{"requestId": req, "name": "corgi", "kind": "corgi", "enabled": true, "config": cfg(url)})
	}
	if c, _ := call(wsAdmin, "POST", "/api/workspaces/"+ws.ID+"/agent-sources", map[string]any{"requestId": "req-c-ws", "name": "c", "kind": "corgi", "enabled": true, "config": cfg("https://corgi.example.test")}); c != 403 {
		t.Fatalf("workspace corgi create want 403, got %d", c)
	}
	for _, bad := range []string{"http://corgi.example.test", "https://user:pw@corgi.example.test", "ftp://corgi.example.test"} {
		if c, b := create("req-bad-"+strings.ReplaceAll(bad[:5], ":", ""), bad); c != 400 {
			t.Fatalf("%s accepted: %d %s", bad, c, b)
		}
	}
	code, body := create("req-c-ok", "http://127.0.0.1:1") // unreachable on purpose
	if code != 201 || strings.Contains(body, "wk-integration-secret") {
		t.Fatalf("create corgi %d %s", code, body)
	}
	var src struct {
		ID         string
		Revision   int64
		Configured bool
		Config     struct {
			CredentialConfigured bool
			Config               struct{ Project string }
		}
	}
	_ = json.Unmarshal([]byte(body), &src)
	if !src.Configured || !src.Config.CredentialConfigured || src.Config.Config.Project != "testing" {
		t.Fatalf("corgi source view: %s", body)
	}
	// Grant to the workspace, then choose Corgi for both roles.
	_, pol := call(nil, "GET", "/api/admin/agent-policy", nil)
	var pv struct{ Policy struct{ Revision int64 } }
	_ = json.Unmarshal([]byte(pol), &pv)
	if c, b := call(nil, "PUT", "/api/admin/agent-policy", map[string]any{"requestId": "req-c-grant", "expectedRevision": pv.Policy.Revision, "allowedOrigins": []string{}, "defaults": map[string]any{},
		"grants": []map[string]any{{"sourceId": src.ID, "workspaces": []map[string]any{{"workspaceId": ws.ID, "roles": []string{"workspace-setup", "qa-author"}}}}}}); c != 200 {
		t.Fatalf("grant %d %s", c, b)
	}
	if c, b := call(wsAdmin, "GET", "/api/workspaces/"+ws.ID+"/corgi-link", nil); c != 200 || !strings.Contains(b, `"link":null`) {
		t.Fatalf("no link before selection: %d %s", c, b)
	}
	_, as := call(qa, "GET", "/api/workspaces/"+ws.ID+"/agent-assignments", nil)
	var av struct{ Revision int64 }
	_ = json.Unmarshal([]byte(as), &av)
	put := func(req string, rev int64) (int, string) {
		return call(wsAdmin, "PUT", "/api/workspaces/"+ws.ID+"/agent-assignments", map[string]any{"requestId": req, "expectedRevision": rev,
			"assignments": []map[string]any{{"role": "workspace-setup", "sourceId": src.ID}, {"role": "qa-author", "sourceId": src.ID}}})
	}
	code, body = put("req-c-assign", av.Revision)
	var accepted struct{ LinkID string }
	_ = json.Unmarshal([]byte(body), &accepted)
	if code != 202 || accepted.LinkID == "" {
		t.Fatalf("first selection want 202+linkId: %d %s", code, body)
	}
	code2, body2 := put("req-c-assign", av.Revision) // same request replays
	if code2 != 202 || !strings.Contains(body2, accepted.LinkID) {
		t.Fatalf("replay: %d %s", code2, body2)
	}
	var links int
	p.DB.QueryRowContext(ctx, `SELECT count(*) FROM corgi_links WHERE workspace_id=$1 AND project_id IS NULL AND status='creating'`, ws.ID).Scan(&links)
	if links != 1 {
		t.Fatalf("one creating link expected, got %d", links)
	}
	// QA reads the status; only a workspace admin may reconcile.
	if c, b := call(qa, "GET", "/api/workspaces/"+ws.ID+"/corgi-link", nil); c != 200 || !strings.Contains(b, accepted.LinkID) || !strings.Contains(b, `"creating"`) {
		t.Fatalf("link read %d %s", c, b)
	}
	if c, _ := call(qa, "POST", "/api/workspaces/"+ws.ID+"/corgi-link/reconcile", map[string]any{"requestId": "req-c-rec-qa"}); c != 403 {
		t.Fatalf("qa reconcile want 403 got %d", c)
	}
	// Re-choosing (second change set) does not mint another link.
	if c, _ := call(wsAdmin, "PUT", "/api/workspaces/"+ws.ID+"/agent-assignments", map[string]any{"requestId": "req-c-clear", "expectedRevision": av.Revision + 1,
		"assignments": []map[string]any{{"role": "workspace-setup", "sourceId": nil}, {"role": "qa-author", "sourceId": nil}}}); c != 200 {
		t.Fatalf("clear %d", c)
	}
	_, as = call(qa, "GET", "/api/workspaces/"+ws.ID+"/agent-assignments", nil)
	_ = json.Unmarshal([]byte(as), &av)
	code, body = put("req-c-reselect", av.Revision)
	if code != 200 {
		t.Fatalf("reselect must reuse the mapping (200, not another 202): %d %s", code, body)
	}
	p.DB.QueryRowContext(ctx, `SELECT count(*) FROM corgi_links`).Scan(&links)
	if links != 1 {
		t.Fatalf("links=%d", links)
	}

	// Changing the parent while a workspace is mapped is refused and lists it.
	change := map[string]any{"requestId": "req-c-change", "expectedRevision": src.Revision, "config": map[string]any{"baseURL": "http://127.0.0.1:1", "config": map[string]any{"project": "other"}}}
	if c, b := call(nil, "PUT", "/api/admin/agent-sources/"+src.ID, change); c != 409 || !strings.Contains(b, "corgi_mapping_impact") || !strings.Contains(b, ws.ID) {
		t.Fatalf("parent change must be refused with the impact list: %d %s", c, b)
	}
	// Rotating the key alone is allowed.
	rotate := map[string]any{"requestId": "req-c-rotate", "expectedRevision": src.Revision, "config": map[string]any{"baseURL": "http://127.0.0.1:1", "config": map[string]any{"project": "testing"}, "rotateSecret": "wk-rotated"}}
	if c, b := call(nil, "PUT", "/api/admin/agent-sources/"+src.ID, rotate); c != 200 {
		t.Fatalf("rotate %d %s", c, b)
	}

	// Register is Superadmin only; validate is offline and needs no Gateway.
	reg := map[string]any{"requestId": "req-c-validate", "action": "validate"}
	if c, _ := call(wsAdmin, "POST", "/api/admin/agent-sources/"+src.ID+"/register", reg); c != 403 {
		t.Fatalf("workspace admin register want 403 got %d", c)
	}
	code, body = call(nil, "POST", "/api/admin/agent-sources/"+src.ID+"/register", reg)
	if code != 200 || !strings.Contains(body, `"manifestHash":"sha256:`) || strings.Contains(body, "wk-") {
		t.Fatalf("validate %d %s", code, body)
	}
}
