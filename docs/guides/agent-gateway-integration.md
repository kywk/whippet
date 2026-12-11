# Corgi 單軌整合

1. 為每個 Whippet Workspace 建立獨立的 Corgi Project，發布對應的 Agent 或 Group，並領取該 Project 的 Key。[Corgi 維運手冊](corgi-operations-runbook.md)
2. 在 Server 設定 `WHIPPET_AGENT_GATEWAY_URL`、受管節點的 ID／Token、Manager ID 與模型 ID 清單。啟用 MCP 外部接單時另設外部節點 ID／Token，以及與已發布 Agent 相符的 `WHIPPET_AGENT_GATEWAY_EXTERNAL_PROVIDER_ID` 和 `WHIPPET_AGENT_GATEWAY_EXTERNAL_MODEL_ID`。受管節點以 `manager/gateway` 報到，外部節點以 `worker/external` 報到並綁定單一 Project。兩者都需宣告 manifest v2 的 `layered_load` 能力，使用資源時回報載入收據。
3. Super Admin 透過 `PUT /api/admin/workspaces/{id}/agent-gateway` 傳入 `corgiWorkspaceId`、`corgiProjectId`、`projectKey` 與各入口的具型別 target。輪替時透過同一路徑更新 Key，再用 GET 核對 `keyVersion` 與健康狀態。[管理 API 欄位及範例](../../contracts/corgi-single-track-v1.md)

## 重跑單軌驗收

在 Whippet checkout 執行，使用 Docker 與測試專用的本機環境。可以用 `CORGI_ROOT` 指定相符的 Corgi 原始碼快照。

```sh
GW_BUILD="$(mktemp -d)"
CORGI_ROOT="${CORGI_ROOT:-../corgi}"
go -C services/server build -o "$GW_BUILD/whippet-server" ./cmd/server
go -C services/manager build -o "$GW_BUILD/whippet-manager" ./cmd/manager
go -C "$CORGI_ROOT" build -o "$GW_BUILD/corgi" ./cmd/gateway
docker build -t whippet-worker:stc-e2e -f runtimes/worker/Dockerfile .
python3 scripts/test/gateway-whippet-smoke.py \
  --server-binary "$GW_BUILD/whippet-server" --manager-binary "$GW_BUILD/whippet-manager" \
  --worker-image whippet-worker:stc-e2e --gateway-binary "$GW_BUILD/corgi" \
  --corgi-root "$CORGI_ROOT" --work-root "$GW_BUILD/smoke" --company-snapshot
```

<a name="2026-12-10-單軌實測結果"></a>

## 2026-12-11 單軌收斂後實測結果

在 macOS 27.2.1 arm64、OrbStack Docker Engine 29.8.2 上驗收。Whippet 以 `a3c97b3` 為基準，Server 與本機種子資料修正為 `9e6af43`。Smoke 啟動本機 Server（Go 1.23.12）、Manager（Go 1.25.0）與 `whippet-worker:stc-e2e`（Playwright 1.64.1），另完成 `whippet-server:stc-e2e` 和 `whippet-manager:stc-e2e` 映像建置。Corgi 用 `7f273b2` 的原始碼快照建置（Go 1.27.5），以合成模型執行 `--company-snapshot`。

Fixture ID 為 `69588ccc1c7f`，使用兩個獨立 Corgi Project `whippet-69588ccc1c7f-a`、`whippet-69588ccc1c7f-b`。Whippet 主 Workspace 為 `905d634c-ffae-4209-8087-0b09941936cc`。Smoke 使用自建 PostgreSQL 16.11 與 Flyway 13.13.0，在 `e2e/smoke-69588ccc1c7f` 保留測試輸出。治理段落僅對自建的 Corgi 測試資料庫關閉 PostgreSQL JIT，避免治理查詢編譯占用請求時限。修正後在同一個 fixture 從失敗段落續跑，最終輸出 `phase=complete`。

