package server

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPublicationRequiresCurrentValidatedRevisionAndReport(t *testing.T) {
	id := NewID()
	base := draftState{Draft: Draft{TestID: NewID(), Revision: 2, Script: "test('current', () => {});", ValidationRunID: &id}, TimeoutMS: 60000}
	base.Hash = scriptHash(base.Script)
	base.WorkspaceSettings = &WorkspaceSettings{Revision: 1, Sites: []WorkspaceSite{}, TimeoutMS: 60000}
	proof := validationEvidence{ID: id, TestID: base.TestID, Kind: "validation", Status: "succeeded", Revision: 2,
		Script: base.Script, Hash: base.Hash, TimeoutMS: 60000, ReportReady: true}
	proof.Settings = base.WorkspaceSettings
	if err := checkPublication(2, true, base, proof); err != nil {
		t.Fatalf("current successful revision with saved report must publish: %v", err)
	}
	cases := []struct {
		name   string
		change func(*draftState, *validationEvidence)
	}{
		{"missing_validation", func(d *draftState, _ *validationEvidence) { d.ValidationRunID = nil }},
		{"old_revision_success", func(_ *draftState, v *validationEvidence) { v.Revision = 1 }},
		{"wrong_validation", func(_ *draftState, v *validationEvidence) { v.ID = NewID() }},
		{"other_test", func(_ *draftState, v *validationEvidence) { v.TestID = NewID() }},
		{"published_run_is_not_validation", func(_ *draftState, v *validationEvidence) { v.Kind = "run" }},
		{"old_script", func(_ *draftState, v *validationEvidence) { v.Script = "old" }},
		{"wrong_hash", func(_ *draftState, v *validationEvidence) { v.Hash = "old" }},
		{"changed_settings", func(_ *draftState, v *validationEvidence) { v.TimeoutMS++ }},
		{"missing_settings", func(_ *draftState, v *validationEvidence) { v.Settings = nil }},
		{"changed_url_same_timeout", func(_ *draftState, v *validationEvidence) {
			settings := *v.Settings
			settings.DefaultTestURL = "https://other.example.test/"
			v.Settings = &settings
		}},
		{"changed_sites_same_timeout", func(_ *draftState, v *validationEvidence) {
			settings := *v.Settings
			settings.Sites = []WorkspaceSite{{Name: "other", URL: "https://other.example.test/"}}
			v.Settings = &settings
		}},
		{"changed_settings_revision", func(_ *draftState, v *validationEvidence) {
			settings := *v.Settings
			settings.Revision++
			v.Settings = &settings
		}},
		{"failed_validation", func(_ *draftState, v *validationEvidence) { v.Status = "failed" }},
		{"queued_validation", func(_ *draftState, v *validationEvidence) { v.Status = "queued" }},
		{"cancelled_validation", func(_ *draftState, v *validationEvidence) { v.Status = "cancelled" }},
		{"missing_report", func(_ *draftState, v *validationEvidence) { v.ReportReady = false }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d, v := base, proof
			tc.change(&d, &v)
			if err := checkPublication(2, true, d, v); !errors.Is(err, ErrConflict) {
				t.Fatalf("unsafe publication accepted: %v", err)
			}
		})
	}
	if err := checkPublication(1, true, base, proof); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale UI revision accepted: %v", err)
	}
	if err := checkPublication(2, false, base, proof); !errors.Is(err, ErrInvalid) {
		t.Fatalf("publication without user confirmation accepted: %v", err)
	}
}

func TestPublicationReportMustExistOnDisk(t *testing.T) {
	files, err := NewLocalArtifacts(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a, err := files.Save(NewID(), NewID(), "report.html", strings.NewReader("<html>real report</html>"))
	if err != nil {
		t.Fatal(err)
	}
	p := (&Postgres{}).WithRun(files)
	key := sql.NullString{String: a.StorageKey, Valid: true}
	size := sql.NullInt64{Int64: a.Size, Valid: true}
	if !p.ReportReady(key, size) {
		t.Fatal("saved readable report rejected")
	}
	if p.ReportReady(sql.NullString{}, size) || p.ReportReady(key, sql.NullInt64{}) ||
		p.ReportReady(key, sql.NullInt64{Valid: true}) ||
		p.ReportReady(key, sql.NullInt64{Int64: a.Size + 1, Valid: true}) ||
		p.ReportReady(sql.NullString{String: "missing-report", Valid: true}, size) {
		t.Fatal("metadata without a matching non-empty physical report accepted")
	}
}

type draftHTTPStore struct{ Store }

func (draftHTTPStore) SaveDraft(context.Context, string, string, int, string) (Draft, error) {
	return Draft{}, ErrConflict
}

func TestDraftHTTPRejectsStaleAndInvalidRequests(t *testing.T) {
	store := draftHTTPStore{}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler := NewAPI(store, nil, NewEngine(store, log), "test", log).WithAdminAccess(fixtureAdminKey, "").Handler(nil)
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
		r := httptest.NewRequest(tc.method, "/api/tests/"+NewID()+tc.suffix, strings.NewReader(tc.body))
		r.Header.Set("X-Whippet-Admin-Token", fixtureAdminKey)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != tc.status || !strings.Contains(w.Body.String(), `"error"`) {
			t.Fatalf("%s %s: expected %d, got %d %s", tc.method, tc.suffix, tc.status, w.Code, w.Body)
		}
	}
}
