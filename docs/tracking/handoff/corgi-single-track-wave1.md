# Corgi 單軌串接 Wave 1 交接紀錄（2026-12-10 16:25 Asia/Taipei）

> 本文保留 Wave 1 結束當時的環境與派工紀錄。後續波次已完成，原測試容器已移除。[結案與試行交接](../../requirements/corgi-single-track/pm-prompt.md)

## 一、Wave 1 結束時的狀態

- **主整合分支**：`feature/corgi-single-track`（基準 `develop @ c4868e4`）
- **已完成並合併至 `feature/corgi-single-track`**：
  - Ticket 01 (`e965627`)：`services/server/internal/agentgateway/` 單軌消費端 Client 與 Outbound Session（WS + Long-Poll 降級），已刪除 `direct_model.go` 與 `direct_model_test.go`。
  - Ticket 02 (`45ea86c`)：`services/server/migrations/060_gateway_single_track.sql`、`services/server/internal/server/gateway_workspace_config.go` 與 `gateway_workspace_config_postgres_test.go`。
  - Ticket 04 (`ab7ddb2`)：`scripts/test/gateway-whippet-smoke.py` 單軌化重寫。
- **尚未開始（接續項目）**：
  - **Wave 2**：Ticket 03（`docs/requirements/corgi-single-track/tickets/03-dispatch-external-browser-resilience.md`）— 將整個 `services/server` 接上 Ticket 01／02 新介面並更新 `gateway_*_postgres_test.go`。
  - **Wave 3**：Ticket 05（`docs/requirements/corgi-single-track/tickets/05-e2e-integration-and-docs.md`）— 完整 Go 整合測試、真實 Corgi 單軌 Smoke 驗收（A1–A6）、文件更新、合併回 `develop` 與清理環境。
- **已清理**：Wave 1 三個 `hc` 終端（`t1k9`/`t1kb`/`t1kc`）、三個 worktree（`~/workspace/worktree/whippet/cst-t01,t02,t04`）與子分支均已移除。工作區僅剩原本即存在的未追蹤檔 `scripts/test/manual/cp-login.py`。

## 二、Wave 1 實際驗證結果

| 驗證項目 | 結果 | 備註 |
| --- | --- | --- |
| `go -C services/server test -race -count=1 ./internal/agentgateway/...` | **通過**（3.716s） | 合併至 `feature/corgi-single-track` 後實測 |
| `TestGatewayWorkspaceConfig\|TestMigration060`（隔離 PostgreSQL 競態測試） | **通過**（5.077s） | 合併前於 `feature/corgi-single-track-t02` 實測 |
| `python3 -m py_compile scripts/test/gateway-whippet-smoke.py` & `--help` | **通過** | 合併至 `feature/corgi-single-track` 後實測 |
| `go -C services/server build ./...`（合併後現況） | **預期失敗（尚未進入 Wave 2）** | `internal/server` 既有的 `gateway_routing.go` / `gateway_dispatch.go` / `gateway_browser.go` / `gateway_callbacks.go` / `gateway_external.go` / `gateway_direct_*.go` 仍呼叫舊 `agentgateway` 介面，待 Ticket 03 一次完成遷移後恢復綠燈 |

## 三、Ticket 01／02 交付的關鍵公開介面（供 Ticket 03 直接接線）

### `internal/agentgateway`（Ticket 01）
- Consumer：`Client.Targets(ctx, user)`、`Submission{Target, Input, IdempotencyKey}`、`Client.Lookup(ctx, user, id)`（回 `TaskLookup{Task, Dispatch}`）、`Client.Cancel(ctx, user, id)`（回平鋪 `Task`）、`Client.Result(ctx, user, id)`、`Client.AcquireResource(ctx, user, node, key)`。
- 治理錯誤：`APIError.RetryAfter`、`IsCredentialSuspended()`、`IsProjectSuspended()`、`IsRateLimited()`、`IsAuthFailure()`。
- Outbound Session：`Node.Register(...)` 宣告能力與 `ready_model_ids`；`Node.StartSession(...)` 開啟常駐連線，透過 `UpdateHeartbeat`、`Events`、`Wait`、`Close` 管理生命週期（`session_superseded` 終止舊 Session，`session_expired` 重開並帶入原租約）。

### `internal/server/gateway_workspace_config.go`（Ticket 02）
- `Postgres.GatewayWorkspaceConfig`
- `Postgres.SaveGatewayWorkspaceConfig`（支援只帶 `ProjectKey` 熱輪替遞增 `key_version`）
- `Postgres.RecordGatewayWorkspaceHealth`
- `NewGatewayWorkspaceClientCache`、`GatewayWorkspaceClientCache.Client`

## 四、重要技術注意事項（務必在 Ticket 03 與 Ticket 05 核對）

1. **Corgi `7f273b2` 節點報到與資源政策收據細節（來自 Ticket 04 回報）**：
   - Corgi `7f273b2` 在帶資源政策的場景下，要求節點在報到時宣告資源 manifest v2（`layered_load`）並在執行時回報資源載入收據（`/agent-resources/loaded`）。
   - Corgi `7f273b2` 的外部節點（`external` 路由）須以 `kind: "worker"`、`model_route: "external"` 報到，且管理端配置上對外部節點可能有限制（如單一 Project 或 `worker_pools` 宣告）。
   - **行動**：Ticket 03 開工前應先核對 `../corgi/internal/gateway/nodes.go` 與 `scripts/test/gateway-whippet-smoke.py` 中對兩個節點的設定方式，確認 `whippet-managed` 與 `whippet-external` 報到參數（`Register` 與 `StartSession`）能與真實 Corgi `7f273b2` 順利對接；若發現 `agentgateway` 需補一個小欄位（例如 `Register` 的 `agent_resource_capabilities` 或 `kind`/`model_route`），可由 Ticket 03 或小幅補丁同步補齊。
2. **隔離測試資料庫容器已就緒**：
   - 容器名稱：`whippet-cst-testdb`（`postgres:16.11-alpine`，Port `127.0.0.1:55433`）
   - 連線字串：`TEST_DATABASE_URL="postgres://whippet:whippet@127.0.0.1:55433/whippet_test?sslmode=disable"`
   - 若容器已停止，執行 `docker start whippet-cst-testdb` 即可恢復；Ticket 05 收尾時記得 `docker rm -f whippet-cst-testdb`。
3. **Sub-agent 派工規則**：
   - 開發 sub-agent 一律使用 `herdr-core` (`hc run --bg`) 納管 `codex --no-daemon -m gpt-6.2-sol -c 'model_reasoning_effort="max"'`，於 `~/workspace/worktree/whippet/<name>` 獨立 worktree 執行。
   - 不要觸碰未追蹤檔案 `scripts/test/manual/cp-login.py`。
