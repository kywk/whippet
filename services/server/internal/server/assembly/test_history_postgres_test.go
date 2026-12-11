//go:build integration

package assembly

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/run"
)

func TestHistoryHTTPPostgres(t *testing.T) {
	p, ctx := workspaceTestDB(t)

	const workspaceID = "00000000-0000-4000-8000-000000000001"
	const testID = "10000000-0000-4000-8000-000000000001"
	const otherTestID = "10000000-0000-4000-8000-000000000002"
	const initialVersion = "20000000-0000-4000-8000-000000000001"
	const otherVersion = "20000000-0000-4000-8000-000000000002"
	runsPath := "/api/tests/" + testID + "/runs"
	versionsPath := "/api/tests/" + testID + "/versions"
	const summary = "?view=summary"
	exec := func(t *testing.T, query string, args ...any) {
		t.Helper()
		if _, err := p.DB.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	addRun := func(t *testing.T, owner, status string) string {
		t.Helper()
		id := core.NewID()
		exec(t, `INSERT INTO runs(script_origin,id,test_id,workspace_id,version_id,script_snapshot,timeout_ms,workspace_settings,status,created_at)
            SELECT 'manual',$1,t.id,t.workspace_id,t.published_version_id,'fixture',60000,w.settings,$3,'2026-11-28T10:00:00Z'
            FROM tests t JOIN workspaces w ON w.id=t.workspace_id WHERE t.id=$2`, id, owner, status)
		return id
	}
	addVersion := func(owner string, number int, proof *string) string {
		t.Helper()
		id := core.NewID()
		exec(t, `INSERT INTO test_versions(id,test_id,version,source_revision,script,timeout_ms,workspace_settings,created_at,
            validation_run_id,script_origin,description,background_summary)
            SELECT $1,t.id,$3,2,'full fixture script',60000,w.settings,'2026-11-28T10:00:00Z',$4,'manual',
            E'Original description\nsecond line','original background'
            FROM tests t JOIN workspaces w ON w.id=t.workspace_id WHERE t.id=$2`, id, owner, number, proof)
		return id
	}

	oldestActive := addRun(t, testID, "queued")
	newerActive := addRun(t, testID, "running")
	for range 25 {
		addRun(t, testID, "succeeded")
	}
	otherRun := addRun(t, otherTestID, "succeeded")
	session, _, err := p.TestcaseService.StartEditingSession(ctx, testID)
	if err != nil {
		t.Fatal(err)
	}
	validation := core.NewID()
	exec(t, `INSERT INTO runs(script_origin,id,test_id,workspace_id,editing_session_id,draft_revision,kind,script_snapshot,script_hash,
            timeout_ms,workspace_settings,status)
          SELECT 'manual',$1,t.id,t.workspace_id,$3,$4,'validation','fixture','fixture',60000,w.settings,'succeeded'
          FROM tests t JOIN workspaces w ON w.id=t.workspace_id WHERE t.id=$2`,
		validation, testID, session.ID, session.Draft.Revision)
	const manager = "test-history-fixture"
	if err := p.Nodes.RegisterManager(ctx, manager, 1); err != nil {
		t.Fatal(err)
	}
	partial, attempt := core.NewID(), core.NewID()
	exec(t, `INSERT INTO runs(script_origin,id,test_id,workspace_id,editing_session_id,draft_revision,kind,status,script_snapshot,script_hash,
            timeout_ms,workspace_settings,workspace_context,author_payload,author_partial,attempt_id,manager_id)
          SELECT 'ai',$1,t.id,t.workspace_id,$3,$4,'author','succeeded','fixture','fixture',60000,w.settings,
			jsonb_build_object('workspaceId',w.id),'{"skillId":"test-author"}',
            '{"reason":"budget_exhausted","nextStep":"continue from fixture"}',$5,$6
          FROM tests t JOIN workspaces w ON w.id=t.workspace_id WHERE t.id=$2`, partial, testID, session.ID, session.Draft.Revision, attempt, manager)
	exec(t, `INSERT INTO run_events(run_id,event_id,attempt_id,kind,message) VALUES($1,'progress',$2,'log','full progress')`, partial, attempt)
	exec(t, `INSERT INTO artifacts(run_id,name,attempt_id,storage_key,size_bytes,sha256) VALUES($1,'report.html',$2,'fixture',1,'fixture')`, partial, attempt)
	previous, latest := addVersion(testID, 3, nil), addVersion(testID, 7, &validation)
	exec(t, `UPDATE tests SET published_version_id=$2 WHERE id=$1`, testID, latest)
	description := "覆寫說明\r\n第二行"
	background := "覆寫背景"
	exec(t, `INSERT INTO test_version_notes(version_id,description_override,background_summary_override) VALUES($1,$2,$3)`, latest, description, background)

	outsideWorkspace, err := p.WorkspaceService.CreateWorkspace(ctx, "History access fixture")
	if err != nil {
		t.Fatal(err)
	}
	outsideTest, err := p.TestcaseService.CreateTest(ctx, outsideWorkspace.ID, "Outside Test", "")
	if err != nil {
		t.Fatal(err)
	}
	outsideVersion := addVersion(outsideTest.ID, 1, nil)
	exec(t, `UPDATE tests SET published_version_id=$2 WHERE id=$1`, outsideTest.ID, outsideVersion)
	outsideRun := addRun(t, outsideTest.ID, "succeeded")
	exec(t, `DELETE FROM workspace_memberships WHERE workspace_id=$1 AND user_id=$2`, outsideWorkspace.ID, access.DevelopmentQA)

	handler := newFixtureAPI(p, nil, nil, "fixture-manager", slog.Default()).WithAdminAccess(fixtureAdminKey, fixtureOrigin).Handler(nil)
	login := httptest.NewRequest(http.MethodPost, fixtureOrigin+"/api/dev-login", strings.NewReader(`{"userId":"dev-qa"}`))
	login.Header.Set("Origin", fixtureOrigin)
	login.Header.Set("X-Whippet-Admin-Token", fixtureAdminKey)
	loggedIn := httptest.NewRecorder()
	handler.ServeHTTP(loggedIn, login)
	if loggedIn.Code != http.StatusOK || len(loggedIn.Result().Cookies()) != 1 {
		t.Fatalf("QA login: %d %s", loggedIn.Code, loggedIn.Body)
	}
	qa := loggedIn.Result().Cookies()[0]
	get := func(t *testing.T, path string, cookie *http.Cookie, status int) []byte {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, fixtureOrigin+path, nil)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != status {
			t.Fatalf("GET %s returned %d, want %d: %s", path, res.Code, status, res.Body)
		}
		return res.Body.Bytes()
	}
	readList := func(t *testing.T, path string, paged bool) run.HistoryPage[map[string]any] {
		t.Helper()
		body := get(t, path, qa, 200)
		var page run.HistoryPage[map[string]any]
		var fields map[string]json.RawMessage
		if json.Unmarshal(body, &page) != nil || json.Unmarshal(body, &fields) != nil ||
			page.Items == nil || (fields["nextAfter"] != nil) != paged {
			t.Fatalf("unexpected list envelope: %s", body)
		}
		return page
	}
	assertIDs := func(t *testing.T, page run.HistoryPage[map[string]any], ids ...string) {
		t.Helper()
		if len(page.Items) != len(ids) {
			t.Fatalf("got %d items, want %d", len(page.Items), len(ids))
		}
		for i, id := range ids {
			if page.Items[i]["id"] != id {
				t.Fatalf("item %d: got %v, want %s", i, page.Items[i]["id"], id)
			}
		}
	}

	t.Run("Run pages and batch", func(t *testing.T) {
		full := readList(t, runsPath, false)
		first := readList(t, runsPath+summary+"&limit=25", true)
		if len(first.Items) != 25 || first.NextAfter == nil {
			t.Fatal("first page missing rows or cursor")
		}
		addRun(t, testID, "succeeded")
		last := readList(t, runsPath+summary+"&limit=25&after="+*first.NextAfter, true)
		if last.NextAfter != nil || len(first.Items)+len(last.Items) != len(full.Items) {
			t.Fatal("paging changed after insertion or returned an extra cursor")
		}
		for i, item := range append(first.Items, last.Items...) {
			want := full.Items[i]
			fields := []string{"workspaceSettings", "workspaceContext", "progressEvents", "authorPartial"}
			if item["id"] == partial {
				for _, field := range fields {
					if want[field] == nil {
						t.Fatalf("legacy list lost %s", field)
					}
				}
				if item["reportUrl"] != "/api/runs/"+partial+"/artifacts/report.html" || item["authorPartialReason"] != "budget_exhausted" {
					t.Fatalf("partial Run lost report or reason: %v", item)
				}
				want["authorPartialReason"] = "budget_exhausted"
			}
			for _, field := range fields {
				delete(want, field)
			}
			if !reflect.DeepEqual(item, want) {
				t.Fatalf("summary differs from legacy status fields: got %v, want %v", item, want)
			}
		}
		var detail map[string]any
		if err := json.Unmarshal(get(t, "/api/runs/"+partial, qa, 200), &detail); err != nil ||
			detail["authorPartial"] == nil || detail["authorPartialReason"] != nil {
			t.Fatalf("unexpected partial Run detail: %v %v", detail, err)
		}

		active := readList(t, runsPath+summary+"&limit=1&active=true", true)
		assertIDs(t, active, newerActive)
		if active.NextAfter == nil {
			t.Fatal("active page lost cursor")
		}
		exec(t, `UPDATE runs SET status='cancelled' WHERE id=$1`, newerActive)
		activeLast := readList(t, runsPath+summary+"&limit=1&active=true&after="+*active.NextAfter, true)
		assertIDs(t, activeLast, oldestActive)
		if activeLast.NextAfter != nil {
			t.Fatal("an exact final page has a cursor")
		}

		batch := runsPath + summary + "&ids="
		matches := readList(t, batch+strings.Join([]string{newerActive, otherRun, core.NewID(), outsideRun, partial, partial}, ","), true)
		assertIDs(t, matches, partial, newerActive)
		if matches.NextAfter != nil || matches.Items[1]["status"] != "cancelled" {
			t.Fatal("batch should include requested terminal runs in a single response")
		}
		assertIDs(t, readList(t, batch+otherRun+","+outsideRun, true))
		ids := make([]string, 0, len(full.Items))
		for _, item := range full.Items {
			ids = append(ids, item["id"].(string))
		}
		assertIDs(t, readList(t, batch+strings.Join(ids, ","), true), ids...)
		assertIDs(t, readList(t, batch+strings.Repeat(partial+",", 99)+partial, true), partial)
		for _, invalid := range []string{batch, batch + "invalid", batch + strings.Repeat(partial+",", 100) + partial,
			batch + partial + "&active=true", runsPath + summary + "&after=" + otherRun, runsPath + summary + "&limit=0"} {
			get(t, invalid, qa, http.StatusBadRequest)
		}
	})

	t.Run("independent formal and editing pages", func(t *testing.T) {
		formal := addRun(t, testID, "succeeded")
		reportAttempt := core.NewID()
		exec(t, `UPDATE runs SET attempt_id=$2,manager_id=$3 WHERE id=$1`, formal, reportAttempt, manager)
		exec(t, `INSERT INTO artifacts(run_id,name,attempt_id,storage_key,size_bytes,sha256)
            VALUES($1,'report.html',$2,'fixture',1,'fixture')`, formal, reportAttempt)
		for range 25 {
			exec(t, `INSERT INTO runs(script_origin,id,test_id,workspace_id,editing_session_id,draft_revision,kind,script_snapshot,script_hash,
                timeout_ms,workspace_settings,status)
                SELECT 'manual',$1,t.id,t.workspace_id,$3,$4,'validation','fixture','fixture',60000,w.settings,'succeeded'
                FROM tests t JOIN workspaces w ON w.id=t.workspace_id WHERE t.id=$2`, core.NewID(), testID, session.ID, session.Draft.Revision)
		}
		formalPath := runsPath + summary + "&scope=formal&limit=1"
		editingPath := runsPath + summary + "&scope=editing&editingSessionId=" + session.ID
		formalPage := readList(t, formalPath, true)
		assertIDs(t, formalPage, formal)
		if formalPage.NextAfter == nil || formalPage.Items[0]["reportUrl"] != "/api/runs/"+formal+"/artifacts/report.html" {
			t.Fatal("newer editing Runs displaced the formal report")
		}
		editingPage := readList(t, editingPath, true)
		if len(editingPage.Items) != 25 || editingPage.NextAfter == nil {
			t.Fatal("expected an independent editing page")
		}
		last := readList(t, editingPath+"&after="+*editingPage.NextAfter, true)
		assertIDs(t, last, partial, validation)
		if last.NextAfter != nil || last.Items[0]["authorPartialReason"] != "budget_exhausted" {
			t.Fatal("editing page lost candidate or terminal cursor")
		}
		get(t, formalPath+"&after="+*editingPage.NextAfter, qa, 400)
		get(t, editingPath+"&after="+formal, qa, 400)
		get(t, runsPath+summary+"&scope=editing&editingSessionId="+core.NewID(), qa, 400)
		get(t, formalPath+"&editingSessionId="+session.ID, qa, 400)
	})

	t.Run("version pages and detail", func(t *testing.T) {
		full := readList(t, versionsPath, false)
		assertIDs(t, full, latest, previous, initialVersion)
		page := readList(t, versionsPath+summary+"&limit=1", true)
		assertIDs(t, page, latest)
		item := page.Items[0]
		if page.NextAfter == nil || item["previousVersionId"] != previous || item["validationRunId"] != validation ||
			item["testId"] != testID || item["description"] != "覆寫說明" || item["scriptOrigin"] != "manual" ||
			item["revision"] != float64(2) || item["createdAt"] != "2026-11-28T10:00:00Z" || item["hasCustomReport"] != false || len(item) != 9 {
			t.Fatalf("unexpected version summary: %v", item)
		}
		older := readList(t, versionsPath+summary+"&limit=2&after="+*page.NextAfter, true)
		assertIDs(t, older, previous, initialVersion)
		if older.NextAfter != nil || older.Items[0]["previousVersionId"] != initialVersion ||
			older.Items[1]["previousVersionId"] != nil || older.Items[1]["validationRunId"] != nil {
			t.Fatal("lost previous version or nullable legacy fields")
		}
		for i, id := range []string{latest, previous, initialVersion} {
			var detail map[string]any
			if err := json.Unmarshal(get(t, versionsPath+"/"+id, qa, 200), &detail); err != nil || !reflect.DeepEqual(detail, full.Items[i]) {
				t.Fatalf("detail differs from legacy version: %v %v", detail, err)
			}
		}
		if full.Items[0]["description"] != description || full.Items[0]["backgroundSummary"] != background || full.Items[0]["script"] != "full fixture script" {
			t.Fatal("full version lost script or editable notes")
		}
		get(t, versionsPath+"/"+otherVersion, qa, 404)
		get(t, versionsPath+"/"+outsideVersion, qa, 404)
		get(t, versionsPath+summary+"&after="+otherVersion, qa, 400)
	})

	t.Run("history access", func(t *testing.T) {
		outsidePath := "/api/tests/" + outsideTest.ID
		get(t, outsidePath+"/runs"+summary, qa, 404)
		get(t, outsidePath+"/versions"+summary, qa, 404)
		get(t, outsidePath+"/versions/"+outsideVersion, qa, 404)
		get(t, runsPath+summary+"&workspaceId="+outsideWorkspace.ID, qa, 404)
		get(t, versionsPath+"/"+latest, nil, 401)
		exec(t, `UPDATE tests SET deleted_at=now() WHERE id=$1`, otherTestID)
		get(t, "/api/tests/"+otherTestID+"/versions/"+otherVersion, qa, 404)
		get(t, "/api/tests/"+otherTestID+"/runs"+summary, qa, 404)
		if _, err := p.TestcaseService.DiscardEditingSession(ctx, testID, session.ID, session.Draft.Revision); err != nil {
			t.Fatal(err)
		}
		if err := p.TestcaseService.ArchiveTest(ctx, testID); err != nil {
			t.Fatal(err)
		}
		assertIDs(t, readList(t, runsPath+summary+"&active=true", true), oldestActive)
		archivedEditing := readList(t, runsPath+summary+"&scope=editing&limit=1", true)
		if len(archivedEditing.Items) != 1 || archivedEditing.NextAfter == nil {
			t.Fatal("archived editing history lost paging")
		}
		get(t, runsPath+summary+"&scope=formal&limit=1", qa, 200)
		assertIDs(t, readList(t, versionsPath+summary, true), latest, previous, initialVersion)
		get(t, versionsPath+"/"+latest, qa, 200)
		exec(t, `DELETE FROM workspace_memberships WHERE workspace_id=$1 AND user_id=$2`, workspaceID, access.DevelopmentQA)
		get(t, runsPath+summary, qa, 404)
		get(t, versionsPath+summary, qa, 404)
		get(t, versionsPath+"/"+latest, qa, 404)
	})
}
