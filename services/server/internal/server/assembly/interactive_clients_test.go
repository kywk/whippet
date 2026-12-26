//go:build integration

package assembly

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestXA02DelegatedClientsPostgres(t *testing.T) {
	p, ctx := WorkspaceTestDB(t)
	exec := func(q string) {
		t.Helper()
		if _, err := p.DB.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO workspaces(id,name) VALUES ('00000000-0000-4000-8000-000000000002','second');
 INSERT INTO workspace_memberships(workspace_id,user_id,role) VALUES ('00000000-0000-4000-8000-000000000002','dev-qa','qa');
 INSERT INTO external_identity(issuer,tenant,subject,user_id,enabled) VALUES
 ('https://issuer.example','tenant','user','dev-qa',true),('https://other.example','company','employee','dev-qa',true);
 INSERT INTO interactive_policy(workspace_id,profile_id,enabled,tools,allowed_fields)
 SELECT id,profile,true,ARRAY['workspace_list'],ARRAY['workspaceId','name']
 FROM workspaces CROSS JOIN (VALUES ('copilot'),('enterprise')) AS profiles(profile)`)

	entra, oidc := newXAIssuer(t), newXAIssuer(t)
	oidc.oidc = true
	path := t.TempDir() + "/profiles.json"
	profiles := fmt.Sprintf(`[
 {"id":"copilot","kind":"entra","issuer":"https://issuer.example","tenant":"tenant","audience":"api","clientId":"client","jwksUrl":%q,"tools":["workspace_list"]},
 {"id":"enterprise","kind":"oidc","issuer":"https://other.example","tenant":"company","audience":"api","clientId":"desktop","jwksUrl":%q,"tools":["workspace_list"]}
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
	second := oidc.token(t, map[string]any{"iss": "https://other.example", "tid": nil, "sub": "employee", "idtyp": "user", "client_id": "desktop"})
	for _, token := range []string{ms, second} {
		if w := xaRequest(h, xaPath, token, xaInit); w.Code != 200 || !strings.Contains(w.Body.String(), "protocolVersion") {
			t.Fatalf("initialize HTTP %d", w.Code)
		}
		w := xaRequest(h, xaPath, token, `{"jsonrpc":"2.0","id":3,"method":"tools/list","params":{}}`)
		var list struct {
			Result struct{ Tools []struct{ Name string } }
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &list) != nil || len(list.Result.Tools) != 1 || list.Result.Tools[0].Name != "workspace_list" {
			t.Fatalf("unexpected tool list HTTP %d", w.Code)
		}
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
	check(ms, both)
	check(second, both)
	exec(`UPDATE interactive_policy SET enabled=false,revision=revision+1 WHERE profile_id='enterprise' AND workspace_id='00000000-0000-4000-8000-000000000002'`)
	check(second, both[:1])
	check(ms, both)
	exec(`UPDATE external_identity SET enabled=false,revision=revision+1 WHERE issuer='https://other.example'`)
	if w := xaRequest(h, xaPath, second, xaCall); w.Code != 403 || strings.Contains(w.Body.String(), admWorkspaceID) {
		t.Fatalf("revoked identity HTTP %d", w.Code)
	}
	check(ms, both)
}
