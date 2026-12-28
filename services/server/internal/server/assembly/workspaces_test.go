package assembly

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/server"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func TestWorkspaceWebsiteURLBoundaries(t *testing.T) {
	for _, raw := range []string{"https://example.test/path", "http://127.0.0.1:18080/", "http://[::1]:18080/", "https://測試.example/路徑"} {
		if !workspacedomain.ValidWebsiteURL(raw) {
			t.Fatalf("valid URL rejected: %q", raw)
		}
	}
	for _, raw := range []string{"", "/relative", "https:opaque", "https:///path", "https://user@example.test/", "javascript:alert(1)", "https://example.test/a b", "https://example.test/\n", "https://example.test:99999/", "https://example.test:/", "https://example.test/" + strings.Repeat("a", 2048)} {
		if workspacedomain.ValidWebsiteURL(raw) {
			t.Fatalf("invalid URL accepted: %q", raw)
		}
	}
}

type workspaceHTTPStore struct {
	fixtureWorkspace
	w workspacedomain.Workspace
}

func (s *workspaceHTTPStore) Workspace(_ context.Context, id string) (workspacedomain.Workspace, error) {
	if id != s.w.ID {
		return workspacedomain.Workspace{}, core.ErrNotFound
	}
	return s.w, nil
}

func TestWorkspaceHTTPRejectsLegacyMutation(t *testing.T) {
	store := &workspaceHTTPStore{w: workspacedomain.Workspace{ID: core.NewID(), Name: "Default", WorkspaceSettings: workspacedomain.WorkspaceSettings{Revision: 1, Sites: []workspacedomain.WorkspaceSite{}, TimeoutMS: 60000}}}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler := newFixtureAPI(store, nil, newFixtureEngine(store, log), "test", log).WithAdminAccess(fixtureAdminKey, "").Handler(nil)
	request := func(method, id, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/api/workspaces/"+id, strings.NewReader(body))
		r.Header.Set("X-Whippet-Admin-Token", fixtureAdminKey)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	for _, body := range []string{
		`{"revision":1,"env":{"TOKEN":"sensitive-sentinel"}}`,
		`{"revision":1,"secrets":{"key":"sensitive-sentinel"}}`,
		`{"revision":1,"name":"unsupported"}`, `{"revision":1,"key":"sensitive-sentinel"}`,
		`{"revision":1,"sites":[{"name":"test","url":"https://example.test/","key":"sensitive-sentinel"}]}`,
		`{"revision":1,"sites":null}`, `{"revision":1,"defaultTestUrl":null}`, `{"revision":1,"timeoutMs":null}`,
		`{"revision":1,"timeoutMs":1.5}`, `{"revision":0}`, `{}`, `null`, `{"revision":1} {}`,
		`{"revision":1,"defaultTestUrl":"https://user:sensitive-sentinel@example.test/"}`,
	} {
		w := request("PATCH", store.w.ID, body)
		if w.Code != 405 || w.Header().Get("Allow") != "GET" || !strings.Contains(w.Body.String(), "proposal_required") || strings.Contains(w.Body.String(), "sensitive-sentinel") {
			t.Fatalf("expected safe 405: %d %s", w.Code, w.Body)
		}
	}
	for _, tc := range []struct {
		method, body string
		status       int
	}{
		{"GET", "", 200}, {"PATCH", `{"revision":1}`, 405},
		{"PATCH", `{"revision":1,"timeoutMs":23456}`, 405},
		{"PATCH", `{"revision":1,"timeoutMs":34567}`, 405},
		{"GET", "", 200},
	} {
		w := request(tc.method, store.w.ID, tc.body)
		if w.Code != tc.status {
			t.Fatalf("%s: expected %d, got %d %s", tc.method, tc.status, w.Code, w.Body)
		}
	}
	if store.w.Revision != 1 || store.w.TimeoutMS != 60000 {
		t.Fatalf("legacy PATCH overwrote settings: %+v", store.w)
	}
	if w := request("GET", core.NewID(), ""); w.Code != 404 {
		t.Fatal("unknown Workspace must be 404")
	}
}

func TestWorkspaceDispatchCarriesImmutableAuthorAndRunSnapshot(t *testing.T) {
	settings := &workspacedomain.WorkspaceSettings{Revision: 4, Sites: []workspacedomain.WorkspaceSite{{Name: "固定網站", URL: "http://example.test/"}}, DefaultTestURL: "http://example.test/start", TimeoutMS: 23456}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	engine := newFixtureEngine(newFlowStore(), log)
	for _, kind := range []string{"run", "validation", "author"} {
		peer := &recordPeer{}
		session := attachDispatchTest(t, engine, "manager-test", peer)
		snapshot := &workspacedomain.WorkspaceContext{WorkspaceID: core.NewID(), SettingsRevision: settings.Revision}
		a := rundomain.Assignment{Run: rundomain.Run{ID: core.NewID(), Kind: kind, WorkspaceSettings: settings, WorkspaceContext: snapshot, ScriptOrigin: "ai"}, AttemptID: core.NewID(), Script: "fixed script", TimeoutMS: settings.TimeoutMS}
		if kind == "author" {
			a.TimeoutMS = author.AuthorTimeoutMS
			a.Author = &author.AuthorInput{ConversationID: core.NewID(), BaseRevision: 1, Messages: []core.ChatMessage{{Role: "user", Content: "test"}}}
		}
		if err := engine.SendDispatch(session, server.DispatchFor(a), "dispatch"); err != nil {
			t.Fatal(err)
		}
		var payload struct {
			Kind              string                            `json:"kind"`
			TimeoutMS         int                               `json:"timeoutMs"`
			WorkspaceContext  *workspacedomain.WorkspaceContext `json:"workspaceContext"`
			WorkspaceSettings json.RawMessage                   `json:"workspaceSettings"`
		}
		if err := json.Unmarshal(peer.messages[0].Payload, &payload); err != nil || payload.WorkspaceSettings != nil || !workspacedomain.SameContext(snapshot, payload.WorkspaceContext) || payload.TimeoutMS != a.TimeoutMS {
			t.Fatalf("%s snapshot lost: %+v %v", kind, payload, err)
		}
	}
}
