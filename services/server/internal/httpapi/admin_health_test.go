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
	mux := http.NewServeMux()
	calls := 0
	a := New(Dependencies{}, nil, nil, "", nil).WithAdminAccess("test-token", "")
	a.RegisterAdminHealth(mux, "", "", map[string]HealthProbe{
		"provider": func(context.Context) HealthObservation { calls++; return HealthObservation{"offline", time.Now()} },
		"site": func(context.Context) HealthObservation {
			return HealthObservation{"ok", time.Now().Add(-91 * time.Second)}
		},
		"vault": func(context.Context) HealthObservation { return HealthObservation{"SECRET", time.Now()} },
	})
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
		if len(byName) != 13 || byName["server"].Status != "healthy" || byName["provider"].Status != "blocked" ||
			strings.Join(byName["provider"].Affected, ",") != "AI" || byName["site"].Reason != "stale" ||
			byName["vault"].Status != "unknown" {
			t.Fatal(result)
		}
	}
	if calls != 1 {
		t.Fatal(calls)
	}
}

func TestAdminHealthDeadlines(t *testing.T) {
	now := time.Now()
	expiry := now.Add(14 * 24 * time.Hour)
	if keyHealth(&expiry, now).Code != "expiring" || keyHealth(&now, now).Code != "expired" {
		t.Fatal("expiry")
	}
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

func TestLabHealthProviderDisconnect(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/v1/admin/providers" || r.Header.Get("Authorization") != "Bearer reader" {
			t.Error("unexpected probe")
			w.WriteHeader(400)
			return
		}
		w.Write([]byte(`{"providers":[{"id":"other","connection_state":"connected"},{"id":"lab","connection_mode":"outbound","connection_state":"disconnected"}]}`))
	}))
	defer s.Close()
	probes := LabHealthProbes(nil, 0, t.TempDir(), s.URL, "reader", "lab", s.Client().Transport)
	if probes["provider"](context.Background()).Code != "offline" || probes["storage"](context.Background()).Code != "ok" {
		t.Fatal("probe result")
	}
}
