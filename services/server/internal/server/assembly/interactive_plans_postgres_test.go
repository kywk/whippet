//go:build integration

package assembly

import (
	"encoding/json"
	"log/slog"
	"maps"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/lib/pq"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/identity"
)

func TestXA04A4Postgres(t *testing.T) {
	p, ctx, _, _, foreign := m10PlanFixture(t)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := p.DB.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	tools := slices.Concat(identity.ReadTools, identity.WriteTools)
	exec(`UPDATE workspaces SET lifecycle='active',scope_status='confirmed',authorization_revision=1,canonical_config=$2 WHERE id=$1`, admWorkspaceID, core.JSONText(workspaceConfigFixture()))
	exec(`INSERT INTO external_identity(issuer,tenant,subject,user_id,enabled) VALUES ('https://issuer.example','tenant','user','dev-qa',true)`)
	exec(`INSERT INTO interactive_policy(workspace_id,profile_id,enabled,tools,allowed_fields)
 VALUES($1,'enterprise',true,$2,ARRAY['workspaceId','name','description','testId','editingSessionId','revision','contextRevision','planRevision','planId','stages','status','reviewUrl','nextAction'])`, admWorkspaceID, pq.Array(tools))
	engine := newFixtureEngine(p, slog.Default())
	defer engine.Close()
	api := newFixtureAPI(p, nil, engine, "manager", slog.Default()).WithAdminAccess(fixtureAdminKey, fixtureOrigin)
	issuer := newXAIssuer(t)
	issuer.enableTools(t, api, p.DB, tools)
	h := api.Handler(nil)
	type obj = map[string]any
	token := issuer.token(t, obj{"scp": "whippet.read whippet.propose"})
	read := issuer.token(t, nil)
	if w := xaRequest(h, xaPath, token, xaInit); w.Code != 200 {
		t.Fatal(w.Code)
	}
	wire := func(name string, a obj) string {
		return core.JSONText(obj{"jsonrpc": "2.0", "id": 2, "method": "tools/call", "params": obj{"name": name, "arguments": a}})
	}
	parse := func(w *httptest.ResponseRecorder, want string) obj {
		t.Helper()
		var e struct {
			Result struct {
				StructuredContent obj
				IsError           bool
			}
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &e) != nil || e.Result.StructuredContent == nil {
			t.Fatal(w.Code, w.Body.String())
		}
		data := e.Result.StructuredContent
		detail, _ := data["error"].(obj)
		if e.Result.IsError != (want != "") || want != "" && detail["code"] != want {
			t.Fatalf("want %q got %v", want, data)
		}
		return data
	}
	call := func(tool string, a obj, want string) obj {
		t.Helper()
		return parse(xaRequest(h, xaPath, token, wire(tool, a)), want)
	}
	parallel := func(tool string, a obj) obj {
		t.Helper()
		body := wire(tool, a)
		ch := make(chan *httptest.ResponseRecorder, 2)
		for range 2 {
			go func() { ch <- xaRequest(h, xaPath, token, body) }()
		}
		first, second := parse(<-ch, ""), parse(<-ch, "")
		if core.JSONText(first) != core.JSONText(second) {
			t.Fatalf("replay %v / %v", first, second)
		}
		return first
	}
	a := obj{"workspaceId": admWorkspaceID, "requestId": core.NewID(), "name": "Checkout", "description": "Cart total"}
	if w := xaRequest(h, xaPath, read, wire("draft_create", a)); w.Code != 403 {
		t.Fatal("read scope", w.Code)
	}
	d := parallel("draft_create", a)
	if d["planRevision"] != float64(0) || d["testId"] == nil {
		t.Fatal(d)
	}
	a["name"] = "Changed"
	call("draft_create", a, "request_conflict")
	key := obj{"workspaceId": admWorkspaceID, "testId": d["testId"], "editingSessionId": d["editingSessionId"]}
	b := maps.Clone(key)
	for _, k := range []string{"revision", "contextRevision", "planRevision"} {
		b[k] = d[k]
	}
	b["requestId"] = core.NewID()
	b["stages"] = []any{foreign}
	call("plan_propose", b, "not_found")
	stage := obj{"id": "open", "title": "Check cart", "action": "create", "module": obj{"slug": "cart", "description": "Total", "moduleKind": "step"}, "args": obj{"x": obj{"kind": "binding", "stageId": "later", "path": []string{}}}}
	b["stages"] = []obj{stage}
	call("plan_propose", b, "invalid_input")
	stage["args"] = obj{"x": obj{"kind": "literal", "value": "scriptCanary"}}
	original := maps.Clone(b)
	plan := parallel("plan_propose", b)
	if plan["status"] != "awaiting_confirmation" || plan["planRevision"] != float64(1) || plan["planId"] == nil {
		t.Fatal(plan)
	}
	b["requestId"] = core.NewID()
	b["planRevision"] = plan["planRevision"]
	call("plan_propose", b, "stale_revision")
	for _, tool := range []string{"plan_get", "draft_get"} {
		got := call(tool, key, "")
		if got["planRevision"] != plan["planRevision"] || strings.Contains(core.JSONText(got), "scriptCanary") {
			t.Fatal(got)
		}
	}
	login := httptest.NewRequest("POST", fixtureOrigin+"/api/dev-login", strings.NewReader(`{"userId":"dev-qa"}`))
	login.Header.Set("Origin", fixtureOrigin)
	login.Header.Set("X-Whippet-Admin-Token", fixtureAdminKey)
	response := httptest.NewRecorder()
	h.ServeHTTP(response, login)
	if response.Code != 200 {
		t.Fatal(response.Code)
	}
	web := func(suffix, choice string) obj {
		t.Helper()
		method := "GET"
		if choice != "" {
			method = "POST"
		}
		req := httptest.NewRequest(method, fixtureOrigin+"/api/workspaces/"+admWorkspaceID+"/interactive-reviews"+suffix, strings.NewReader(core.JSONText(obj{"choice": choice})))
		req.AddCookie(response.Result().Cookies()[0])
		req.Header.Set("Origin", fixtureOrigin)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		var out obj
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatal(w.Code, w.Body.String())
		}
		return out
	}
	path := func(out obj) string {
		_, id, ok := strings.Cut(out["reviewUrl"].(string), "interactiveReviewId=")
		if !ok || !core.ValidID(id) {
			t.Fatal(out)
		}
		return "/" + id
	}
	for _, suffix := range []string{path(plan), "?editingSessionId=" + d["editingSessionId"].(string)} {
		got := web(suffix, "")
		if got["planId"] != plan["planId"] || core.JSONText(got["missing"]) != `["qa-author"]` || len(got["effects"].([]any)) != 4 {
			t.Fatal(got)
		}
	}
	target := core.NewID()
	exec(`INSERT INTO tests(id,workspace_id,name) VALUES($1,$2,'Login')`, target, admWorkspaceID)
	exec(`INSERT INTO test_versions(id,test_id,version,script,timeout_ms,workspace_settings,description,background_summary,script_origin)
 SELECT gen_random_uuid(),$1,1,'fixture',1000,settings,'Login','','manual' FROM workspaces WHERE id=$2`, target, admWorkspaceID)
	exec(`UPDATE tests SET published_version_id=(SELECT id FROM test_versions WHERE test_id=$1) WHERE id=$1`, target)
	for _, choice := range []string{"reuse", "continue"} {
		a["requestId"], a["name"] = core.NewID(), "Login"
		pending := call("draft_create", a, "")
		if pending["status"] != "review_required" || pending["testId"] != nil {
			t.Fatal(pending)
		}
		if got := web(path(pending), ""); got["similarTestId"] != target {
			t.Fatal(got)
		}
		got := web(path(pending), choice)
		if choice == "reuse" && got["testId"] != target || choice == "continue" && got["editingSessionId"] == nil {
			t.Fatal(got)
		}
	}
	// A fresh service has no in-memory replay state. The receipt must survive.
	call("plan_propose", original, "rate_limited")
	issuer.enableTools(t, api, p.DB, tools)
	h = api.Handler(nil)
	other := issuer.token(t, obj{"oid": "other", "scp": "whippet.read whippet.propose"})
	exec(`INSERT INTO external_identity(issuer,tenant,subject,user_id,enabled) VALUES ('https://issuer.example','tenant','other','dev-workspace-admin',true)`)
	parse(xaRequest(h, xaPath, other, wire("plan_get", key)), "not_found")
	parse(xaRequest(h, xaPath, other, wire("plan_propose", original)), "not_found")
	exec(`UPDATE interactive_policy SET revision=revision+1,allowed_fields=array_remove(allowed_fields,'reviewUrl')`)
	if got := call("plan_propose", original, ""); got["reviewUrl"] != nil || got["planId"] != plan["planId"] {
		t.Fatal(got)
	}
	next := maps.Clone(b)
	next["contextRevision"] = plan["contextRevision"]
	next["confirmed"] = true
	call("plan_propose", next, "invalid_input")
	delete(next, "confirmed")
	module, version := core.NewID(), core.NewID()
	exec(`INSERT INTO tests(id,workspace_id,name,kind,slug) VALUES($1,$2,'Setup','module','setup')`, module, admWorkspaceID)
	exec(`INSERT INTO test_versions(id,test_id,version,script,timeout_ms,workspace_settings,description,background_summary,script_origin,module)
 SELECT $1,$2,1,script,timeout_ms,workspace_settings,description,background_summary,script_origin,module FROM test_versions WHERE id=$3`, version, module, foreign.ModuleVersionID)
	exec(`UPDATE tests SET published_version_id=$1 WHERE id=$2`, version, module)
	foreign.ModuleVersionID = version
	next["stages"] = []any{foreign}
	exec(`UPDATE interactive_policy SET revision=revision+1,allowed_fields=array_append(allowed_fields,'reviewUrl')`)
	updated := call("plan_propose", next, "")
	if updated["planRevision"] != float64(2) {
		t.Fatal(updated)
	}
	if got := call("plan_propose", original, ""); got["status"] != "superseded" || got["planRevision"] != plan["planRevision"] || got["reviewUrl"] != nil {
		t.Fatal(got)
	}
	source := fixtureSource(t, ctx, p, "direct", "builtin")
	exec(`INSERT INTO source_grants(source_id,workspace_id,role) VALUES($1,$2,'qa-author') ON CONFLICT DO NOTHING`, source, admWorkspaceID)
	exec(`INSERT INTO role_assignments(workspace_id,role,source_id,state) VALUES($1,'qa-author',$2,'assigned') ON CONFLICT(workspace_id,role) DO UPDATE SET state='assigned',source_id=EXCLUDED.source_id`, admWorkspaceID, source)
	exec(`UPDATE external_identity SET enabled=false`)
	if w := xaRequest(h, xaPath, token, wire("draft_create", a)); w.Code != 403 {
		t.Fatal("revocation", w.Code)
	}
	api.Interactive = nil
	h = api.Handler(nil)
	if w := xaRequest(h, xaPath, token, xaInit); w.Code != 404 {
		t.Fatal(w.Code)
	}
	if got := web(path(updated), ""); got["planRevision"] != float64(2) || len(got["sources"].([]any)) != 1 || core.JSONText(got["effects"]) != `["e2e","acceptance-summary"]` {
		t.Fatal(got)
	}
	var drafts, plans, runs, receipts int
	if err := p.DB.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM tests WHERE workspace_id=$1 AND kind='usecase'),(SELECT count(*) FROM plans WHERE script_origin='ai'),(SELECT count(*) FROM runs),(SELECT count(*) FROM interactive_receipt)`, admWorkspaceID).Scan(&drafts, &plans, &runs, &receipts); err != nil || drafts != 2 || plans != 1 || runs != 0 || receipts != 5 {
		t.Fatal(err, drafts, plans, runs, receipts)
	}

	// XA-05: only an explicit Web confirmation can compose the all-reuse plan.
	confirm := func() string {
		t.Helper()
		body := core.JSONText(obj{"confirmed": true, "planRevision": updated["planRevision"]})
		req := httptest.NewRequest("POST", fixtureOrigin+"/api/plans/"+updated["planId"].(string)+"/confirm", strings.NewReader(body))
		req.AddCookie(response.Result().Cookies()[0])
		req.Header.Set("Origin", fixtureOrigin)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		var out struct {
			Plan struct{ Status, ValidationRunID string }
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Plan.Status != "composed" || !core.ValidID(out.Plan.ValidationRunID) {
			t.Fatal(w.Code, w.Body.String())
		}
		return out.Plan.ValidationRunID
	}
	validation := confirm()
	if confirm() != validation {
		t.Fatal("confirmation replay changed validation")
	}
	var queued int
	if err := p.DB.QueryRowContext(ctx, `SELECT count(*),count(*) FILTER (WHERE id=$1 AND kind='validation' AND status='queued' AND test_id=$2 AND editing_session_id=$3 AND script_origin='ai' AND bundle_hash IS NOT NULL) FROM runs`, validation, d["testId"], d["editingSessionId"]).Scan(&runs, &queued); err != nil || runs != 1 || queued != 1 {
		t.Fatal(err, runs, queued)
	}
}
