# 03: 移除 `gateway_mode`、本地 AI 派工與 Workspace 引擎設定（第 3 階段 A）

**What to build:** AI 派工只走 Corgi 單軌。刪除 `legacy`／`draining` 與「沿用原派工來源」分支；撰稿引擎只看 Corgi `harness`，刪除 Workspace `author_engine`。規格依據見 [spec.md](../spec.md) 的決策 2–4。

**Blocked by:** 02

**Status:** todo

- [ ] V1：刪除 `workspaces.gateway_mode`、`author_engine`，以及 Plan 與 Run 上只為區分派工來源存在的欄位（例如 `plans.gateway_execution`）；Gateway 派工表的 `DEFAULT ''` 改成 `NOT NULL` 且不帶預設值。
- [ ] Gateway admission（撰稿、外部接單、驗證）：設定缺少對應目標時一律回 `gateway_unavailable`；刪除 `legacy` 回 nil、`draining` 錯誤、`!gatewaySource` 沿用本地與「只為其他工作啟用」等分支。
- [ ] 刪除 Gateway 模式切換 API、待清計數與相關錯誤碼；`GET/PUT agent-gateway` 回應不再包含 `mode`。
- [ ] 刪除 Manager 以本地 claim 領取 AI 撰稿或驗證工作的路徑，本地 `Claim` 只回傳純 Playwright 工作（正式 Run、retest、inspection、登入驗證）。
- [ ] 引擎：刪除 `author_engine` 設定 API 與 Worker 端依 Workspace 選擇引擎的邏輯；受管撰稿依 Assignment `companyAgent.harness` 選擇 builtin、vercel、pi，未知或缺少時以現行拒絕碼結清。
- [ ] 確認 Worker、Manager 的「本地持有模型金鑰」路徑（`model_key`、`model-key`、`model-probe` 等）是否只服務本地 AI 派工；是則刪除，否則在任務卡記錄保留原因。
- [ ] Web：刪除引擎設定與狀態元件，以及 Gateway 模式顯示。
- [ ] 刪除或改寫對應測試：涵蓋 `legacy`、`draining`、回切與沿用舊來源的測試刪除；新增「未設定 Corgi 回 `gateway_unavailable`」與「本地 claim 不回 AI 工作」的整合測試。

**Owner：** Server 收斂 Agent（03→04→05 由同一位依序執行，避免共用檔案衝突）。**可寫入：** `services/server/`、`services/manager/`、`runtimes/worker/src/author/`、`apps/web/src/` 中的引擎與 Gateway 模式相關檔案、`V1__schema.sql`。

**驗證：** Server 整合測試全綠；Manager、Worker 測試全綠；Web 建置通過；`grep -rn "gateway_mode\|author_engine\|\"legacy\"\|errGatewayDraining"` 在程式碼中零命中。
