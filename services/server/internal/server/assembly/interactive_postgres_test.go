//go:build integration

package assembly

import (
	"log/slog"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/core"
)

func TestXA01A0A1Postgres(t *testing.T) {
	p, ctx := WorkspaceTestDB(t)
	exec := func(q string) {
		t.Helper()
		if _, err := p.DB.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO platform_users VALUES ('other','QA User','none');
 INSERT INTO workspaces(id,name) VALUES ('00000000-0000-4000-8000-000000000002','other-private');
 INSERT INTO workspace_memberships(workspace_id,user_id,role) VALUES ('00000000-0000-4000-8000-000000000002','other','qa');
 INSERT INTO external_identity(issuer,tenant,subject,user_id,enabled) VALUES ('https://issuer.example','tenant','user','dev-qa',true),('https://issuer.example','foreign','user','other',true);
 INSERT INTO interactive_policy(workspace_id,profile_id,enabled,tools,allowed_fields)
 SELECT id,'enterprise',true,ARRAY['workspace_list'],ARRAY['workspaceId','name'] FROM workspaces`)
	_, agent, err := p.AccessService.CreateAgentToken(ctx, admWorkspaceID, "xa")
	if err != nil {
		t.Fatal(err)
	}
	issuer := newXAIssuer(t)
	token := issuer.token(t, nil)
	for _, on := range []bool{false, true, false} {
		api := newFixtureAPI(p, nil, nil, "manager", slog.Default()).WithAdminAccess(core.NewID(), "")
		if on {
			issuer.enable(t, api, p.DB)
		}
		h := api.Handler(nil)
		if xaRequest(h, "/mcp", agent, xaInit).Code != 200 || xaRequest(h, "/mcp", token, xaInit).Code != 401 {
			t.Fatal("legacy credential boundary")
		}
		if !on {
			if xaRequest(h, xaPath, token, xaInit).Code != 404 {
				t.Fatal("disabled")
			}
			continue
		}
		if xaRequest(h, xaPath, agent, xaInit).Code != 401 {
			t.Fatal("agent credential accepted")
		}
		for _, body := range []string{xaInit, `{"jsonrpc":"2.0","id":3,"method":"tools/list","params":{}}`, xaCall} {
			w := xaRequest(h, xaPath, token, body)
			raw := w.Body.String()
			if w.Code != 200 || strings.Contains(raw, "other-private") || !strings.Contains(raw, "result") {
				t.Fatalf("HTTP %d %s", w.Code, raw)
			}
			if body == xaCall && (!strings.Contains(raw, admWorkspaceID) || !strings.Contains(raw, "預設 Workspace")) {
				t.Fatal(raw)
			}
			if strings.Contains(body, "tools/list") && (strings.Count(raw, `"name":`) != 1 || !strings.Contains(raw, "workspace_list")) {
				t.Fatal(raw)
			}
		}
		for _, bad := range []map[string]any{{"azp": "other"}, {"tid": "foreign"}, {"idtyp": "app"}, {"aud": "wrong"}, {"exp": 1}} {
			w := xaRequest(h, xaPath, issuer.token(t, bad), xaCall)
			if w.Code != 401 || strings.Contains(w.Body.String(), admWorkspaceID) {
				t.Fatalf("bad claims: %d", w.Code)
			}
			var reason string
			if err := p.DB.QueryRowContext(ctx, `SELECT denial_code FROM interactive_event WHERE correlation_id=$1 AND outcome='denied'`, w.Header().Get("X-Correlation-ID")).Scan(&reason); err != nil || reason != "unauthorized" {
				t.Fatalf("missing denial: %v", err)
			}
		}
		for _, q := range []string{`UPDATE interactive_policy SET enabled=false`, `UPDATE interactive_policy SET enabled=true; DELETE FROM workspace_memberships WHERE user_id='dev-qa'`, `INSERT INTO workspace_memberships(workspace_id,user_id,role) VALUES ('00000000-0000-4000-8000-000000000001','dev-qa','qa'); UPDATE external_identity SET enabled=false`} {
			exec(q)
			w := xaRequest(h, xaPath, token, xaCall)
			if w.Code != 403 && !strings.Contains(w.Body.String(), `"isError":true`) || strings.Contains(w.Body.String(), admWorkspaceID) {
				t.Fatalf("revoked: %d %s", w.Code, w.Body)
			}
		}
		var allowed, denied, runs int
		if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FILTER(WHERE outcome='allowed' AND tool='workspace_list'),count(*) FILTER(WHERE outcome='denied'),(SELECT count(*) FROM runs) FROM interactive_event`).Scan(&allowed, &denied, &runs); err != nil || allowed != 1 || denied < 4 || runs != 0 {
			t.Fatalf("audit %d/%d runs %d: %v", allowed, denied, runs, err)
		}
	}
}
