//go:build integration

package assembly

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestXA02DelegatedClientsPostgres(t *testing.T) {
	p, ctx := WorkspaceTestDB(t)
	execSQL := func(q string) {
		t.Helper()
		if _, err := p.DB.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	execSQL(`INSERT INTO workspaces(id,name) VALUES ('00000000-0000-4000-8000-000000000002','second');
 INSERT INTO workspace_memberships(workspace_id,user_id,role) VALUES ('00000000-0000-4000-8000-000000000002','dev-qa','qa');
 INSERT INTO external_identity(issuer,tenant,subject,user_id,enabled) VALUES
 ('https://issuer.example','tenant','user','dev-qa',true),('https://other.example','company','employee','dev-qa',true);
 INSERT INTO interactive_policy(workspace_id,profile_id,enabled,tools,allowed_fields)
 SELECT id,profile,true,ARRAY['workspace_list','module_propose','run_request'],ARRAY['workspaceId','name']
 FROM workspaces CROSS JOIN (VALUES ('copilot'),('enterprise')) AS profiles(profile)`)

	entra, oidc := newXAIssuer(t), newXAIssuer(t)
	oidc.oidc = true
	path := t.TempDir() + "/profiles.json"
	profiles := fmt.Sprintf(`[
 {"id":"copilot","kind":"entra","issuer":"https://issuer.example","tenant":"tenant","audience":"api","clientId":"client","jwksUrl":%q,"tools":["workspace_list","module_propose","run_request"]},
 {"id":"enterprise","kind":"oidc","issuer":"https://other.example","tenant":"company","audience":"api","clientId":"desktop","jwksUrl":%q,"tools":["workspace_list","module_propose","run_request"]}
]`, entra.server.URL, oidc.server.URL)
	if err := os.WriteFile(path, []byte(profiles), 0600); err != nil {
		t.Fatal(err)
	}
	api := newFixtureAPI(p, nil, nil, "manager", slog.Default())
	if err := configureInteractive(api, p.DB, path, entra.server.Client().Transport); err != nil {
		t.Fatal(err)
	}
	h := api.Handler(nil)
	ms := entra.token(t, nil)
	enterprise := func(scope string) string {
		return oidc.token(t, map[string]any{"iss": "https://other.example", "tid": nil, "sub": "employee", "idtyp": "user", "client_id": "desktop", "scope": scope})
	}
	second := enterprise("whippet.read")
	checkTools := func(token string, want ...string) {
		t.Helper()
		w := xaRequest(h, xaPath, token, `{"jsonrpc":"2.0","id":3,"method":"tools/list","params":{}}`)
		var list struct {
			Result struct{ Tools []struct{ Name string } }
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &list) != nil {
			t.Fatalf("unexpected tool list HTTP %d", w.Code)
		}
		var names []string
		for _, tool := range list.Result.Tools {
			names = append(names, tool.Name)
		}
		slices.Sort(names)
		if !slices.Equal(names, want) {
			t.Fatalf("tools %v, want %v", names, want)
		}
	}
	for _, token := range []string{ms, second} {
		if w := xaRequest(h, xaPath, token, xaInit); w.Code != 200 || !strings.Contains(w.Body.String(), "protocolVersion") {
			t.Fatalf("initialize HTTP %d", w.Code)
		}
		checkTools(token, "workspace_list")
	}
	for _, issue := range []func(string) string{
		func(scope string) string { return entra.token(t, map[string]any{"scp": scope}) },
		enterprise,
	} {
		checkTools(issue("whippet.read whippet.propose"), "module_propose", "workspace_list")
		checkTools(issue("whippet.read whippet.execute"), "run_request", "workspace_list")
	}

	type item struct{ WorkspaceID, Name string }
	check := func(token string, want []item) {
		t.Helper()
		w := xaRequest(h, xaPath, token, xaCall)
		var call struct {
			Result struct {
				IsError           bool
				StructuredContent struct{ Items []item }
			}
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &call) != nil || call.Result.IsError || !reflect.DeepEqual(call.Result.StructuredContent.Items, want) {
			t.Fatalf("unexpected workspace_list HTTP %d: %s", w.Code, w.Body)
		}
	}
	both := []item{{admWorkspaceID, "預設 Workspace"}, {"00000000-0000-4000-8000-000000000002", "second"}}
	checkEnterprise := func(want []item) {
		t.Helper()
		var mu sync.Mutex
		var methods []string
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, err := io.ReadAll(r.Body)
			var rpc struct {
				Method string
				ID     json.RawMessage
			}
			if err != nil || json.Unmarshal(body, &rpc) != nil || r.URL.Path != xaPath {
				t.Error("invalid enterprise request")
				http.Error(w, "invalid request", http.StatusBadRequest)
				return
			}
			if rpc.Method == "notifications/initialized" && rpc.ID != nil {
				t.Error("initialized notification must omit id")
			}
			mu.Lock()
			methods = append(methods, rpc.Method)
			mu.Unlock()
			r.Body = io.NopCloser(bytes.NewReader(body))
			h.ServeHTTP(w, r)
		}))
		defer server.Close()
		cert := filepath.Join(t.TempDir(), "server.pem")
		if err := os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
			t.Fatal(err)
		}
		runCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(runCtx, "node", "../../../../../integrations/enterprise.mjs")
		cmd.Env = []string{"WHIPPET_ORIGIN=" + server.URL, "NODE_EXTRA_CA_CERTS=" + cert, "TMPDIR=" + t.TempDir()}
		cmd.Stdin = strings.NewReader(second)
		out, err := cmd.Output()
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			t.Fatalf("enterprise client: %v after %v", err, methods)
		}
		if !reflect.DeepEqual(methods, []string{"initialize", "notifications/initialized", "tools/list", "tools/call"}) {
			t.Fatalf("unexpected enterprise methods: %v", methods)
		}
		var got []item
		if err := json.Unmarshal(out, &got); err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("enterprise workspace_list: %v, want %v", got, want)
		}
	}
	check(ms, both)
	checkEnterprise(both)
	execSQL(`UPDATE interactive_policy SET enabled=false,revision=revision+1 WHERE profile_id='enterprise' AND workspace_id='00000000-0000-4000-8000-000000000002'`)
	checkEnterprise(both[:1])
	execSQL(`UPDATE interactive_policy SET tools=ARRAY['workspace_list'],revision=revision+1 WHERE profile_id='enterprise'`)
	checkTools(enterprise("whippet.read whippet.execute"), "workspace_list")
	checkTools(entra.token(t, map[string]any{"scp": "whippet.read whippet.execute"}), "run_request", "workspace_list")
	check(ms, both)
	execSQL(`UPDATE external_identity SET enabled=false,revision=revision+1 WHERE issuer='https://other.example'`)
	if w := xaRequest(h, xaPath, second, xaCall); w.Code != 403 || strings.Contains(w.Body.String(), admWorkspaceID) {
		t.Fatalf("revoked identity HTTP %d", w.Code)
	}
	check(ms, both)
}
