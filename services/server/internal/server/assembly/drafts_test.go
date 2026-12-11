package assembly

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/core"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func TestPublicationRequiresCurrentValidatedRevisionAndReport(t *testing.T) {
	id := core.NewID()
	base := testcase.DraftState{Draft: testcase.Draft{TestID: core.NewID(), Revision: 2, Script: "test('current', () => {});", ValidationRunID: &id}, TimeoutMS: 60000}
	base.Hash = core.ScriptHash(base.Script)
	base.WorkspaceSettings = &workspacedomain.WorkspaceSettings{Revision: 1, Sites: []workspacedomain.WorkspaceSite{}, TimeoutMS: 60000}
	proof := testcase.PublicationProof{ID: id, TestID: base.TestID, Kind: "validation", Status: "succeeded", Revision: 2,
		Script: base.Script, Hash: base.Hash, TimeoutMS: 60000, ReportReady: true}
	proof.Settings = base.WorkspaceSettings
	if err := testcase.CheckPublication(2, true, base, proof); err != nil {
		t.Fatalf("current successful revision with saved report must publish: %v", err)
	}
	cases := []struct {
		name   string
		change func(*testcase.DraftState, *testcase.PublicationProof)
	}{
		{"missing_validation", func(d *testcase.DraftState, _ *testcase.PublicationProof) { d.ValidationRunID = nil }},
		{"old_revision_success", func(_ *testcase.DraftState, v *testcase.PublicationProof) { v.Revision = 1 }},
		{"wrong_validation", func(_ *testcase.DraftState, v *testcase.PublicationProof) { v.ID = core.NewID() }},
		{"other_test", func(_ *testcase.DraftState, v *testcase.PublicationProof) { v.TestID = core.NewID() }},
		{"published_run_is_not_validation", func(_ *testcase.DraftState, v *testcase.PublicationProof) { v.Kind = "run" }},
		{"old_script", func(_ *testcase.DraftState, v *testcase.PublicationProof) { v.Script = "old" }},
		{"wrong_hash", func(_ *testcase.DraftState, v *testcase.PublicationProof) { v.Hash = "old" }},
		{"changed_settings", func(_ *testcase.DraftState, v *testcase.PublicationProof) { v.TimeoutMS++ }},
		{"missing_settings", func(_ *testcase.DraftState, v *testcase.PublicationProof) { v.Settings = nil }},
		{"changed_url_same_timeout", func(_ *testcase.DraftState, v *testcase.PublicationProof) {
			settings := *v.Settings
			settings.DefaultTestURL = "https://other.example.test/"
			v.Settings = &settings
		}},
		{"changed_sites_same_timeout", func(_ *testcase.DraftState, v *testcase.PublicationProof) {
			settings := *v.Settings
			settings.Sites = []workspacedomain.WorkspaceSite{{Name: "other", URL: "https://other.example.test/"}}
			v.Settings = &settings
		}},
		{"changed_settings_revision", func(_ *testcase.DraftState, v *testcase.PublicationProof) {
			settings := *v.Settings
			settings.Revision++
			v.Settings = &settings
		}},
		{"failed_validation", func(_ *testcase.DraftState, v *testcase.PublicationProof) { v.Status = "failed" }},
		{"queued_validation", func(_ *testcase.DraftState, v *testcase.PublicationProof) { v.Status = "queued" }},
		{"cancelled_validation", func(_ *testcase.DraftState, v *testcase.PublicationProof) { v.Status = "cancelled" }},
		{"missing_report", func(_ *testcase.DraftState, v *testcase.PublicationProof) { v.ReportReady = false }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d, v := base, proof
			tc.change(&d, &v)
			if err := testcase.CheckPublication(2, true, d, v); !errors.Is(err, core.ErrConflict) {
				t.Fatalf("unsafe publication accepted: %v", err)
			}
		})
	}
	if err := testcase.CheckPublication(1, true, base, proof); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("stale UI revision accepted: %v", err)
	}
	if err := testcase.CheckPublication(2, false, base, proof); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("publication without user confirmation accepted: %v", err)
	}
}

func TestPublicationReportMustExistOnDisk(t *testing.T) {
	files, err := rundomain.NewLocalArtifacts(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a, err := files.Save(core.NewID(), core.NewID(), "report.html", strings.NewReader("<html>real report</html>"))
	if err != nil {
		t.Fatal(err)
	}
	p := (&services{}).WithRun(files)
	key := sql.NullString{String: a.StorageKey, Valid: true}
	size := sql.NullInt64{Int64: a.Size, Valid: true}
	if !p.RunService.ReportReady(key, size) {
		t.Fatal("saved readable report rejected")
	}
	if p.RunService.ReportReady(sql.NullString{}, size) || p.RunService.ReportReady(key, sql.NullInt64{}) ||
		p.RunService.ReportReady(key, sql.NullInt64{Valid: true}) ||
		p.RunService.ReportReady(key, sql.NullInt64{Int64: a.Size + 1, Valid: true}) ||
		p.RunService.ReportReady(sql.NullString{String: "missing-report", Valid: true}, size) {
		t.Fatal("metadata without a matching non-empty physical report accepted")
	}
}

type draftHTTPStore struct{ fixtureTests }

func (draftHTTPStore) SaveDraft(context.Context, string, string, int, string) (testcase.Draft, error) {
	return testcase.Draft{}, core.ErrConflict
}

func TestDraftHTTPRejectsStaleAndInvalidRequests(t *testing.T) {
	store := draftHTTPStore{}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler := newFixtureAPI(store, nil, newFixtureEngine(store, log), "test", log).WithAdminAccess(fixtureAdminKey, "").Handler(nil)
	for _, tc := range []struct {
		method, suffix, body string
		status               int
	}{
		{"PUT", "/draft", `{"editingSessionId":"00000000-0000-4000-8000-000000000001","revision":1,"script":"changed"}`, 409},
		{"PUT", "/draft", `{"revision":1}`, 400},
		{"PUT", "/draft", `{"revision":0,"script":"changed"}`, 400},
		{"PUT", "/draft", `{"revision":1,"script":"x"} {}`, 400},
		{"POST", "/publish", `{"revision":1,"confirmed":false}`, 400},
		{"POST", "/publish", `{"revision":1}`, 400},
		{"POST", "/draft/validate", `{"revision":0}`, 400},
	} {
		r := httptest.NewRequest(tc.method, "/api/tests/"+core.NewID()+tc.suffix, strings.NewReader(tc.body))
		r.Header.Set("X-Whippet-Admin-Token", fixtureAdminKey)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != tc.status || !strings.Contains(w.Body.String(), `"error"`) {
			t.Fatalf("%s %s: expected %d, got %d %s", tc.method, tc.suffix, tc.status, w.Code, w.Body)
		}
	}
}
