# RF-08 歷程查詢盤點

保留無參數完整回應。未找到正式 Web 列表使用全量 GET，外部使用者與實際流量未驗。若日後發現全量列表，先比對同一測試的欄位及順序，再逐端切換。需要進度或完整 authorPartial 的用戶繼續使用完整回應。

| GET /api/tests/{id}/runs | 消費端與用途 |
| --- | --- |
| 無參數 | Web api/history.ts 的 listRuns，check-workspace-api.mjs 驗證錯誤回應。run_store.go 依 queue_seq 降冪讀取，含進度和完整 authorPartial |
| view=summary | useTestHistory.ts 讀 formal、editing 分頁及 active 輪詢，每頁 25 筆。使用 ID、狀態、時間、種類、工作階段、版本與報告等摘要欄位。check-test-history.mjs 觀察分頁，check-publish-settle.mjs 和 check-stage-retry.mjs 模擬回應 |
| view=summary&ids=… | useTestHistory.ts 補查關聯 Run 及更新狀態，每批最多 100 筆。history_store.go 同樣依 queue_seq 降冪，不能假設依傳入順序回傳 |

## 重跑方式

從 services/server 執行，TEST_DATABASE_URL 指向可建立資料庫的專用 PostgreSQL 16，啟動參數加上 `-c shared_preload_libraries=pg_stat_statements`。沿用 assembly 的 Flyway 與自動清理。快速試跑將 -run 改成 `'^TestRF08HistoryCost$/^100$'`。

```sh
TEST_DATABASE_URL="${TEST_DATABASE_URL:?}" go test -tags integration,rf08 -count=1 -v -timeout 30m ./internal/server/assembly -run '^TestRF08HistoryCost$'
```

同一測試建立 100、1000、10000 筆同時間成功 Run，每筆一條 256 bytes 進度。每組暖機一次，再取三輪各 30 次。各輪輸出中位數／P95、失敗及逾時。見[實測成本表](../../tracking/handoff/2026-12-20-refactor.md#rf-08-歷程成本)與[測試程式](../../../services/server/internal/server/assembly/history_cost_postgres_test.go)。

| 輸出 | 讀法 |
| --- | --- |
| full | 一次取完，first 即完整走訪 |
| page | formal 首頁 25 筆，walk 沿 nextAfter 走到底 |
| ids | 已知 ID 首批 100 筆，walk 依序分批取完。100 筆時 first 即全程，不含事先取得 ID 的成本 |

handler_ms 加總登入後各次 ServeHTTP 耗時，排除客戶端解碼和統計探針。sql_ms 為該庫 pg_stat_statements 執行時間差，含權限查詢。scanned 為 runs 和 run_events 的循序與索引取列數差，含重複讀取。body_B 為 JSON 大小，alloc_B 為處理期間行程 TotalAlloc 增量，含 Recorder 緩衝區。請單獨執行。這些數據不代表瀏覽器延遲或正式流量。
