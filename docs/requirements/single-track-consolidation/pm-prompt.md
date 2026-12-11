# 單軌收斂與架構重構：結案交接

2026-12-11 結案，已合併至本機 `develop`（`057c2d5`，狀態整理 `4244689`），未 push。[規格與 R1–R8](spec.md) · [任務卡 01–24](tickets/) · [實測結果](../../guides/agent-gateway-integration.md) · [進度表](../../tracking/implementation.md#單軌收斂與架構重構)

## 已完成

| 範圍 | 結果 |
| --- | --- |
| 規格 | 現行契約只剩 `whippet-v1`、`corgi-single-track-v1`、`custom-report-v1`；歷史 devlog、handoff、research 已刪除，由 git 保存。 |
| 派工 | AI 工作（撰稿、外部接單、撰稿後驗證、MCP 互動瀏覽器）只走 Corgi 單軌；未設定 Corgi 時回 `gateway_unavailable`。正式 Run、retest、inspection、登入驗證、custom report 預覽走本地 Manager claim。撰稿引擎由 Corgi `harness` 決定；`authorTarget` 優先，只有 `externalTarget` 時才建立外部接單。 |
| 刪除 | `gateway_mode`、`author_engine`、本地 AI 派工、全站 AI 資源、AI 主管／Worker 團隊、M12 spike、前端 mock 與選用 API、歷史腳本，以及所有相容分支（`scriptOrigin=legacy`、無 ID 的 Live offer、舊提案形狀、舊標籤、`needs_confirmation` 等）。 |
| 資料庫 | Flyway 13.13.0；單一 `V1__schema.sql`；Compose `migrate` 一次性服務；Server 只核對版本；種子資料只在 local profile 載入；整合測試用 template database。 |
| 架構 | Server 依領域拆為 `internal/{core,access,node,workspace,testcase,run,customreport,corgi,browser,author,mcp,plan,httpapi}`；`internal/server` 只剩啟動組裝與 WSS Engine。[模組邊界](../../architecture/design.md#server-模組邊界) |
| 驗證 | 在 Corgi `7f273b2` 快照上，R1–R8 全數通過（fixture `69588ccc1c7f`）；合併前 Server 整合測試（`-race -p 1`）、Worker、Manager、agent-bridge、Web 全綠。 |

## 尚未驗證或已知限制

1. **Compose 全堆疊未實跑**：驗收用 smoke 啟動的是二進位檔與 Worker 映像。`compose.server.yml` 的 `migrate` → Server／Web 依賴，以及 `--profile local` 種子載入，尚未用正式映像跑過一次。
2. **R3 只驗了正式 Run**：retest、inspection、Workspace 登入驗證、custom report 預覽在重構後只有整合測試覆蓋，沒有在真實 Manager／Docker Worker 上跑過；`custom-report-acceptance.py` 與黃金任務集（`scripts/test/golden/`）也未重跑。
3. **Web 只做了 headless 檢查**：沒有人在真實 Chrome 視窗走查主要流程。
4. **Corgi 版本**：`../corgi` 已前進到 `2087427`，但相對 `7f273b2` 只新增文件（智能客服消費端需求），契約未變。Corgi 契約變動時須重跑 smoke。
5. **小技術債**：
   - `go vet -tags=integration` 的 5 則 unkeyed struct literal 警告已修正於 `workspace_login_postgres_test.go`。
   - 8 個 Go 測試檔已依行為更名（例如 `workspace_proposal_isolation_postgres_test.go`、`transport_replay_test.go`）。
   - Manager 與 Worker 未做領域拆分（不在本次範圍）。
6. **環境前提**：整合測試的資料庫帳號需能建立資料庫；Flyway 優先用本機 CLI，否則用 Docker。既有環境須清庫，再以 Flyway 重建，不提供遷移。

## 建議的下一步（依優先序）

| 編號 | 任務 | 完成條件 |
| --- | --- | --- |
| NX-1 | Compose 全堆疊部署驗證 | 乾淨 Docker 環境依 README 建置映像，`migrate` 成功後 Server／Web 啟動；正式 profile 不含種子資料，local profile 含種子資料；Manager 連線後從 Web 執行範例測試並開啟報告。 |
| NX-2 | 本地純 Playwright 路徑實機補驗 | 在真實 Manager 與 Docker Worker 上跑 retest、inspection、登入驗證與 custom report 預覽，並重跑 `custom-report-acceptance.py` 與黃金任務集。 |
| NX-3 | Web 人工走查 | 真實 Chrome 走完：登入 → 全站管理（Workspace、成員、角色、Manager）→ Workspace 設定提案 → 對話撰稿 → 驗證 → 發佈 → 正式 Run 報告 → MCP Token 管理。 |
| NX-4 | 測試 Workspace 試行 | 部署到試行環境（清庫重建），由 Super Admin 設定一個 Workspace 的 Corgi Project、Key 與目標，從正常入口完成撰稿與驗證，記錄 Run ID、task ID 與報告。[維運手冊](../../guides/corgi-operations-runbook.md) |
| NX-5 | 測試技術債 | 修掉 vet 警告；里程碑命名的測試依行為更名，斷言不變。 |

NX-1、NX-2、NX-3、NX-5 可以平行進行；NX-4 依賴 NX-1。

## 給下一位 PM Agent 的 Prompt

```text
你是 Whippet 專案的 PM／總指揮 Agent。使用繁體中文與台灣用語。

先讀：
1. AGENTS.md（唯一主規範，含 worktree、提交、驗證規則）
2. docs/requirements/single-track-consolidation/pm-prompt.md（本交接）
3. docs/tracking/implementation.md 的「單軌收斂與架構重構」與「下一步」
4. 依任務需要再讀 docs/architecture/design.md 的「Server 模組邊界」、contracts/whippet-v1.md、contracts/corgi-single-track-v1.md

現況：
- develop 已完成單軌收斂與 Server 領域拆分，R1–R8 在 Corgi 7f273b2 上通過。
- 規格已定案：AI 派工只走 Corgi 單軌；資料庫只用 Flyway 單一 V1 建立；不需要任何向下相容、資料遷移或回切，既有環境一律清庫重建。不要重新引入相容分支、本地 AI 派工、團隊或全站 AI 資源功能。
- 尚未 push；push 與歷史改寫須使用者明確指示。使用者已授權階段性 commit。

你的工作：依 implementation.md「下一步」推進 NX-1～NX-5。
- 派工：可平行的任務各開 worktree（~/workspace/worktree/whippet/<slug>），用 herdr-core（hc run --bg）啟動 sub-agent，讓 Herdr 可管理；模型依使用者當次指定。
- repo 位於 Dropbox／Maestral 同步範圍：開工前 maestral pause，所有 Git 寫入結束後 maestral resume。
- 每項任務只做必要驗證；每波合併回 feature branch 後做必要整合驗證；全部完成後做完整驗證、更新文件、合併回 develop，並清理 worktree、分支與測試容器。
- 測試 PostgreSQL 用拋棄式容器；整合測試指令：TEST_DATABASE_URL=<url> go -C services/server test -tags=integration -race -count=1 -p 1 ./...（fixture 會自建 template 與隨機測試資料庫）。Manager 測試前須先建置 Worker（cd runtimes/worker && npm run build）。
- 遇到需要使用者決定的規格問題才停下來詢問；其他依規格與合理預設推進，並把決定寫回規格或任務卡。
- 進度只更新 docs/tracking/implementation.md；交付時回報變更、實際驗證結果與剩餘限制。
```
