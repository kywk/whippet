package httpapi

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
)

// HealthProbe reads existing evidence only. Zero time means no observation.
type HealthProbe func(context.Context) HealthObservation
type HealthObservation struct {
	Code      string
	CheckedAt time.Time
}

type healthItem struct {
	Component string    `json:"component"`
	Status    string    `json:"status"`
	CheckedAt time.Time `json:"checkedAt"`
	Reason    string    `json:"reasonCode"`
	Action    string    `json:"action"`
	Affected  []string  `json:"affectedCapabilities"`
}

var healthCatalog = []struct {
	name, action string
	capabilities []string
}{
	{"server", "檢查服務程序與 HTTPS 入口", []string{"AI", "Run"}},
	{"db", "確認資料庫連線與權限", []string{"AI", "Run"}},
	{"flyway", "核對基線版本與 checksum", []string{"AI", "Run"}},
	{"storage", "核對報告掛載與可讀性", []string{"Report"}},
	{"vault", "核對保管庫與主金鑰版本", []string{"Secrets"}},
	{"corgi", "檢查受管節點連線", []string{"AI"}},
	{"provider", "檢查 Outbound Provider 連線與授權", []string{"AI"}},
	{"targets", "核對已發布的撰稿與瀏覽器能力", []string{"AI"}},
	{"projectKey", "核對到期時間並安排輪替", []string{"AI"}},
	{"manager", "確認 Manager 連線與指派", []string{"AI", "Run"}},
	{"capacity", "核對可用席位與回收狀態", []string{"AI", "Run"}},
	{"worker", "核對 Worker 映像與啟動紀錄", []string{"AI", "Run"}},
	{"site", "查看 Worker 最近一次測試站連線證據", []string{"Run"}},
}

func classifyHealth(index int, obs HealthObservation, now time.Time) healthItem {
	spec := healthCatalog[index]
	status := map[string]string{"ok": "healthy", "busy": "warning", "expiring": "warning", "offline": "blocked", "expired": "blocked", "unavailable": "blocked", "timeout": "unknown"}[obs.Code]
	if status == "" || obs.CheckedAt.IsZero() || obs.CheckedAt.After(now) {
		status, obs.Code, obs.CheckedAt = "unknown", "no_evidence", now
	} else if now.Sub(obs.CheckedAt) > 90*time.Second {
		status, obs.Code = "unknown", "stale"
	}
	item := healthItem{spec.name, status, obs.CheckedAt, obs.Code, spec.action, spec.capabilities}
	if status == "healthy" {
		item.Action = "無需處理"
		item.Affected = []string{}
	}
	if obs.Code == "busy" {
		item.Action = "席位使用中，等待回收"
	}
	return item
}

func keyHealth(expiry *time.Time, now time.Time) HealthObservation {
	if expiry == nil {
		return HealthObservation{}
	}
	code := "ok"
	if !expiry.After(now) {
		code = "expired"
	} else if expiry.Sub(now) <= 14*24*time.Hour {
		code = "expiring"
	}
	return HealthObservation{code, now}
}

// RegisterAdminHealth binds a fixed Lab scope. No request field selects a tenant.
func (a *API) RegisterAdminHealth(mux *http.ServeMux, workspace, manager string, evidence map[string]HealthProbe) {
	probes := map[string]HealthProbe{
		"server": func(context.Context) HealthObservation { return HealthObservation{"ok", time.Now()} },
	}
	if a.services.Ready != nil {
		probes["db"] = func(ctx context.Context) HealthObservation {
			if a.services.Ready(ctx) != nil {
				return HealthObservation{"unavailable", time.Now()}
			}
			return HealthObservation{"ok", time.Now()}
		}
	}
	if a.services.CorgiRoutes != nil && core.ValidID(workspace) {
		probes["projectKey"] = func(ctx context.Context) HealthObservation {
			route, err := a.services.CorgiRoutes.ReadRoute(ctx, workspace)
			if err != nil {
				return HealthObservation{}
			}
			if !route.KeyConfigured {
				return HealthObservation{"unavailable", time.Now()}
			}
			return keyHealth(route.KeyExpiresAt, time.Now())
		}
	}
	if a.services.Nodes != nil && manager != "" {
		for _, name := range []string{"manager", "capacity"} {
			probes[name] = func(ctx context.Context) HealthObservation {
				resource, err := a.services.Nodes.Resource(ctx, "manager:"+manager)
				if err != nil {
					return HealthObservation{}
				}
				if resource.Connection != "online" {
					return HealthObservation{"offline", time.Now()}
				}
				if name == "capacity" {
					if resource.Capacity.Available == nil {
						return HealthObservation{}
					}
					if *resource.Capacity.Available <= 0 {
						return HealthObservation{"busy", time.Now()}
					}
				}
				return HealthObservation{"ok", time.Now()}
			}
		}
	}
	for name, probe := range evidence {
		probes[name] = probe
	}
	var mu sync.Mutex
	var cached []healthItem
	var refreshed time.Time
	mux.Handle("/api/admin/health", boundedRequest(a.siteAPI(manageExecutionNodes, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "GET required")
			return
		}
		if r.URL.RawQuery != "" {
			writeError(w, 400, "invalid_request", "GET without parameters required")
			return
		}
		mu.Lock()
		if time.Since(refreshed) >= 30*time.Second {
			cached = collectHealth(r.Context(), probes, 3*time.Second)
			refreshed = time.Now()
		}
		items := append([]healthItem(nil), cached...)
		mu.Unlock()
		for i, item := range items {
			if time.Since(item.CheckedAt) > 90*time.Second {
				items[i] = classifyHealth(i, HealthObservation{"ok", item.CheckedAt}, time.Now())
			}
		}
		writeJSON(w, 200, map[string]any{"items": items})
	})))
}

func collectHealth(ctx context.Context, probes map[string]HealthProbe, limit time.Duration) []healthItem {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	type result struct {
		index int
		obs   HealthObservation
	}
	ch := make(chan result, len(healthCatalog))
	items := make([]healthItem, len(healthCatalog))
	pending := 0
	for i, spec := range healthCatalog {
		probe := probes[spec.name]
		if probe == nil {
			items[i] = classifyHealth(i, HealthObservation{}, time.Now())
			continue
		}
		pending++
		go func() { ch <- result{i, probe(ctx)} }()
	}
	for pending > 0 {
		select {
		case value := <-ch:
			items[value.index] = classifyHealth(value.index, value.obs, time.Now())
			pending--
		case <-ctx.Done():
			for i, item := range items {
				if item.Component == "" {
					now := time.Now()
					items[i] = classifyHealth(i, HealthObservation{"timeout", now}, now)
				}
			}
			return items
		}
	}
	return items
}
