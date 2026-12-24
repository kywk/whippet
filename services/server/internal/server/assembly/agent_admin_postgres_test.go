//go:build integration

package assembly

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/httpapi"
	"github.com/whippet/whippet/services/server/internal/modelchannel"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

// Real PostgreSQL: create source -> grant -> assign -> revoke -> 409, through
// the HTTP management routes, delivery_receipts and agent_source_secrets.
func TestAgentAdminFlowPostgres(t *testing.T) {
	p, ctx := workspaceTestDB(t)
	vault, err := workspace.NewSecretVault(base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32))))
	if err != nil || vault == nil {
		t.Fatal(err)
	}
	var hits atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Method != "GET" || r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer sk-integration-secret" {
			t.Error("unexpected provider request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"data":[{"id":"m"}]}`)
	}))
	defer provider.Close()
	deps := p.httpDependencies(nil)
	deps.Sessions = access.NewSessions()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	api := httpapi.New(deps, nil, nil, "fixture-manager", log).WithAdminAccess(fixtureAdminKey, "")
	api = api.WithAgentAdmin(httpapi.AgentAdmin{
		Admin:   agentaccess.NewService(p.DB),
		Secrets: agentSecretStore{db: p.DB, vault: func() *workspace.SecretVault { return vault }},
		Prober:  modelProber{store: modelchannel.PGStore{DB: p.DB, Keys: vault}},
	})
	handler := api.Handler(nil)

	wsA, err := p.WorkspaceService.CreateWorkspace(ctx, "agent admin A")
	if err != nil {
		t.Fatal(err)
	}
	wsB, err := p.WorkspaceService.CreateWorkspace(ctx, "agent admin B")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range [][3]string{{wsA.ID, "dev-workspace-admin", "workspace_admin"}, {wsA.ID, "dev-qa", "qa"}} {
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
	super := (*http.Cookie)(nil) // bootstrap admin token is Superadmin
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

	// 1. Superadmin creates a direct source with a secret; replay creates one row.
	create := map[string]any{"requestId": "req-it-create", "name": "it direct", "kind": "direct", "enabled": true,
		"config": map[string]any{"baseURL": provider.URL + "/v1", "protocol": "responses", "model": "m", "secret": "sk-integration-secret"}}
	code, body := call(super, "POST", "/api/admin/agent-sources", create)
	if code != 201 || strings.Contains(body, "sk-integration-secret") {
		t.Fatalf("create %d %s", code, body)
	}
	var src struct {
		ID     string
		Config struct{ CredentialConfigured bool }
	}
	_ = json.Unmarshal([]byte(body), &src)
	if !src.Config.CredentialConfigured {
		t.Fatalf("secret not recorded: %s", body)
	}
	// result_ref is jsonb, so a replay is equal in content, not in key order.
	var first, again map[string]any
	c2, b2 := call(super, "POST", "/api/admin/agent-sources", create)
	_ = json.Unmarshal([]byte(body), &first)
	_ = json.Unmarshal([]byte(b2), &again)
	if c2 != 201 || !reflect.DeepEqual(first, again) {
		t.Fatalf("replay %d %s vs %s", c2, body, b2)
	}
	var sources, secrets, receipts int
	p.DB.QueryRowContext(ctx, `SELECT count(*) FROM agent_sources`).Scan(&sources)
	p.DB.QueryRowContext(ctx, `SELECT count(*) FROM agent_source_secrets WHERE source_id=$1 AND revoked_at IS NULL AND position('sk-integration-secret' in encode(ciphertext,'escape'))=0`, src.ID).Scan(&secrets)
	p.DB.QueryRowContext(ctx, `SELECT count(*) FROM delivery_receipts WHERE action LIKE 'create-source%'`).Scan(&receipts)
	if sources != 1 || secrets != 1 || receipts != 1 {
		t.Fatalf("sources=%d sealed secrets=%d receipts=%d", sources, secrets, receipts)
	}
	changed := map[string]any{"requestId": "req-it-create", "name": "other", "kind": "direct", "enabled": true, "config": create["config"]}
	if c, b := call(super, "POST", "/api/admin/agent-sources", changed); c != 409 || !strings.Contains(b, "idempotency_conflict") {
		t.Fatalf("changed body %d %s", c, b)
	}
	// Non-superadmins can not manage site sources.
	if c, _ := call(wsAdmin, "POST", "/api/admin/agent-sources", create); c != 403 {
		t.Fatalf("workspace admin site create want 403 got %d", c)
	}

	// 2. Grant to A only, set default; B stays ungranted.
	_, pol := call(super, "GET", "/api/admin/agent-policy", nil)
	var pv struct{ Policy struct{ Revision int64 } }
	_ = json.Unmarshal([]byte(pol), &pv)
	grant := func(req string, rev int64, workspaces []map[string]any) (int, string) {
		return call(super, "PUT", "/api/admin/agent-policy", map[string]any{"requestId": req, "expectedRevision": rev, "allowedOrigins": []string{provider.URL},
			"defaults": map[string]any{}, "grants": []map[string]any{{"sourceId": src.ID, "workspaces": workspaces}}})
	}
	if c, b := grant("req-it-grant", pv.Policy.Revision, []map[string]any{{"workspaceId": wsA.ID, "roles": []string{"qa-author"}}}); c != 200 {
		t.Fatalf("grant %d %s", c, b)
	}
	if c, b := grant("req-it-stale", pv.Policy.Revision, nil); c != 409 || !strings.Contains(b, "revision_conflict") {
		t.Fatalf("stale policy %d %s", c, b)
	}

	// 3. Workspace admin assigns; stale revision is 409; QA read-only; B invisible.
	apath := "/api/workspaces/" + wsA.ID + "/agent-assignments"
	_, av := call(wsAdmin, "GET", apath, nil)
	var asg struct{ Revision int64 }
	_ = json.Unmarshal([]byte(av), &asg)
	put := func(cookie *http.Cookie, req string, rev int64) (int, string) {
		return call(cookie, "PUT", apath, map[string]any{"requestId": req, "expectedRevision": rev, "assignments": []map[string]any{{"role": "qa-author", "sourceId": src.ID}}})
	}
	if c, b := put(qa, "req-it-qa", asg.Revision); c != 403 {
		t.Fatalf("qa put %d %s", c, b)
	}
	if c, b := put(wsAdmin, "req-it-assign", asg.Revision); c != 200 || !strings.Contains(b, `"usable":true`) {
		t.Fatalf("assign %d %s", c, b)
	}
	if c, b := put(wsAdmin, "req-it-assign-2", asg.Revision); c != 409 || !strings.Contains(b, "revision_conflict") {
		t.Fatalf("stale assign %d %s", c, b)
	}
	if c, _ := call(wsAdmin, "GET", "/api/workspaces/"+wsB.ID+"/agent-assignments", nil); c != 404 {
		t.Fatalf("cross-workspace read want 404 got %d", c)
	}
	if c, b := call(qa, "GET", apath, nil); c != 200 || !strings.Contains(b, `"usable":true`) {
		t.Fatalf("qa read %d %s", c, b)
	}

	// 4. Revoke: effective immediately; reassigning the revoked source fails.
	_, pol = call(super, "GET", "/api/admin/agent-policy", nil)
	_ = json.Unmarshal([]byte(pol), &pv)
	if c, b := grant("req-it-revoke", pv.Policy.Revision, nil); c != 200 {
		t.Fatalf("revoke %d %s", c, b)
	}
	if c, b := call(qa, "GET", apath, nil); c != 200 || !strings.Contains(b, "grant_revoked") {
		t.Fatalf("revocation not visible %d %s", c, b)
	}
	_, av = call(wsAdmin, "GET", apath, nil)
	_ = json.Unmarshal([]byte(av), &asg)
	if c, b := put(wsAdmin, "req-it-reassign", asg.Revision); c < 400 {
		t.Fatalf("revoked source reassigned %d %s", c, b)
	}

	// 5. Probe results persist in agent_source_health and show on the next read.
	probePath := "/api/admin/agent-sources/" + src.ID + "/probe"
	probe := map[string]any{"requestId": "req-it-probe", "checks": []string{"model"}}
	if c, _ := call(qa, "POST", probePath, probe); c != 403 || hits.Load() != 0 {
		t.Fatalf("unauthorized probe %d hits=%d", c, hits.Load())
	}
	if c, b := call(super, "POST", probePath, probe); c != 200 || hits.Load() != 1 || strings.Contains(b, "sk-integration-secret") {
		t.Fatalf("probe %d %s", c, b)
	}
	var status string
	if err := p.DB.QueryRowContext(ctx, `SELECT status FROM agent_source_health WHERE source_id=$1`, src.ID).Scan(&status); err != nil || status != "ok" {
		t.Fatalf("health row: %q %v", status, err)
	}
	if _, b := call(super, "GET", "/api/admin/agent-sources/"+src.ID, nil); !strings.Contains(b, `"health":"ok"`) {
		t.Fatalf("health not read back: %s", b)
	}
}
