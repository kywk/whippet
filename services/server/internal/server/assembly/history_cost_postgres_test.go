//go:build integration && rf08

package assembly

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
)

const costTestID = "10000000-0000-4000-8000-000000000001"

// Requires a dedicated PostgreSQL with shared_preload_libraries=pg_stat_statements.
// Run alone: TotalAlloc is process-wide. TestMain creates disposable databases.
func TestRF08HistoryCost(t *testing.T) {
	for _, n := range []int{100, 1000, 10000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			p, ctx := workspaceTestDB(t)
			db := p.DB
			// Keep the backend fixed for pg_stat_force_next_flush.
			db.SetMaxOpenConns(1)
			for _, q := range []string{
				"CREATE EXTENSION pg_stat_statements",
				`INSERT INTO runs(script_origin,id,test_id,workspace_id,version_id,script_snapshot,timeout_ms,workspace_settings,status,created_at,attempt_id)
 SELECT 'manual',md5(i::text)::uuid,t.id,t.workspace_id,t.published_version_id,'fixture',60000,w.settings,'succeeded','2026-12-01T00:00:00Z',gen_random_uuid()
 FROM tests t JOIN workspaces w ON w.id=t.workspace_id CROSS JOIN generate_series(1,` + fmt.Sprint(n) + `) i
 WHERE t.id='` + costTestID + `' ORDER BY i`,
				`INSERT INTO run_events(run_id,event_id,attempt_id,kind,message)
 SELECT id,'` + core.ArchiveProgressEventID + `',attempt_id,'log',repeat('p',256) FROM runs WHERE test_id='` + costTestID + `'`,
				"ANALYZE runs", "ANALYZE run_events",
			} {
				if _, err := db.ExecContext(ctx, q); err != nil {
					t.Fatal(err)
				}
			}
			var ids []string
			rows, err := db.QueryContext(ctx, "SELECT id FROM runs WHERE test_id=$1 ORDER BY queue_seq DESC", costTestID)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			for rows.Next() {
				var id string
				if err := rows.Scan(&id); err != nil {
					t.Fatal(err)
				}
				ids = append(ids, id)
			}
			if rows.Err() != nil || len(ids) != n {
				t.Fatalf("fixture: %d runs, %v", len(ids), rows.Err())
			}
			handler := newFixtureAPI(p, nil, nil, "fixture-manager", slog.Default()).WithAdminAccess(fixtureAdminKey, fixtureOrigin).Handler(nil)
			login := httptest.NewRequest(http.MethodPost, fixtureOrigin+"/api/dev-login", strings.NewReader(`{"userId":"dev-qa"}`))
			login.Header.Set("Origin", fixtureOrigin)
			login.Header.Set("X-Whippet-Admin-Token", fixtureAdminKey)
			res := httptest.NewRecorder()
			handler.ServeHTTP(res, login)
			if res.Code != 200 || len(res.Result().Cookies()) != 1 {
				t.Fatal("login", res.Code)
			}
			cookie := res.Result().Cookies()[0]
			for _, mode := range []string{"full", "page", "ids"} {
				t.Run(mode, func(t *testing.T) {
					sample := func() (historyCost, historyCost, error) { return sampleHistory(t, db, handler, cookie, ids, mode) }
					if _, _, err := sample(); err != nil {
						t.Fatal(err)
					}
					for round := 1; round <= 3; round++ {
						var heads, walks []historyCost
						failed, timeouts := 0, 0
						for len(walks) < 30 && failed+timeouts < 3 {
							head, walk, err := sample()
							if err != nil {
								t.Error(err)
								if err == context.DeadlineExceeded {
									timeouts++
								} else {
									failed++
								}
								continue
							}
							heads = append(heads, head)
							walks = append(walks, walk)
						}
						t.Logf("round=%d valid=%d failed=%d timeouts=%d", round, len(walks), failed, timeouts)
						if len(walks) < 30 {
							t.Fatalf("insufficient samples: first=%+v walk=%+v", heads, walks)
						}
						reportHistoryCost(t, "first", heads)
						if mode == "page" || (mode == "ids" && n > 100) {
							reportHistoryCost(t, "walk", walks)
						}
					}
				})
			}
		})
	}
}

