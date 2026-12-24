//go:build integration

package assembly

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/corgi"
	"github.com/whippet/whippet/services/server/internal/httpapi"
	"github.com/whippet/whippet/services/server/internal/modelchannel"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

// Real PostgreSQL through the HTTP routes: first Corgi selection answers 202
// with a linkId and writes only the intent, a
// repeat reuses the link, changing the parent is refused with an impact list,
// and only Superadmin can diagnose.
func TestCorgiAdminHTTPPostgres(t *testing.T) {
	p, ctx := workspaceTestDB(t)
	vault, err := workspace.NewSecretVault(base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32))))
	if err != nil || vault == nil {
		t.Fatal(err)
	}
	subs := corgi.NewSubprojects(p.DB, corgi.VaultKeyOpener(p.DB, func() corgi.ModelKeyVault { return vault }, modelchannel.KeyAAD))
	deps := p.httpDependencies(nil)
	deps.Sessions = access.NewSessions()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	api := httpapi.New(deps, nil, nil, "fixture-manager", log).WithAdminAccess(fixtureAdminKey, "").WithCorgi(subs)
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
	var creates, archives atomic.Int32
	var resumed atomic.Bool
	external := corgi.ExternalProjectID(ws.ID)
	child := fmt.Sprintf(`{"id":"child","parentProjectId":"testing","name":"corgi http","externalProjectId":"%s","status":"AVAILABLE","revision":7}`, external)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/projects/testing/agents", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"items":[{"alias":"workspace-setup","status":"available","cardUrl":"https://example.invalid/setup"},{"alias":"qa-author","status":"available","cardUrl":"https://example.invalid/qa"}]}`)
	})
	mux.HandleFunc("GET /v1/.well-known/jwks.json", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"keys":[{"kid":"test","kty":"OKP","crv":"Ed25519","x":"%s"}]}`, base64.RawURLEncoding.EncodeToString(make([]byte, 32)))
	})
	mux.HandleFunc("POST /v1/projects/testing/subprojects", func(w http.ResponseWriter, r *http.Request) {
		creates.Add(1)
		var body struct{ ExternalProjectID, Name string }
		if json.NewDecoder(r.Body).Decode(&body) != nil || body.ExternalProjectID != external || body.Name != "corgi http" || r.Header.Get("Idempotency-Key") == "" {
			t.Error("bad create")
		}
		w.WriteHeader(503) // Gateway committed but the response was lost.
	})
	mux.HandleFunc("GET /v1/projects/testing/subprojects", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("externalProjectId") != external {
			t.Error("missing external id")
		}
		if creates.Load() == 0 {
			io.WriteString(w, `{"subprojects":[]}`)
			return
		}
		fmt.Fprintf(w, `{"subprojects":[%s]}`, child)
	})
	mux.HandleFunc("GET /v1/projects/testing/subprojects/child", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, child) })
	mux.HandleFunc("GET /v1/projects/child/agents", func(w http.ResponseWriter, r *http.Request) {
		status := "paused"
		if resumed.Load() {
			status = "available"
		}
		fmt.Fprintf(w, `{"items":[{"alias":"workspace-setup","status":"%s","cardUrl":"https://example.invalid/child/setup"},{"alias":"qa-author","status":"available","cardUrl":"https://example.invalid/child/qa"}]}`, status)
	})
	mux.HandleFunc("POST /v1/projects/testing/subprojects/child/archive", func(w http.ResponseWriter, r *http.Request) {
		archives.Add(1)
		var body struct {
			Revision int
			Reason   string
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || body.Revision != 7 || body.Reason != "done" {
			t.Error("bad archive")
		}
		io.WriteString(w, `{"id":"child","status":"ARCHIVED"}`)
	})
	gateway := httptest.NewServer(mux)
	defer gateway.Close()
	code, body := create("req-c-ok", gateway.URL)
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
	change := map[string]any{"requestId": "req-c-change", "expectedRevision": src.Revision, "config": map[string]any{"baseURL": gateway.URL, "config": map[string]any{"project": "other"}}}
	if c, b := call(nil, "PUT", "/api/admin/agent-sources/"+src.ID, change); c != 409 || !strings.Contains(b, "corgi_mapping_impact") || !strings.Contains(b, ws.ID) {
		t.Fatalf("parent change must be refused with the impact list: %d %s", c, b)
	}
	// Rotating the key alone is allowed.
	rotate := map[string]any{"requestId": "req-c-rotate", "expectedRevision": src.Revision, "config": map[string]any{"baseURL": gateway.URL, "config": map[string]any{"project": "testing"}, "rotateSecret": "wk-rotated"}}
	if c, b := call(nil, "PUT", "/api/admin/agent-sources/"+src.ID, rotate); c != 200 {
		t.Fatalf("rotate %d %s", c, b)
	}

	diagnosis := map[string]any{}
	if c, _ := call(wsAdmin, "POST", "/api/admin/agent-sources/"+src.ID+"/diagnose", diagnosis); c != 403 {
		t.Fatalf("workspace admin diagnose want 403 got %d", c)
	}
	if c, b := call(nil, "POST", "/api/admin/agent-sources/"+src.ID+"/diagnose", diagnosis); c != 200 || !strings.Contains(b, `"ok":true`) || strings.Contains(b, "wk-") {
		t.Fatalf("diagnostics %d %s", c, b)
	}
	if creates.Load() != 0 {
		t.Fatal("created synchronously")
	}
	if err := subs.Process(ctx); err != nil {
		t.Fatal(err)
	}
	base := "/api/workspaces/" + ws.ID + "/corgi-link/"
	if c, b := call(wsAdmin, "POST", base+"reconcile", map[string]string{"requestId": "req-c-reconcile"}); c != 200 || !strings.Contains(b, `"status":"partial"`) || !strings.Contains(b, `"reason":"alias_paused"`) || creates.Load() != 1 {
		t.Fatalf("reconcile %d %s", c, b)
	}
	resumed.Store(true)
	if err := subs.RefreshStatuses(ctx); err != nil {
		t.Fatal(err)
	}
	link, err := subs.ReadLink(ctx, ws.ID)
	if err != nil || link.Status != corgi.LinkAvailable || link.Runtime.Available != 2 || link.ProjectID != "child" || creates.Load() != 1 {
		t.Fatal("expected both aliases on the same child after refresh", err, link.Status)
	}
	archive := map[string]string{"requestId": "req-c-archive", "projectId": "child", "reason": "done"}
	if c, _ := call(qa, "POST", base+"archive", archive); c != 403 {
		t.Fatal(c)
	}
	for i := 0; i < 2; i++ {
		c, b := call(wsAdmin, "POST", base+"archive", archive)
		var response struct{ Link corgi.Link }
		if c != 200 || json.Unmarshal([]byte(b), &response) != nil || response.Link.Status != corgi.LinkArchived || archives.Load() != 1 {
			t.Fatalf("archive %d %s", c, b)
		}
	}
}
