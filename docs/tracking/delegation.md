# Agent 分工與派工計畫

依任務編號查詢負責角色與寫入範圍。各任務進度與驗收結果統一記錄於 [實作計畫](implementation.md)。

## 單軌收斂與架構重構

進度見[實作計畫](implementation.md#單軌收斂與架構重構)，任務內容見[任務卡](../requirements/single-track-consolidation/tickets/)。同一時間每個檔案只有一位 owner。

| 負責角色 | 任務與寫入範圍 | 交接成果與最小驗證 |
| --- | --- | --- |
| 總指揮／整合 | STC-0、STC-1、STC-8、STC-10；`AGENTS.md`、`.agent-rules/`、`contracts/`、`docs/` | 單一現行規格與契約、領域拆分草案、R1–R8 驗收證據。最小驗證：連結檢查、使用者確認草案、真實 Corgi smoke。 |
| Server 資料 Agent | STC-2；`services/server/db/`、遷移與建庫測試輔助、`cmd/server/`、`deploy/compose.server*.yml`、`deploy/db/`、`scripts/db/` | Flyway baseline、版本核對、template database 測試輔助。最小驗證：空庫 `migrate` 與 `validate`、版本核對三情境、整合測試（`-race`）全綠。 |
| Server 收斂 Agent | STC-3→STC-4→STC-5 依序；`services/server/`、`services/manager/`、`runtimes/worker/src/author/`（引擎選擇）、`apps/web/src/` 中被刪功能的檔案、`skills/`、`contracts/tools/`、`V1__schema.sql` | 單一 AI 路徑、執行節點模組、刪除全站 AI 與團隊。最小驗證：各模組測試全綠、Web 建置、刪除清單搜尋零命中。 |
| Web Agent | STC-6；`apps/web/` | 必填 API、刪除 mock。最小驗證：`tsc`、建置、Chrome 主流程。 |
| 工具與 Worker Agent | STC-7；`scripts/`（`db/` 除外）、`deploy/`（Compose 檔除外）、`runtimes/worker/`（引擎選擇除外） | 刪除歷史腳本與 spike、smoke 改寫、測試更名。最小驗證：Worker `npm test`、smoke `py_compile` 與 `--help`。 |
| 領域重構 Agent（STC-8 確認後指派） | STC-9；依草案逐領域分派 | 行為不變的子套件拆分。最小驗證：每次提交整合測試全綠、無循環相依。 |

### 波次

1. STC-1 → STC-2（依序）。
2. STC-3 → STC-4 → STC-5 → STC-6（依序）；STC-7 在 STC-2 合併後與 STC-3 並行。
3. STC-8 草案 → 使用者確認 → STC-9。
4. STC-10。

### 任務卡範本

```text
目標：完成 STC-N（任務卡標題）。
Owner：<角色>；可修改：<寫入範圍，取自上表>。
讀取：AGENTS.md、docs/requirements/single-track-consolidation/spec.md、對應 tickets/NN-*.md。
依賴：<前置 STC>；以 refactor/single-track 最新提交為基準。
交付：任務卡所列勾選項目。
最小驗證：任務卡「驗證」段落。
邊界：不修改寫入範圍外的檔案；需要動到共用介面或 V1 schema 時，先回報總指揮。
回報：修改檔案、介面與 schema 差異、實際測試結果、未決刪除項目與剩餘風險。
```

## Corgi 單軌串接與消費端治理

以下保留開發期間的分工。三個波次均已完成，結案結果見[實作計畫](implementation.md#corgi-單軌串接與消費端治理)，部署試行見 [PM 交接](../requirements/corgi-single-track/pm-prompt.md)。

| 負責角色 | 任務與寫入範圍 | 交接成果與最小驗證 |
| --- | --- | --- |
| 總指揮／整合 | CST-0、CST-5；`contracts/`、`docs/`、`scripts/test/gateway-whippet-smoke.py`（驗收整合） | 維護契約單一來源、收齊 A1–A6 真實 Corgi 單軌驗收證據、同步更新部署指引與交接文件。 |
| Gateway 傳輸 Agent | CST-1；`services/server/internal/agentgateway/` | 交付單軌消費端 Client（`/v1/targets`、`target`、`{task, dispatch?}`、資源租約、錯誤碼／`Retry-After`）與 Outbound Session Client（WS + Long-Poll 退化），移除 `direct_model.go`。最小驗證：`go test -race -count=1 ./internal/agentgateway/...` 涵蓋 WS／Long-Poll／錯誤碼。 |
| Server 路由與資料 Agent | CST-2；`services/server/migrations/060_*.sql`、`services/server/internal/server/gateway_routing.go`、`services/server/cmd/server/`、刪除 `gateway_direct_*.go` | 交付 Migration 060（含排空守門）、`SecretVault` 加密 Project Key 存讀與快取、新版管理 API（含熱輪替與在途鎖定）。最小驗證：隔離 PostgreSQL 驗證遷移守門、加密存讀、熱輪替與拒絕例。 |
| Server 調度與韌性 Agent | CST-3、CST-4；`services/server/internal/server/gateway_dispatch.go`、`gateway_external.go`、`gateway_browser.go`、`gateway_callbacks.go`、`gateway_author_snapshot.go`、`gateway_*_postgres_test.go`、`scripts/test/gateway-whippet-smoke.py` | 交付逐 Workspace Client 調度、Group 成員對帳與重綁、治理錯誤退避、外部接單 Outbound Session 續租與更新後的測試／Smoke 腳本。最小驗證：`go test -tags=integration -race -count=1 ./internal/server -run 'TestGateway'` 與單軌 Smoke 通過。 |

### 開發期間使用的任務卡

```text
目標：完成 CST-1（Corgi 單軌消費端與 Outbound Session 傳輸層）。
Owner：Gateway 傳輸 Agent；可修改：services/server/internal/agentgateway/。
讀取：AGENTS.md、docs/requirements/corgi-single-track/spec.md、contracts/corgi-single-track-v1.md、../corgi/contracts/node-sessions-v1.md。
依賴：以 httptest 模擬 Corgi HTTP v1 與 Outbound Session（WS + Long-Poll）。
交付：更新 client.go、resources.go、node.go，移除 direct_model.go 與 direct_model_test.go。
最小驗證：go test -race -count=1 ./internal/agentgateway/... 全數通過。
邊界：不修改 internal/server/；需要調整介面形狀時先回報總指揮更新契約。
回報：修改檔案、公開介面變更、實際測試結果、剩餘風險。
```

```text
目標：完成 CST-2（Migration 060 與多租戶加密路由管理 API）。
Owner：Server 路由與資料 Agent；可修改：services/server/migrations/、services/server/internal/server/gateway_routing.go、services/server/cmd/server/、gateway_direct_*.go。
讀取：AGENTS.md、docs/requirements/corgi-single-track/spec.md、contracts/corgi-single-track-v1.md、services/server/internal/server/secret_vault.go。
依賴：CST-0 契約；CST-1 尚未合併前可先對齊新 Client 介面簽章。
交付：060_gateway_single_track.sql、SecretVault 加密存讀與快取、新版 GET/PUT agent-gateway 管理 API 與熱輪替防呆、移除 node_direct 與全域 Project 環境變數。
最小驗證：隔離 PostgreSQL 驗證 060 排空守門、Key 加密與熱輪替、在途修改範圍 409。
邊界：不修改 gateway_dispatch.go / gateway_external.go / gateway_browser.go（交由 CST-3）。
回報：修改檔案、API 與 Schema 差異、實際測試結果、阻塞項目。
```

## 現行能力摘要

Whippet 管理 Workspace、成員、測試帳號與受管 Manager。測試與 Module 經草稿驗證及人工發佈後可執行並查看報告。Corgi 負責 AI 目標、模型與配額；Whippet 負責 MCP 授權、腳本驗證與執行資源回收。