| 驗收 | 實測結果 |
| --- | --- |
| R1 Flyway 建庫 | 空庫套用 V1、`validate` 通過，Server `/readyz` 回 200。正式 migration 後有 0 個 Workspace／0 個測試，local seed 後有 1 個 Workspace／2 個測試。另在 PostgreSQL 16.16 的 `stc_w4` 執行 `TestStartupSchemaVersion`，相符時放行，版本 42、無版本、失敗 migration 皆拒絕並核對預期版本 1。 |
| R2 唯一 AI 路徑 | builtin、Vercel、Pi 都透過真實 Corgi 完成撰稿，撰稿後驗證產生報告且未呼叫模型。MCP 互動瀏覽器成功導覽並回收，外部接單完成領取、提交與驗證。跨 Project、跨使用者回 404，跨 Token 操作遭拒。未設定 Corgi 的 Workspace 撰稿回 503 `gateway_unavailable`，該測試的本地 author Run 為 0。 |
| R3 本地 Playwright | 未設定 Corgi 時，正式 Run `57d70744-34f0-40ad-8929-082b0136ad13` 由 Manager 與 Docker Worker 完成，狀態為 `succeeded`，無 Corgi 派工紀錄，`report.html` 可開啟。本次依任務卡指定範圍驗證正式 Run。 |
| R4 治理韌性 | 401 `credential_suspended` 與 403 `project_suspended` 皆暫停送件，恢復後沿用原冪等鍵。429 `rate_limited` 遵守 Corgi 回傳的 10 秒 `Retry-After`。另一 Project 在三種情境都能完成工作。Key 在途輪替至版本 2，既有任務完成，新任務使用新 Key。 |
| R5 刪除清單 | 以 `git grep -iw` 搜尋程式與 schema，`gateway_mode`、`author_engine`、`schema_migrations`、`team_worker`、`supervisor`、`site_ai`、`siteAI` 均為 0。舊引擎設定、AI 資源、團隊 Worker 路徑均回 404，MCP `tools/list` 回 200 且 19 個工具均屬現行介面。保留字詞的理由見[任務卡 10](../requirements/single-track-consolidation/tickets/10-e2e-acceptance.md)。 |
| R6 Web | Node 22.23.2 下 `npm run build` 通過型別檢查與 Vite 7.1.9 正式建置。Chrome 159.0.8154.59 headless 使用 Vite preview 連到 smoke Server。以 Super Admin 登入，逐頁確認 Workspace、成員、全站角色及已連線 Manager 狀態，無引擎設定、AI 資源或團隊入口，並從主 Workspace 開啟正式 Run 的 Playwright 報告。 |
| R7 文件 | 檢查 99 份納入 Git 的 Markdown，共 162 個相對連結，其中 24 個含 Markdown 錨點，失效連結為 0。現行契約為 `whippet-v1`、`corgi-single-track-v1`、`custom-report-v1`，其餘為 `tools/` 與 `testdata/`。無 `devlog`、`handoff`、`research` 目錄。 |
| R8 架構 | Server 的 `go list -deps ./...` 成功列出 219 個套件，無循環。`internal/httpapi` 正式程式碼無直接 SQL。`internal/server` 由啟動組裝、跨領域介面接線及 HTTP／WSS 傳輸轉接構成。 |

| 受管撰稿 | Whippet Run ID | Corgi task ID |
| --- | --- | --- |
| builtin | `1912aa12-9026-4793-90f6-cb8b89820a0a` | `task-n5OMuEkWiPQW6XI5uKXrWUGDuOGW5-JWxqU0942m_gE` |
| Vercel | `0461067e-01c1-4c8b-a5f0-49e94b07bdc8` | `task-NufyduuXCMuAWoPkmdhDExvEx-FDeBn1hoaD7NiI9-U` |
| Pi | `c4fcff9f-f76a-46c8-8852-7b2397ed278b` | `task-5UlkcqeFrKWlWSl_vWaOMVpts-gLNoIjEx3-c2koidU` |

MCP 互動瀏覽器 session 為 `d0940c0b-3561-446d-9ad7-0f54c9bdae27`，互動撰稿 Run 為 `5671e638-9a4e-49a4-b4cb-42bcdd202e80`。外部接單 Run `95c4d20a-b863-4d4f-8ee0-ed0bd30b49f3` 對應 task `task-uSd0I4q1fSgY3C_1Jbdnkd5_rFhaK48MhN5cFk4qjsw`，Corgi 重啟後沿用原 attempt 與租約版本 1，完成後資源池占用為 0。含瀏覽器的外部接單 Run 為 `68ed1787-93a8-4767-9b19-26cd9036ff8a`，驗證 Run 為 `3fc7559a-7bca-426b-bc8a-7c1c3ce5ceee`。

| 治理案例 | Whippet Run ID | Corgi task ID |
| --- | --- | --- |
| 401 後恢復 | `42005bcc-e8da-40c4-a21c-5ed28ac8fd35` | `task-Njfu6FYxN_dClFvGGqgXPYffZOB_h29SNTNjhYyI_bI` |
| 403 後恢復 | `2a72ca7f-8ca5-462e-85a6-b4ccd71f3a53` | `task-x6pQmAJFX3bn6BXptIt6H42htznk7GUtvE2UmbVm7II` |
| 429 後恢復 | `a35abfe8-db32-4c97-96d5-2220100f245e` | `task-ajcwwwwZWgLgpBGQ_Y04LF38spLfWD8XW_CZPvMDo9g` |
