//go:build integration

package assembly

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

func TestWorkspaceRunActivityPostgres(t *testing.T) {
	p, ctx := workspaceTestDB(t)

	const workspaceID = "00000000-0000-4000-8000-000000000001"
	const publishedID = "10000000-0000-4000-8000-000000000001"
	const archivedID = "10000000-0000-4000-8000-000000000002"
	other, err := p.WorkspaceService.CreateWorkspace(ctx, "Scope isolation")
	if err != nil {
		t.Fatal(err)
	}
	draft, err := p.TestcaseService.CreateTest(ctx, workspaceID, "Active draft", "")
	if err != nil {
		t.Fatal(err)
	}
	editor, _, err := p.TestcaseService.StartEditingSession(ctx, draft.ID)
	if err != nil || editor.Draft == nil {
		t.Fatal("open draft", err)
	}
	foreign, err := p.TestcaseService.CreateTest(ctx, other.ID, "Other Workspace draft", "")
	if err != nil {
		t.Fatal(err)
	}
	otherEditor, _, err := p.TestcaseService.StartEditingSession(ctx, foreign.ID)
	if err != nil || otherEditor.Draft == nil {
		t.Fatal("open other draft", err)
	}
	const manager = "run-activity-fixture"
	if err := p.Nodes.RegisterManager(ctx, manager, 1); err != nil {
		t.Fatal(err)
	}
	addRun := func(testID, kind, status, created string, session *testcase.EditingSession, skill string, partial, attempt *string) string {
		t.Helper()
		id := core.NewID()
		var revision *int
		var sessionID *string
		if session != nil {
			revision = &session.Draft.Revision
			sessionID = &session.ID
		}
		var payload any
		if kind == "author" {
			payload = core.JSONText(map[string]string{"skillId": skill})
		}
		var managerID *string
		if attempt != nil {
			managerID = core.StringPointer(manager)
		}
		if _, err := p.DB.ExecContext(ctx, `INSERT INTO runs
 (script_origin,id,test_id,workspace_id,version_id,script_snapshot,script_hash,timeout_ms,workspace_settings,editing_session_id,draft_revision,
  kind,status,created_at,started_at,finished_at,author_payload,author_partial,attempt_id,manager_id,error)
 SELECT 'manual',$1,t.id,t.workspace_id,CASE WHEN $2='run' THEN t.published_version_id END,'fixture','fixture',60000,w.settings,$3,$4,
  $2,$5,$6::timestamptz,$6::timestamptz+interval '1 second',
  CASE WHEN $5 IN ('failed','succeeded') THEN $6::timestamptz+interval '2 seconds' END,$7,$8,$9,$10,'full history diagnostic'
 FROM tests t JOIN workspaces w ON w.id=t.workspace_id WHERE t.id=$11`, id, kind, sessionID, revision, status, created, payload, partial, attempt, managerID, testID); err != nil {
			t.Fatal(err)
		}
		return id
	}
	const earlier = "2026-11-20T10:00:00+08:00"
	const later = "2026-11-20T11:00:00+08:00"
	formalAttempt, authorAttempt, activeAttempt := core.NewID(), core.NewID(), core.NewID()
	formal := addRun(publishedID, "run", "succeeded", later, nil, "", nil, &formalAttempt)
	addRun(archivedID, "run", "succeeded", later, nil, "", nil, nil)
	partial := addRun(draft.ID, "author", "succeeded", later, &editor, "test-author", core.StringPointer(`{"reason":"budget_exhausted","nextStep":"full continuation guidance"}`), &authorAttempt)
	reply := addRun(draft.ID, "author", "succeeded", later, &editor, "test-author", nil, nil)
	validation := addRun(draft.ID, "validation", "failed", later, &editor, "", nil, nil)
	summary := addRun(draft.ID, "author", "succeeded", later, &editor, "acceptance-summary", nil, nil)
	active := addRun(draft.ID, "author", "running", earlier, &editor, "test-author", nil, &activeAttempt)
	addRun(foreign.ID, "validation", "failed", later, &otherEditor, "", nil, nil)
	if err := p.TestcaseService.ArchiveTest(ctx, archivedID); err != nil {
		t.Fatal(err)
	}
	if _, err := p.DB.ExecContext(ctx, `INSERT INTO artifacts(run_id,attempt_id,name,storage_key,size_bytes,sha256)
 VALUES($1,$2,'report.html','report',1,'fixture')`, formal, formalAttempt); err != nil {
		t.Fatal(err)
	}
	if _, err := p.DB.ExecContext(ctx, `INSERT INTO messages(id,conversation_id,role,content,run_id)
 VALUES($1,$2,'assistant','fixture response',$3)`, core.NewID(), editor.ConversationID, reply); err != nil {
		t.Fatal(err)
	}
	if _, err := p.DB.ExecContext(ctx, `INSERT INTO run_events(run_id,event_id,attempt_id,kind,message,created_at)
 VALUES($1,'late',$2,'log','active second',$5),($1,'early',$2,'log','active first',$6),
 ($1,'old',$3,'log','stale attempt',$6),($1,'start',$2,'started','started',$6),($4,'terminal',$3,'log','terminal log',$6)`,
		active, activeAttempt, authorAttempt, partial, later, earlier); err != nil {
		t.Fatal(err)
	}
	if _, err := p.DB.ExecContext(ctx, `DELETE FROM workspace_memberships WHERE workspace_id=$1 AND user_id=$2`, other.ID, access.DevelopmentQA); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler := newFixtureAPI(p, nil, nil, "fixture-manager", log).WithAdminAccess(fixtureAdminKey, fixtureOrigin).Handler(nil)
	call := func(method, path, body string, cookie *http.Cookie, expectedStatus int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, fixtureOrigin+path, strings.NewReader(body))
		r.Header.Set("Origin", fixtureOrigin)
		if method == http.MethodPost {
			r.Header.Set("X-Whippet-Admin-Token", fixtureAdminKey)
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != expectedStatus {
			t.Fatalf("%s %s returned %d, want %d: %s", method, path, w.Code, expectedStatus, w.Body)
		}
		return w
	}
	qa := call("POST", "/api/dev-login", `{"userId":"dev-qa"}`, nil, 200).Result().Cookies()[0]
	path := "/api/workspaces/" + workspaceID + "/run-activity"
	items := func(path string) []map[string]any {
		t.Helper()
		var response struct{ Items []map[string]any }
		if err := json.Unmarshal(call("GET", path, "", qa, 200).Body.Bytes(), &response); err != nil || response.Items == nil {
			t.Fatal("expected items array", err)
		}
		return response.Items
	}
	all := items(path)
	order := []string{active, summary, validation, reply, partial, formal}
	if len(all) != len(order) {
		t.Fatalf("got %d visible runs, want %d", len(all), len(order))
	}
	for i, id := range order {
		if all[i]["id"] != id {
			t.Fatalf("queue order at %d: got %v, want %s", i, all[i]["id"], id)
		}
	}
	if all[1]["authorMode"] != "summary" || all[3]["authorRepliedOnly"] != true ||
		all[5]["reportUrl"] != "/api/runs/"+formal+"/artifacts/report.html" ||
		!reflect.DeepEqual(all[0]["progressEvents"], []any{"active first", "active second"}) {
		t.Fatal("lost report, active trail, summary mode, or conversational reply")
	}
	byID := map[string]map[string]any{}
	for _, testID := range []string{publishedID, draft.ID} {
		for _, run := range items("/api/tests/" + testID + "/runs") {
			byID[run["id"].(string)] = run
		}
	}
	if byID[formal]["versionId"] == nil || byID[formal]["workspaceSettings"] == nil || !reflect.DeepEqual(byID[partial]["progressEvents"], []any{"terminal log"}) {
		t.Fatal("single test history no longer returns details")
	}
	fields := strings.Fields("id testId status kind createdAt startedAt finishedAt editingSessionId draftRevision reportUrl authorMode authorEngine authorPartial authorRepliedOnly progressEvents")
	for i, id := range order {
		full := byID[id]
		projected := map[string]any{}
		for _, field := range fields {
			if value, ok := full[field]; ok {
				projected[field] = value
			}
		}
		if detail, ok := projected["authorPartial"].(map[string]any); ok {
			projected["authorPartial"] = map[string]any{"reason": detail["reason"]}
		}
		if id != active {
			delete(projected, "progressEvents")
		}
		if !reflect.DeepEqual(all[i], projected) {
			t.Fatalf("activity and detailed history diverged for %s", id)
		}
	}
	filter := url.Values{"testId": {foreign.ID, archivedID, core.NewID(), publishedID, publishedID}}
	if filtered := items(path + "?" + filter.Encode()); len(filtered) != 1 || filtered[0]["id"] != formal {
		t.Fatal("filter returned archived, unknown, duplicate, or foreign rows")
	}
	if got := items(path + "?testId=" + foreign.ID); len(got) != 0 {
		t.Fatal("foreign Test was visible")
	}
	if got := items(path + "?" + strings.Repeat("testId="+publishedID+"&", run.MaxRunActivityTestIDs)); len(got) != 1 {
		t.Fatal("maximum number of filter values rejected or duplicated")
	}
	call("GET", path+"?"+strings.Repeat("testId="+publishedID+"&", run.MaxRunActivityTestIDs+1), "", qa, 400)
	call("GET", path+"?testId=", "", qa, 400)
	call("GET", path+"?testId=%zz", "", qa, 400)
	call("GET", path+"?workspaceId="+other.ID, "", qa, 404)
	call("GET", "/api/workspaces/"+other.ID+"/run-activity", "", qa, 404)
	call("GET", path, "", nil, 401)

	snapshot := func(query string) (run.RunActivitySnapshot, int) {
		t.Helper()
		res := call("GET", path+"?view=summary"+query, "", qa, 200)
		var page run.RunActivitySnapshot
		if err := json.Unmarshal(res.Body.Bytes(), &page); err != nil || page.Items == nil || page.TestIDs == nil {
			t.Fatalf("invalid snapshot: %s (%v)", res.Body, err)
		}
		return page, res.Body.Len()
	}
	changes := func(cursor string, limit string) (run.RunActivityChanges, int) {
		t.Helper()
		res := call("GET", path+"?view=changes&limit="+limit+"&cursor="+url.QueryEscape(cursor), "", qa, 200)
		var page run.RunActivityChanges
		if err := json.Unmarshal(res.Body.Bytes(), &page); err != nil || page.Cursor == "" || page.Items == nil || page.Completed == nil || page.TestIDs == nil {
			t.Fatalf("invalid changes: %s (%v)", res.Body, err)
		}
		return page, res.Body.Len()
	}
	formalPage := func(query string) (run.WorkspaceFormalRunPage, int) {
		t.Helper()
		res := call("GET", path+"?view=formal&limit=10"+query, "", qa, 200)
		var page run.WorkspaceFormalRunPage
		if err := json.Unmarshal(res.Body.Bytes(), &page); err != nil || page.Items == nil {
			t.Fatalf("invalid formal page: %s (%v)", res.Body, err)
		}
		return page, res.Body.Len()
	}

	t.Run("fixed change pages and out of order commits", func(t *testing.T) {
		// Rows originating before migration 055 have no change positions.
		if _, err := p.DB.ExecContext(ctx, `UPDATE runs SET activity_xid=NULL,activity_completion_xid=NULL WHERE workspace_id=$1`, workspaceID); err != nil {
			t.Fatal(err)
		}
		slow := addRun(publishedID, "run", "queued", later, nil, "", nil, nil)
		base, _ := snapshot("&limit=1")
		if base.Cursor == nil || base.NextAfter == nil || len(base.TestIDs) != 1 {
			t.Fatal("snapshot lost initial cursor or Test page")
		}
		older, _ := snapshot("&limit=1&after=" + *base.NextAfter)
		if older.Cursor != nil || len(older.TestIDs) != 1 || older.TestIDs[0] == base.TestIDs[0] {
			t.Fatalf("bad snapshot continuation: %+v", older)
		}
		end, _ := snapshot("&limit=100&after=" + older.TestIDs[0])
		if end.Cursor != nil || end.NextAfter != nil || len(end.TestIDs)+len(end.Items) != 0 {
			t.Fatalf("expected empty final page with no new cursor: %+v", end)
		}
		hasLegacyReport := false
		for _, run := range append(base.Items, older.Items...) {
			hasLegacyReport = hasLegacyReport || run.ID == formal && run.ReportURL == "/api/runs/"+formal+"/artifacts/report.html"
		}
		if !hasLegacyReport {
			t.Fatal("snapshot omitted a pre-migration report")
		}
		root := call("POST", "/api/dev-login", `{"userId":"dev-admin"}`, nil, 200).Result().Cookies()[0]
		otherPath := "/api/workspaces/" + other.ID + "/run-activity"
		call("GET", otherPath+"?view=changes&cursor="+*base.Cursor, "", root, 400)
		call("GET", otherPath+"?view=formal&after="+formal, "", root, 400)
		call("GET", path+"?view=summary&after="+foreign.ID, "", qa, 400)
		call("GET", path+"?view=changes&cursor=invalid", "", qa, 400)
		call("GET", path+"?view=changes&cursor="+(run.ActivityCursor{WorkspaceID: workspaceID, Since: "invalid"}).Encode(), "", qa, 400)

		pending, err := p.DB.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer pending.Rollback()
		if _, err := pending.ExecContext(ctx, `UPDATE runs SET status='failed',finished_at=now() WHERE id=$1`, slow); err != nil {
			t.Fatal(err)
		}
		progress := "author:tool:1:read_draft:succeeded"
		if err := p.RunService.AddEvent(ctx, manager, active, activeAttempt, core.Event{EventID: "recognized-progress", Kind: "log", Message: progress}); err != nil {
			t.Fatal(err)
		}
		newTest, err := p.TestcaseService.CreateTest(ctx, workspaceID, "First seen after snapshot", "")
		if err != nil {
			t.Fatal(err)
		}
		newEditor, _, err := p.TestcaseService.StartEditingSession(ctx, newTest.ID)
		if err != nil {
			t.Fatal(err)
		}
		fastAuthor := addRun(newTest.ID, "author", "succeeded", later, &newEditor, "test-author", nil, nil)
		fastAttempt := core.NewID()
		fastFormal := addRun(publishedID, "run", "succeeded", later, nil, "", nil, &fastAttempt)
		addRun(foreign.ID, "validation", "failed", later, &otherEditor, "", nil, nil)
		head, _ := changes(*base.Cursor, "1")
		if !head.HasMore || len(head.Completed) != 0 || !reflect.DeepEqual(head.TestIDs, []string{draft.ID}) {
			t.Fatalf("progress or fixed window missing: %+v", head)
		}
		foundProgress := false
		for _, run := range head.Items {
			foundProgress = foundProgress || run.ID == active && reflect.DeepEqual(run.ProgressEvents, []string{progress})
		}
		if !foundProgress {
			t.Fatal("active author tool progress missing")
		}
		// A report can supersede a Run's latest change while a completion is
		// waiting on a later page of the fixed window.
		if _, err := p.DB.ExecContext(ctx, `INSERT INTO artifacts(run_id,attempt_id,name,storage_key,size_bytes,sha256)
            VALUES($1,$2,'report.html','later fixture',1,'fixture')`, fastFormal, fastAttempt); err != nil {
			t.Fatal(err)
		}
		late := addRun(publishedID, "run", "succeeded", later, nil, "", nil, nil)
		if err := pending.Commit(); err != nil {
			t.Fatal(err)
		}

		second, _ := changes(head.Cursor, "1")
		if !second.HasMore || len(second.Completed) != 1 || second.Completed[0].ID != fastAuthor ||
			second.Completed[0].TestName != newTest.Name {
			t.Fatalf("unseen author completion missing: %+v", second)
		}
		last, _ := changes(second.Cursor, "1")
		if last.HasMore || !last.FormalChanged || len(last.Completed) != 1 || last.Completed[0].ID != fastFormal ||
			last.Completed[0].ReportURL != "/api/runs/"+fastFormal+"/artifacts/report.html" {
			t.Fatalf("fixed window lost a formal completion: %+v", last)
		}
		next, _ := changes(last.Cursor, "25")
		if next.HasMore || !next.FormalChanged || len(next.Completed) != 2 ||
			next.Completed[0].ID != slow || next.Completed[1].ID != late {
			t.Fatalf("missed late commit or repeated completion: %+v", next)
		}
		idle, _ := changes(next.Cursor, "25")
		if idle.HasMore || idle.FormalChanged || len(idle.Completed) != 0 || len(idle.Items) != 0 {
			t.Fatalf("idle cursor repeated activity: %+v", idle)
		}
	})

	t.Run("bounded responses at 1000 and 20000 runs", func(t *testing.T) {
		seed := func(first, last int) {
			t.Helper()
			if _, err := p.DB.ExecContext(ctx, `INSERT INTO runs
                (script_origin,id,test_id,workspace_id,version_id,script_snapshot,timeout_ms,workspace_settings,status,created_at)
                SELECT 'manual',md5('activity-fixture-'||i)::uuid,t.id,t.workspace_id,t.published_version_id,'fixture',60000,w.settings,
                    CASE i%4 WHEN 1 THEN 'cancelled' WHEN 2 THEN 'failed' ELSE 'succeeded' END,
                    now()-CASE i%4 WHEN 0 THEN interval '10 days' ELSE interval '1 day' END
                FROM generate_series($1::int,$2::int) i CROSS JOIN tests t JOIN workspaces w ON w.id=t.workspace_id
                WHERE t.id=$3`, first, last, publishedID); err != nil {
				t.Fatal(err)
			}
		}
		measure := func(size int) (run.WorkspaceFormalRunStats, int, int, int) {
			t.Helper()
			legacy := call("GET", path, "", qa, 200).Body.Len()
			base, summaryBytes := snapshot("")
			page, formalBytes := formalPage("")
			idle, changeBytes := changes(*base.Cursor, "25")
			if len(base.Items) > 12 || len(page.Items) != 10 || page.NextAfter == nil ||
				len(idle.Items) != 0 || changeBytes > 512 {
				t.Fatal("expected bounded snapshot, formal page and empty delta")
			}
			second, _ := formalPage("&after=" + *page.NextAfter)
			if len(second.Items) != 10 || second.Items[0].ID == page.Items[9].ID || second.Weekly != page.Weekly {
				t.Fatal("formal history did not seek past the cursor")
			}
			previous := page.Items[0].CreatedAt
			for _, current := range append(page.Items[1:], second.Items...) {
				if current.CreatedAt.After(previous) {
					t.Fatal("formal overview history must stay newest by creation time across pages")
				}
				previous = current.CreatedAt
			}
			t.Logf("%d fixture Runs: legacy=%d B summary=%d B formal=%d B idle=%d B", size, legacy, summaryBytes, formalBytes, changeBytes)
			return page.Weekly, legacy, summaryBytes, formalBytes
		}
		seed(1, 1000)
		small, smallLegacy, smallSummary, smallFormal := measure(1000)
		seed(1001, 20000)
		large, largeLegacy, largeSummary, largeFormal := measure(20000)
		if largeLegacy < 15*smallLegacy || largeSummary > smallSummary+512 || largeFormal > smallFormal+512 {
			t.Fatal("bounded activity grew with completed history")
		}
		if large.Total-small.Total != 14250 || large.Passed-small.Passed != 4750 || large.Unsuccessful-small.Unsuccessful != 4750 {
			t.Fatalf("server seven-day metrics: 1k=%+v, 20k=%+v", small, large)
		}
		// One very busy test surrounded by tests with no runs. Empty tests
		// must not inherit their neighbour's latest formal result.
		existing, _ := snapshot("&limit=100")
		if _, err := p.DB.ExecContext(ctx, `INSERT INTO tests(id,workspace_id,name)
			SELECT md5('empty-'||i)::uuid,$1,'Empty test' FROM generate_series(1,$2::int) i`,
			workspaceID, 100-len(existing.TestIDs)); err != nil {
			t.Fatal(err)
		}
		full, _ := snapshot("&limit=100")
		if len(full.TestIDs) != 100 || full.NextAfter != nil {
			t.Fatalf("unexpected full snapshot page: %d tests, next %v", len(full.TestIDs), full.NextAfter)
		}
		var latest string
		for _, item := range full.Items {
			if item.Kind == "run" {
				if item.TestID != publishedID {
					t.Fatal("unexpected formal run in sparse snapshot")
				}
				// A separate latest-by-finish anchor can follow in queue order.
				if latest == "" {
					latest = item.ID
				}
			}
		}
		var expected string
		if err := p.DB.QueryRowContext(ctx, `SELECT id FROM runs WHERE test_id=$1 AND kind='run'
			ORDER BY queue_seq DESC LIMIT 1`, publishedID).Scan(&expected); err != nil || latest != expected {
			t.Fatal("snapshot lost latest formal run", err, latest, expected)
		}
	})
}
