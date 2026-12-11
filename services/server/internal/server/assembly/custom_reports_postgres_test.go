//go:build integration

package assembly

import (
	"bytes"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/node"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
)

func TestCustomReportRunsPostgres(t *testing.T) {
	p, ctx := workspaceTestDB(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	manualSeedVersions(t, p, ctx)
	const testID = "10000000-0000-4000-8000-000000000001"
	const manager = "report-node"
	const managerToken = "report-node-token"
	test, err := p.TestcaseService.Test(ctx, testID)
	check(err)
	oldVersionID := *test.PublishedVersionID
	config := rundomain.CustomReportSettings{SchemaVersion: 1, Items: []rundomain.CustomReportItem{{
		ID: "total", StepID: "submit", Timing: "after", Title: "應付金額", Capture: "page", Highlight: "#total",
	}}}
	publishFixture := func(version int) string {
		t.Helper()
		id := core.NewID()
		_, err := p.DB.ExecContext(ctx, `INSERT INTO test_versions
 (description,background_summary,id,test_id,version,script,script_hash,timeout_ms,workspace_settings,workspace_context,script_origin,custom_report)
 SELECT 'Fixture version','Fixture background',$1,test_id,$2,script,script_hash,timeout_ms,workspace_settings,workspace_context,script_origin,$3
 FROM test_versions WHERE id=$4`, id, version, core.JSONText(config), oldVersionID)
		check(err)
		_, err = p.DB.ExecContext(ctx, `UPDATE tests SET published_version_id=$2 WHERE id=$1`, testID, id)
		check(err)
		return id
	}
	versionID := publishFixture(3)
	files, err := rundomain.NewLocalArtifacts(t.TempDir())
	check(err)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	engine := newFixtureEngine(p, log)
	t.Cleanup(engine.Close)
	handler := newFixtureAPI(p, files, engine, managerToken, log).WithAdminAccess(fixtureAdminKey, fixtureOrigin).Handler(nil)
	request := func(method, path string, body []byte) *http.Request {
		r := httptest.NewRequest(method, fixtureOrigin+path, bytes.NewReader(body))
		r.Header.Set("Origin", fixtureOrigin)
		return r
	}
	call := func(r *http.Request, want int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: status %d, want %d, response %s", r.Method, r.URL.Path, w.Code, want, w.Body)
		}
		return w
	}
	admin := func(method, path, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := request(method, path, []byte(body))
		r.Header.Set("X-Whippet-Admin-Token", fixtureAdminKey)
		return call(r, status)
	}
	testAPI := "/api/tests/" + testID
	create := func(body string) rundomain.Run {
		t.Helper()
		var run rundomain.Run
		check(json.Unmarshal(admin("POST", testAPI+"/runs", body, 202).Body.Bytes(), &run))
		return run
	}
	defaultOn := create("")
	off := create(`{"customReport":false}`)
	explicitOn := create(`{"customReport":true}`)
	old := create(`{"versionId":"` + oldVersionID + `"}`)
	if !defaultOn.CustomReportEnabled || !explicitOn.CustomReportEnabled || off.CustomReportEnabled ||
		old.CustomReportEnabled || core.StringValue(old.VersionID) != oldVersionID || defaultOn.CustomReportStatus != "pending" {
		t.Fatal("unexpected saved Run choice", defaultOn, off, explicitOn, old)
	}
	if body := admin("POST", testAPI+"/runs", `{"versionId":"`+oldVersionID+`","customReport":true}`, 409).Body.String(); !strings.Contains(body, "custom_report_not_configured") {
		t.Fatal("missing configured-report error", body)
	}
	admin("POST", testAPI+"/runs", `{"versionId":"20000000-0000-4000-8000-000000000002"}`, 404)
	admin("POST", testAPI+"/runs", `{"customReport":{}}`, 400)
	for _, path := range []string{testAPI + "/versions/" + versionID, testAPI + "/versions?view=summary"} {
		if body := admin("GET", path, "", 200).Body.String(); !strings.Contains(body, `"hasCustomReport":true`) {
			t.Fatal("version hid available reporting", body)
		}
	}

	config.Items[0].Title = "之後的設定"
	nextVersionID := publishFixture(4)
	if _, err := p.DB.ExecContext(ctx, `UPDATE runs SET custom_report=NULL WHERE id=$1`, defaultOn.ID); err == nil {
		t.Fatal("Run accepted a custom report snapshot mutation")
	}
	startNode := func(version int) *recordPeer {
		t.Helper()
		peer := &recordPeer{}
		nodeCtx := node.WithPrincipal(ctx, node.Principal{DeploymentToken: true})
		session, err := engine.AttachAuthenticatedManager(nodeCtx, manager, peer, core.ManagerHello{
			Capacity: 4, CustomReportSchemaVersion: version,
		}, nil, false)
		check(err)
		check(engine.Handle(ctx, session, core.NewEnvelope("heartbeat", manager, "", "", map[string]any{"active": []core.ActiveAttempt{}})))
		check(engine.Tick(ctx))
		return peer
	}
	legacy := startNode(0)
	if len(legacy.messages) != 2 || legacy.messages[0].RunID != off.ID || legacy.messages[1].RunID != old.ID {
		t.Fatalf("legacy node claimed runs requiring the new capability: %+v", legacy.messages)
	}
	for _, msg := range legacy.messages {
		if bytes.Contains(msg.Payload, []byte(`"customReport"`)) || bytes.Contains(msg.Payload, []byte(`"versionId"`)) {
			t.Fatal("closed reporting added new fields to legacy dispatch", string(msg.Payload))
		}
	}
	node := startNode(1)
	if len(node.messages) != 4 {
		t.Fatalf("expected both legacy replays plus two report runs, got %d dispatches", len(node.messages))
	}
	first, second := node.messages[2], node.messages[3]
	for i, assignment := range []core.Envelope{first, second} {
		var payload struct {
			VersionID    string
			CustomReport *rundomain.CustomReportSettings
		}
		check(json.Unmarshal(assignment.Payload, &payload))
		if assignment.RunID != []rundomain.Run{defaultOn, explicitOn}[i].ID || payload.VersionID != versionID ||
			payload.CustomReport == nil || len(payload.CustomReport.Items) != 1 || payload.CustomReport.Items[0].Title != "應付金額" {
			t.Fatal("dispatch lost the immutable version or report settings", string(assignment.Payload))
		}
	}
	future := startNode(2)
	if len(future.messages) != 2 || future.messages[0].RunID != off.ID || future.messages[1].RunID != old.ID {
		t.Fatal("incompatible connection replayed enabled reporting", future.messages)
	}
	replayed := startNode(1)
	if len(replayed.messages) != 4 || replayed.messages[0].AttemptID != first.AttemptID ||
		!bytes.Equal(replayed.messages[0].Payload, first.Payload) {
		t.Fatal("replay lost the same attempt or its settings", replayed.messages)
	}

	upload := func(frame core.Envelope, name string, body []byte, status int) {
		t.Helper()
		r := request("POST", "/api/manager/runs/"+frame.RunID+"/artifacts/"+name, body)
		r.Header.Set("Authorization", "Bearer "+managerToken)
		r.Header.Set("X-Attempt-Id", frame.AttemptID)
		call(r, status)
	}
	artifactPath := func(runID, name string) string { return "/api/runs/" + runID + "/artifacts/" + name }
	html := []byte("<!doctype html><h1>客製報告</h1>")
	upload(legacy.messages[0], rundomain.CustomReportHTML, html, 400)
	admin("GET", artifactPath(off.ID, rundomain.CustomReportHTML), "", 404)
	upload(legacy.messages[0], "report.html", html, 200)
	upload(legacy.messages[0], "results.json", []byte("{}"), 200)
	check(p.RunService.Complete(ctx, manager, off.ID, legacy.messages[0].AttemptID, rundomain.Result{Status: "succeeded"}))

	png, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+a8g4AAAAASUVORK5CYII=")
	check(err)
	name := fmt.Sprintf("data/%x.png", sha1.Sum(png))
	html = []byte(`<!doctype html><img alt="金額" src="` + name + `">`)
	index := func(run, attempt string) []byte {
		return []byte(`{"schemaVersion":1,"status":"complete","runId":"` + run + `","attemptId":"` + attempt +
			`","items":[{"id":"total","status":"complete","artifact":"` + name + `"}]}`)
	}
	upload(first, rundomain.CustomReportIndex, index(first.RunID, second.AttemptID), 400)
	upload(first, rundomain.CustomReportIndex, index(first.RunID, first.AttemptID), 200)
	upload(first, rundomain.CustomReportIndex, index(first.RunID, first.AttemptID), 200)
	upload(first, rundomain.CustomReportHTML, html, 200)
	upload(first, "report.html", html, 200)
	upload(first, "results.json", []byte("{}"), 200)
	upload(first, name, png, 200)
	check(p.RunService.Complete(ctx, manager, first.RunID, first.AttemptID, rundomain.Result{Status: "succeeded"}))

	// An index can survive a PNG upload failure. Even a stored PNG from a
	// different attempt cannot make this report complete.
	upload(second, rundomain.CustomReportHTML, html, 200)
	upload(second, rundomain.CustomReportIndex, index(second.RunID, second.AttemptID), 200)
	_, err = p.DB.ExecContext(ctx, `INSERT INTO artifacts(run_id,name,attempt_id,storage_key,size_bytes,sha256)
 VALUES($1,$2,$3,'stale',1,'stale')`, second.RunID, name, core.NewID())
	check(err)
	check(p.RunService.Complete(ctx, manager, second.RunID, second.AttemptID, rundomain.Result{Status: "failed", Error: "assertion failed"}))
	admin("GET", artifactPath(second.RunID, name), "", 404)
	noReport := create(`{"customReport":true}`)
	if core.StringValue(noReport.VersionID) != nextVersionID {
		t.Fatal("new runs did not pick up the newly published version")
	}
	latest := startNode(1)
	if len(latest.messages) != 2 || latest.messages[1].RunID != noReport.ID {
		t.Fatal("the next capable dispatch was not available", latest.messages)
	}
	missing := latest.messages[1]
	upload(missing, "report.html", html, 200)
	upload(missing, "results.json", []byte("{}"), 200)
	check(p.RunService.Complete(ctx, manager, missing.RunID, missing.AttemptID, rundomain.Result{Status: "succeeded"}))
	for _, example := range []struct {
		id, status, reportStatus string
		hasHTML                  bool
	}{
		{first.RunID, "succeeded", "ready", true},
		{second.RunID, "failed", "partial", true},
		{off.ID, "succeeded", "", false},
		{noReport.ID, "succeeded", "unavailable", false},
	} {
		var run rundomain.Run
		check(json.Unmarshal(admin("GET", "/api/runs/"+example.id, "", 200).Body.Bytes(), &run))
		if run.Status != example.status || run.CustomReportStatus != example.reportStatus ||
			(run.CustomReportURL != "") != example.hasHTML {
			t.Fatal("report status did not track stored evidence separately", run)
		}
	}
	if history := admin("GET", testAPI+"/runs?view=summary", "", 200).Body.Bytes(); !bytes.Contains(history, []byte(`"customReportStatus":"partial"`)) {
		t.Fatal("Run summary hid report availability", string(history))
	}
	artifacts := admin("GET", "/api/runs/"+first.RunID+"/artifacts", "", 200).Body.String()
	if !strings.Contains(artifacts, `"kind":"custom-report"`) || !strings.Contains(artifacts, `"kind":"custom-report-index"`) {
		t.Fatal("report attachments lost their types", artifacts)
	}
	if response := admin("GET", artifactPath(first.RunID, rundomain.CustomReportIndex), "", 200); response.Header().Get("Content-Type") != "application/json" ||
		!bytes.Equal(response.Body.Bytes(), index(first.RunID, first.AttemptID)) {
		t.Fatal("downloaded index differs from the saved evidence")
	}

	qa := admin("POST", "/api/dev-login", `{"userId":"dev-qa"}`, 200).Result().Cookies()[0]
	getAsQA := func(path string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := request("GET", path, nil)
		r.AddCookie(qa)
		return call(r, want)
	}
	pagePath := getAsQA(artifactPath(first.RunID, rundomain.CustomReportHTML), 307).Header().Get("Location")
	page := getAsQA(pagePath, 200)
	csp := page.Header().Get("Content-Security-Policy")
	if !bytes.Equal(page.Body.Bytes(), html) || !strings.HasPrefix(csp, "sandbox;") || !strings.Contains(csp, "default-src 'none'") {
		t.Fatal("custom HTML did not retain its static sandbox", csp)
	}
	pngPath := strings.TrimSuffix(pagePath, rundomain.CustomReportHTML) + name
	if screenshot := call(request("GET", pngPath, nil), 200); !bytes.Equal(screenshot.Body.Bytes(), png) {
		t.Fatal("Run-scoped evidence differs")
	}
	call(request("GET", strings.Replace(pngPath, first.RunID, second.RunID, 1), nil), 401)
	site := admin("POST", "/api/dev-login", `{"userId":"dev-site-admin"}`, 200).Result().Cookies()[0]
	revoke := request("PUT", "/api/workspaces/"+test.WorkspaceID+"/members/dev-qa", []byte(`{"role":"none"}`))
	revoke.AddCookie(site)
	call(revoke, 200)
	getAsQA(artifactPath(first.RunID, rundomain.CustomReportHTML), 404)
	getAsQA(artifactPath(first.RunID, rundomain.CustomReportIndex), 404)
	call(request("GET", pngPath, nil), 404)
}
