package assembly

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/core"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

type m11GateStore struct{ fixtureWorkspace }

func (m11GateStore) Workspaces(context.Context) ([]workspacedomain.Workspace, error) {
	return []workspacedomain.Workspace{}, nil
}

func (m11GateStore) PlatformUser(_ context.Context, id string) (core.PlatformUser, error) {
	switch id {
	case access.DevelopmentAdmin:
		return access.PresentUser(id, "Super Admin", core.SuperAdmin), nil
	case access.DevelopmentQA:
		return access.PresentUser(id, "QA User", core.NoSiteRole), nil
	default:
		return core.PlatformUser{}, core.ErrNotFound
	}
}

func TestM11AdminGateKeepsManagerAndHealthSeparate(t *testing.T) {
	admin := core.NewID()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	managerToken := core.NewID()
	api := newFixtureAPI(m11GateStore{}, nil, nil, managerToken, log).WithAdminAccess(admin, "https://whippet.example")
	handler := api.Handler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	request := func(path, method, adminHeader, bearer string) int {
		t.Helper()
		r := httptest.NewRequest(method, "https://whippet.example"+path, nil)
		if adminHeader != "" {
			r.Header.Set("X-Whippet-Admin-Token", adminHeader)
		}
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w.Code
	}
	if got := request("/healthz", "GET", "", ""); got != http.StatusOK {
		t.Fatalf("health with enabled gate: %d", got)
	}
	if got := request("/api/dev-login", "POST", "", ""); got != http.StatusUnauthorized {
		t.Fatalf("public UI path without admin key: %d", got)
	}
	if got := request("/api/dev-login", "POST", core.NewID(), ""); got != http.StatusUnauthorized {
		t.Fatalf("wrong admin key: %d", got)
	}
	if got := request("/api/dev-login", "POST", admin, ""); got != http.StatusOK {
		t.Fatalf("admin key: %d", got)
	}
	if got := request("/api/dev-login", "POST", admin, "agent-token"); got != http.StatusForbidden {
		t.Fatalf("bearer reached UI despite admin key: %d", got)
	}
	if got := request("/api/manager/connect", "GET", "", managerToken); got != http.StatusNoContent {
		t.Fatalf("manager path needs only manager bearer: %d", got)
	}
}

func TestM11MCPAndTokenManagementDisabledWithoutAdminKey(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler := newFixtureAPI(nil, nil, nil, core.NewID(), log).Handler(nil)
	for _, path := range []string{"/mcp", "/api/workspaces/" + core.NewID() + "/agent-tokens"} {
		r := httptest.NewRequest(http.MethodPost, "https://whippet.example"+path, nil)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		want := http.StatusUnauthorized
		if path == "/mcp" {
			want = http.StatusServiceUnavailable
		}
		if w.Code != want {
			t.Errorf("%s without admin key: %d", path, w.Code)
		}
	}
}

func TestM11AdminCookieSupportsNativeGETAndLogout(t *testing.T) {
	admin := core.NewID()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler := newFixtureAPI(m11GateStore{}, nil, nil, core.NewID(), log).WithAdminAccess(admin, "https://whippet.example").Handler(nil)
	call := func(method, path, origin, adminHeader string, cookie *http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "https://whippet.example"+path, nil)
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if adminHeader != "" {
			r.Header.Set("X-Whippet-Admin-Token", adminHeader)
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	login := call("POST", "/api/dev-login", "https://whippet.example", admin, nil)
	if login.Code != http.StatusOK || len(login.Result().Cookies()) != 1 {
		t.Fatalf("admin login did not issue cookie: %d", login.Code)
	}
	cookie := login.Result().Cookies()[0]
	if cookie.Value == "" || cookie.HttpOnly != true || cookie.SameSite != http.SameSiteStrictMode || cookie.Path != "/api" || cookie.MaxAge < 1 || cookie.MaxAge > 8*60*60 || !cookie.Secure {
		t.Fatal("admin cookie attributes invalid")
	}
	if got := call("GET", "/api/workspaces", "", "", cookie).Code; got != http.StatusOK {
		t.Fatalf("native cookie GET: %d", got)
	}
	if got := call("GET", "/api/workspaces", "https://evil.example", "", cookie).Code; got != http.StatusForbidden {
		t.Fatalf("cross-origin cookie GET: %d", got)
	}
	if got := call("POST", "/api/workspaces", "", "", cookie).Code; got != http.StatusForbidden {
		t.Fatalf("cookie write without Origin: %d", got)
	}
	if got := call("POST", "/api/dev-login", "https://whippet.example", "", cookie).Code; got != http.StatusUnauthorized {
		t.Fatalf("cookie renewed login: %d", got)
	}
	logout := call("POST", "/api/dev-logout", "https://whippet.example", "", cookie)
	if logout.Code != http.StatusNoContent || len(logout.Result().Cookies()) == 0 || logout.Result().Cookies()[0].MaxAge >= 0 {
		t.Fatalf("logout did not clear cookie: %d", logout.Code)
	}
	if got := call("POST", "/api/dev-logout", "https://whippet.example", "", cookie).Code; got != http.StatusNoContent {
		t.Fatalf("replayed logout: %d", got)
	}
	if got := call("GET", "/api/workspaces", "", "", cookie).Code; got != http.StatusUnauthorized {
		t.Fatalf("revoked cookie GET: %d", got)
	}
}
