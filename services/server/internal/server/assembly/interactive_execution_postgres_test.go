//go:build integration

package assembly

import (
	"database/sql"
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
	"github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

func TestXA07ExecutionPostgres(t *testing.T) {
	for _, scenario := range []string{"success", "expired", "cancel", "revoked", "approval", "failed", "changed", "run", "background", "stages", "summary_expired", "candidate_expired", "replay", "failed_background"} {
		t.Run(scenario, func(t *testing.T) { xa07(t, scenario) })
	}
}

func xa07(t *testing.T, scenario string) {
	p, ctx, _, _, _ := m10PlanFixture(t)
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
 VALUES($1,'enterprise',true,$2,ARRAY['workspaceId','name','description','testId','editingSessionId','revision','contextRevision','planRevision','planId','stages','status','reviewUrl','nextAction','stageId','assignmentId','candidateId','validationRunId','bundleHash','summaryRunId','runId'])`, admWorkspaceID, pq.Array(tools))
	if scenario == "background" || scenario == "failed_background" {
		ctx = enableSeedAuthorGateway(t, ctx, p)
	}
	engine := newFixtureEngine(p, slog.Default())
	defer engine.Close()
	api := newFixtureAPI(p, nil, engine, "manager", slog.Default()).WithAdminAccess(fixtureAdminKey, fixtureOrigin)
	issuer := newXAIssuer(t)
	issuer.enableTools(t, api, p.DB, tools)
	h := api.Handler(nil)
	type obj = map[string]any
	token := issuer.token(t, obj{"scp": "whippet.read whippet.propose whippet.execute"})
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
	login := httptest.NewRequest("POST", fixtureOrigin+"/api/dev-login", strings.NewReader(`{"userId":"dev-qa"}`))
	login.Header.Set("Origin", fixtureOrigin)
	login.Header.Set("X-Whippet-Admin-Token", fixtureAdminKey)
	response := httptest.NewRecorder()
	h.ServeHTTP(response, login)
	if response.Code != 200 {
		t.Fatal(response.Code)
	}
	web := func(path string, body obj) obj {
		t.Helper()
		method := "GET"
		if body != nil {
			method = "POST"
		}
		if !strings.HasPrefix(path, "/api/") {
			path = "/api/workspaces/" + admWorkspaceID + path
		}
		req := httptest.NewRequest(method, fixtureOrigin+path, strings.NewReader(core.JSONText(body)))
		req.AddCookie(response.Result().Cookies()[0])
		req.Header.Set("Origin", fixtureOrigin)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		var out obj
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatal(path, w.Code, w.Body.String())
		}
		return out
	}
	files, err := run.NewLocalArtifacts(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p.WithRun(files)
	if err = p.Nodes.RegisterManager(ctx, "xa", 1); err != nil {
		t.Fatal(err)
	}
	d := call("draft_create", obj{"workspaceId": admWorkspaceID, "requestId": core.NewID(), "name": "External cart", "description": "Cart total"}, "")
	key := obj{"workspaceId": admWorkspaceID, "testId": d["testId"], "editingSessionId": d["editingSessionId"]}
	args := func(v obj) obj {
		a := maps.Clone(key)
		a["requestId"] = core.NewID()
		for _, k := range []string{"revision", "planRevision", "contextRevision"} {
			a[k] = v[k]
		}
		return a
	}
	a := args(d)
	a["stages"] = []obj{{"id": "open", "title": "Check cart", "action": "create", "module": obj{"slug": "cart", "description": "Total", "moduleKind": "step"}, "args": obj{}}}
	if scenario == "stages" {
		a["stages"] = append(a["stages"].([]obj), obj{"id": "close", "title": "Close cart", "action": "create", "module": obj{"slug": "close", "description": "Closing", "moduleKind": "step"}, "args": obj{}})
	}
	plan := call("plan_propose", a, "")
	_, rid, _ := strings.Cut(plan["reviewUrl"].(string), "interactiveReviewId=")
	path := "/interactive-reviews/" + rid
	act := func(action string) obj {
		v := web(path, nil)
		body := obj{"action": action}
		for _, k := range []string{"planId", "revision", "planRevision", "contextRevision", "candidateId"} {
			if v[k] != nil && (k != "candidateId" || action == "approve_validation") {
				body[k] = v[k]
			}
		}
		return web(path+"/execution", body)
	}
	noWork := func() {
		t.Helper()
		var n int
		if e := p.DB.QueryRowContext(ctx, "SELECT count(*) FROM runs WHERE status IN ('queued','dispatched','running')").Scan(&n); e != nil || n != 0 {
			t.Fatal("unexpected work", n, e)
		}
	}
	act("confirm")
	noWork()
	get := func() obj { return call("plan_get", key, "") }
	v := get()
	a = args(v)
	a["assignmentId"] = v["assignmentId"]
	a["stageId"] = "open"
	a["script"] = m10BundleModule
	if scenario == "failed" {
		a["script"] = strings.ReplaceAll(m10BundleModule, "alpha", "wrong")
	}
	a["harness"] = testcase.Module{Slug: "cart", ModuleKind: "step", ExportName: "prepare", Harness: strings.ReplaceAll(m10BundleSpec, "@lib/setup", "@lib/cart")}
	if w := xaRequest(h, xaPath, read, wire("module_propose", a)); w.Code != 403 {
		t.Fatal(w.Code)
	}
	switch scenario {
	case "expired":
		exec("UPDATE interactive_execution SET expires_at=now()")
		call("module_propose", a, "expired")
		if get()["assignmentId"] != nil || web(path, nil)["externalStatus"] != "expired" {
			t.Fatal("expired assignment exposed")
		}
		noWork()
		return
	case "cancel":
		act("cancel")
		call("module_propose", a, "stale_revision")
		noWork()
		return
	case "background":
		act("background")
		call("module_propose", a, "not_found")
		if x, e := claimFixtureAssignment(ctx, p, "xa", 1); e != nil || x == nil || x.Kind != "author" {
			t.Fatal("background not resumed", e)
		}
		return
	case "revoked":
		exec("UPDATE external_identity SET user_id='dev-workspace-admin'")
		call("module_propose", a, "not_found")
		exec("UPDATE external_identity SET enabled=false")
		if w := xaRequest(h, xaPath, token, wire("module_propose", a)); w.Code != 403 {
			t.Fatal(w.Code)
		}
		noWork()
		return
	case "success":
		a["status"] = "succeeded"
		call("module_propose", a, "invalid_input")
		delete(a, "status")
	}
	c := call("module_propose", a, "")
	if scenario == "replay" {
		if call("module_propose", a, "")["candidateId"] != c["candidateId"] {
			t.Fatal("lost candidate")
		}
		a["script"] = "changed"
		call("module_propose", a, "request_conflict")
		exec("UPDATE external_identity SET enabled=false")
		if w := xaRequest(h, xaPath, token, wire("module_propose", a)); w.Code != 403 {
			t.Fatal(w.Code)
		}
		noWork()
		return
	}
	if err = p.PlanService.ProgressPlan(ctx, plan["planId"].(string)); err != nil {
		t.Fatal(err)
	}
	noWork()
	a = args(get())
	a["candidateId"] = c["candidateId"]
	a["approvalId"] = core.NewID()
	if scenario == "success" {
		call("validation_request", a, "approval_required")
	}
	a["approvalId"] = act("approve_validation")["approvalId"]
	if scenario == "candidate_expired" {
		exec("UPDATE interactive_execution SET expires_at=now()")
		call("validation_request", a, "expired")
		if len(web("/interactive-approvals", nil)["items"].([]any)) != 0 {
			t.Fatal("stale approval")
		}
		act("cancel")
		noWork()
		return
	}
	if scenario == "approval" {
		var test, session string
		var rev int
		if err := p.DB.QueryRowContext(ctx, "SELECT test_id,editing_session_id,revision FROM plan_module_candidates WHERE id=$1", c["candidateId"]).Scan(&test, &session, &rev); err != nil {
			t.Fatal(err)
		}
		if err := p.TestcaseService.ValidateDraft(ctx, test, session, rev, func(string, *sql.Tx) error { return nil }); err == nil {
			t.Fatal("unapproved native validation")
		}

		if web("/interactive-reviews?editingSessionId="+d["editingSessionId"].(string), nil)["approvalId"] != a["approvalId"] {
			t.Fatal()
		}
		exec("UPDATE interactive_approval SET expires_at=now()")
		call("validation_request", a, "expired")
		noWork()
		return
	}
	validation := call("validation_request", a, "")
	if scenario == "success" && call("validation_request", a, "")["validationRunId"] != validation["validationRunId"] {
		t.Fatal("duplicate validation")
	}
	finish := func(status string) {
		t.Helper()
		x, e := claimFixtureAssignment(ctx, p, "xa", 1)
		if e != nil || x == nil || x.Kind != "validation" {
			t.Fatal("validation missing", e)
		}
		for name, body := range map[string]string{"report.html": "<html>synthetic proof</html>", "results.json": `{"stats":{"expected":1,"unexpected":0,"flaky":0,"skipped":0,"duration":1},"errors":[]}`} {
			artifact, e := files.Save(x.ID, x.AttemptID, name, strings.NewReader(body))
			if e != nil {
				t.Fatal(e)
			}
			if e = p.RunService.SaveArtifact(ctx, artifact); e != nil {
				t.Fatal(e)
			}
		}
		if e = completeFixtureAssignment(ctx, p, "xa", x.ID, x.AttemptID, run.Result{Status: status}); e != nil {
			t.Fatal(e)
		}
		if e = p.managerWork().ReleaseSlots(ctx, "xa", nil); e != nil {
			t.Fatal(e)
		}
		if e = p.PlanService.ProgressPlan(ctx, plan["planId"].(string)); e != nil {
			t.Fatal(e)
		}
	}
	if scenario == "failed" || scenario == "failed_background" {
		finish("failed")
		noWork()
		if get()["assignmentId"] != nil || get()["status"] != "stopped" {
			t.Fatal(get())
		}
		act("confirm")
		if scenario == "failed_background" {
			act("background")
			if x, e := claimFixtureAssignment(ctx, p, "xa", 1); e != nil || x == nil || x.Kind != "author" {
				t.Fatal("repair background not resumed", e)
			}
			return
		}
		retry := get()
		a = args(retry)
		a["assignmentId"] = retry["assignmentId"]
		a["stageId"] = "open"
		a["script"] = m10BundleModule
		meta := testcase.Module{Slug: "cart", ModuleKind: "step", ExportName: "prepare", Harness: "test('skip',()=>{})"}
		a["harness"] = meta
		call("module_propose", a, "invalid_input")
		meta.Harness = strings.ReplaceAll(m10BundleSpec, "@lib/setup", "@lib/cart")
		a["harness"] = meta
		c = call("module_propose", a, "")
		old := validation["validationRunId"]
		a = args(get())
		a["candidateId"] = c["candidateId"]
		a["approvalId"] = act("approve_validation")["approvalId"]
		if call("validation_request", a, "")["validationRunId"] == old {
			t.Fatal("reused failed run")
		}
		finish("succeeded")
		finish("succeeded")
		noWork()
		return
	}
	finish("succeeded")
	if scenario == "stages" {
		next := get()
		if next["assignmentId"] == v["assignmentId"] || next["stageId"] != "close" {
			t.Fatal(next)
		}
		a = args(next)
		a["assignmentId"] = v["assignmentId"]
		a["stageId"] = "close"
		a["script"] = m10BundleModule
		a["harness"] = testcase.Module{Slug: "close", ModuleKind: "step", ExportName: "prepare", Harness: strings.ReplaceAll(m10BundleSpec, "@lib/setup", "@lib/close")}
		call("module_propose", a, "stale_revision")
		noWork()
		a["assignmentId"] = next["assignmentId"]
		c = call("module_propose", a, "")
		a = args(get())
		a["candidateId"] = c["candidateId"]
		a["approvalId"] = act("approve_validation")["approvalId"]
		call("validation_request", a, "")
		finish("succeeded")
	}
	finish("succeeded")
	noWork()
	v = get()
	a = args(v)
	a["assignmentId"] = v["assignmentId"]
	a["validationRunId"] = v["validationRunId"]
	a["bundleHash"] = strings.Repeat("0", 64)
	a["summary"] = obj{"message": "Verified", "description": "Cart", "backgroundSummary": "Synthetic"}
	if scenario == "success" {
		call("summary_propose", a, "stale_revision")
	}
	a["bundleHash"] = v["bundleHash"]
	if scenario == "summary_expired" {
		exec("UPDATE interactive_execution SET expires_at=now()")
		if err = p.PlanService.ProgressPlan(ctx, plan["planId"].(string)); err != nil {
			t.Fatal(err)
		}
		call("summary_propose", a, "expired")
		noWork()
		return
	}
	if scenario == "changed" {
		exec("UPDATE editing_sessions SET context_revision=context_revision+1 WHERE id=$1", d["editingSessionId"])
		call("summary_propose", a, "stale_revision")
		noWork()
		return
	}
	summary := call("summary_propose", a, "")
	view, err := p.PlanService.PlanSummary(ctx, plan["planId"].(string))
	if err != nil || view == nil || !view.PublishReady || view.RunID != summary["summaryRunId"] {
		t.Fatal(view, err)
	}
	noWork()

	pub := func() obj {
		return web("/api/plans/"+plan["planId"].(string)+"/publish", obj{"planRevision": v["planRevision"], "summaryRunId": view.RunID, "confirmed": true})
	}
	version := pub()["usecaseVersion"].(obj)["id"]
	if pub()["usecaseVersion"].(obj)["id"] != version {
		t.Fatal("duplicate publish")
	}
	if scenario != "run" {
		return
	}
	approve := func() any {
		return web("/interactive-approvals", obj{"profileId": "enterprise", "testId": d["testId"], "versionId": version})["approvalId"]
	}
	token = issuer.token(t, obj{"scp": "whippet.read whippet.execute"})
	a = obj{"requestId": core.NewID(), "workspaceId": admWorkspaceID, "versionId": version, "testId": d["testId"], "approvalId": approve()}
	if a["approvalId"] != approve() {
		t.Fatal("duplicate unspent approval")
	}
	if len(web("/interactive-approvals", nil)["items"].([]any)) != 1 {
		t.Fatal("missing approval")
	}
	exec("UPDATE interactive_approval SET expires_at=now()")
	call("run_request", a, "expired")
	a["approvalId"] = approve()
	ch := make(chan *httptest.ResponseRecorder, 2)
	body := wire("run_request", a)
	for range 2 {
		go func() { ch <- xaRequest(h, xaPath, token, body) }()
	}
	id := parse(<-ch, "")["runId"]
	if id == nil || parse(<-ch, "")["runId"] != id {
		t.Fatal("duplicate run")
	}
	a["requestId"] = core.NewID()
	call("run_request", a, "approval_required")
	if len(web("/interactive-approvals", nil)["items"].([]any)) != 0 {
		t.Fatal("spent approval")
	}
}
