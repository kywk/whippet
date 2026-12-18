package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAdminHealth(t *testing.T) {
	calls := 0
	a := New(Dependencies{}, nil, nil, "", nil).WithAdminAccess("test-token", "")
	a.Health.Probes = map[string]HealthProbe{
		"manager": func(context.Context) HealthObservation { calls++; return HealthObservation{"offline", time.Now()} },
		"site": func(context.Context) HealthObservation {
			return HealthObservation{"ok", time.Now().Add(-91 * time.Second)}
		},
		"vault": func(context.Context) HealthObservation { return HealthObservation{"SECRET", time.Now()} },
	}
	mux := a.Handler(http.NotFoundHandler())
	for _, tc := range []struct {
		method, token string
		status        int
	}{{"GET", "", 401}, {"POST", "test-token", 405}, {"GET", "test-token", 200}, {"GET", "test-token", 200}} {
		r := httptest.NewRequest(tc.method, "/api/admin/health", nil)
		r.Header.Set("X-Whippet-Admin-Token", tc.token)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != tc.status || strings.Contains(w.Body.String(), "SECRET") {
			t.Fatal(w.Code, w.Body.String())
		}
		if w.Code != 200 {
			continue
		}
		var result struct{ Items []healthItem }
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		byName := map[string]healthItem{}
		for _, item := range result.Items {
			byName[item.Component] = item
		}
		if len(byName) != 9 || byName["server"].Status != "healthy" || byName["site"].Reason != "stale" ||
			byName["vault"].Status != "unknown" {
			t.Fatal(result)
		}
	}
	if calls != 1 {
		t.Fatal(calls)
	}
}

func TestAdminHealthDeadlines(t *testing.T) {
	rows := collectHealth(context.Background(), map[string]HealthProbe{
		"db": func(ctx context.Context) HealthObservation {
			<-ctx.Done()
			return HealthObservation{"timeout", time.Now()}
		},
		"server": func(context.Context) HealthObservation { return HealthObservation{"ok", time.Now()} },
	}, 50*time.Millisecond)
	if rows[0].Status != "healthy" || rows[1].Reason != "timeout" {
		t.Fatal(rows)
	}
}

func TestLabHealthStorageProbe(t *testing.T) {
	probes := LabHealthProbes(t.TempDir())
	if probes["storage"](context.Background()).Code != "ok" {
		t.Fatal("storage probe")
	}
	if len(LabHealthProbes("")) != 0 {
		t.Fatal("no report root, no storage probe")
	}
}