func sampleHistory(t *testing.T, db *sql.DB, handler http.Handler, cookie *http.Cookie, ids []string, mode string) (first, total historyCost, err error) {
	n := len(ids)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	before := historyStats(t, db)
	after := ""
	for offset := 0; offset < n; {
		size := n
		path := fixtureOrigin + "/api/tests/" + costTestID + "/runs"
		switch mode {
		case "page":
			size = min(25, n-offset)
			path += "?view=summary&scope=formal&limit=25"
			if after != "" {
				path += "&after=" + after
			}
		case "ids":
			size = min(100, n-offset)
			path += "?view=summary&ids=" + strings.Join(ids[offset:offset+size], ",")
		}
		req := httptest.NewRequest(http.MethodGet, path, nil).WithContext(ctx)
		req.AddCookie(cookie)
		rec := httptest.NewRecorder()
		var mem runtime.MemStats
		runtime.ReadMemStats(&mem)
		startAlloc := mem.TotalAlloc
		start := time.Now()
		handler.ServeHTTP(rec, req)
		total.ms += float64(time.Since(start)) / 1e6
		runtime.ReadMemStats(&mem)
		total.alloc += float64(mem.TotalAlloc - startAlloc)
		total.bytes += float64(rec.Body.Len())
		if ctx.Err() != nil {
			return first, total, ctx.Err()
		}
		if rec.Code != 200 {
			return first, total, fmt.Errorf("HTTP %d", rec.Code)
		}
		after = checkHistoryPage(t, rec, ids[offset:offset+size], mode == "full", mode == "page" && offset+size < n)
		offset += size
		if offset == size || offset == n {
			stats := historyStats(t, db)
			total.sqlMS = stats.sqlMS - before.sqlMS
			total.scanned = stats.scanned - before.scanned
			if total.sqlMS <= 0 || total.scanned < float64(offset) {
				t.Fatalf("missing statistics: %+v", total)
			}
			if offset == size {
				first = total
			}
		}
	}
	return first, total, nil
}

type historyCost struct{ ms, sqlMS, scanned, bytes, alloc float64 }

// Backend execution time excludes probes. Scans count live tuples fetched by
// sequential and index scans on runs and run_events, including cursor lookups.
func historyStats(t *testing.T, db *sql.DB) historyCost {
	t.Helper()
	if _, err := db.Exec("SELECT pg_stat_force_next_flush()"); err != nil {
		t.Fatal(err)
	}
	var s historyCost
	err := db.QueryRow(`SELECT
 (SELECT coalesce(sum(total_exec_time),0) FROM pg_stat_statements
 WHERE dbid=(SELECT oid FROM pg_database WHERE datname=current_database())
 AND query NOT LIKE '%pg_stat_%'),
 sum(seq_tup_read+coalesce(idx_tup_fetch,0)) FROM pg_stat_user_tables WHERE relname IN ('runs','run_events')`).Scan(&s.sqlMS, &s.scanned)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func reportHistoryCost(t *testing.T, label string, samples []historyCost) {
	metric := func(get func(historyCost) float64) string {
		values := make([]float64, len(samples))
		for i, s := range samples {
			values[i] = get(s)
		}
		slices.Sort(values)
		return fmt.Sprintf("%.3f/%.3f", (values[14]+values[15])/2, values[28])
	}
	t.Logf("%s median/p95 handler_ms=%s sql_ms=%s scanned=%s body_B=%s alloc_B=%s", label,
		metric(func(s historyCost) float64 { return s.ms }), metric(func(s historyCost) float64 { return s.sqlMS }), metric(func(s historyCost) float64 { return s.scanned }), metric(func(s historyCost) float64 { return s.bytes }), metric(func(s historyCost) float64 { return s.alloc }))
}

func checkHistoryPage(t *testing.T, rec *httptest.ResponseRecorder, want []string, full, more bool) string {
	t.Helper()
	var page struct {
		Items []struct {
			ID             string
			ProgressEvents []string
		}
		NextAfter *string
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil || len(page.Items) != len(want) {
		t.Fatalf("items=%d want=%d err=%v", len(page.Items), len(want), err)
	}
	for i, item := range page.Items {
		if item.ID != want[i] || (full && (len(item.ProgressEvents) != 1 || len(item.ProgressEvents[0]) != 256)) || (!full && len(item.ProgressEvents) != 0) {
			t.Fatalf("unexpected run or progress at %d", i)
		}
	}

	if more {
		if page.NextAfter == nil || *page.NextAfter != want[len(want)-1] {
			t.Fatal("bad cursor")
		}
		return *page.NextAfter
	} else if page.NextAfter != nil {
		t.Fatal("unexpected cursor")
	}
	return ""
}
