# MVP 實作計畫

需求與技術邊界見 [MVP 規格](../requirements/mvp.md) 與 [架構設計](../architecture/design.md)。

## 單軌收斂與架構重構

[規格與驗收 R1–R8](../requirements/single-track-consolidation/spec.md) · [任務卡](../requirements/single-track-consolidation/tickets/) · [分工](delegation.md#單軌收斂與架構重構) · [開工交接](../requirements/single-track-consolidation/pm-prompt.md)。分支 `refactor/single-track`，worktree `~/workspace/worktree/whippet/refactor-single-track`。本表為唯一進度來源，開工時登記實際承接者。

| 任務 | 狀態 | 依賴 | 交付與完成條件 |
| --- | --- | --- | --- |
| STC-0 規格、計畫、分工與基準 | 完成（2026-12-11，總指揮，`21550c1`） | — | 規格、任務卡 01–10、開工交接。基準：Server 整合測試（`-race -p 1`）全綠 224s；Web 建置通過；Manager／Worker 需先建置 Worker 才可測。 |
| STC-1 文件與契約收斂（Ticket 01） | 完成（2026-12-11，Herdr Codex GPT-6.2-Astra low `stc-01`，`54cccfa`；整合補連結 `ac88f8d`） | STC-0 | 合併為單一 `contracts/whippet-v1.md`，刪除相容條文與歷史文件，更新索引；連結檢查零錯誤。 |
| STC-2 Flyway baseline（Ticket 02） | 完成（2026-12-11，Herdr Codex GPT-6.2-Astra low `stc-02`，`88208fe`）。Flyway 13.13.0；整合測試 235s → 117s | STC-1 | `V1__schema.sql`、`migrate` 一次性服務、Server 版本核對、template database 測試輔助；整合測試全綠。 |
| STC-3 單一 AI 路徑與引擎（Ticket 03） | 完成（Herdr Codex GPT-6.2-Astra low `stc-03` `e08f858`，整合 `f42bd53`）；撰稿路由 authorTarget 優先，custom report 預覽列為本地純 Playwright | STC-2 | 刪除 `gateway_mode`、本地 AI 派工、`author_engine`；未設定 Corgi 回 `gateway_unavailable`。 |
| STC-4 刪除全站 AI 資源、抽出執行節點（Ticket 04） | 完成（`stc-04` `c8543f4`，與 STC-5 衝突整合 `5291bc9`，殘留清理 `291853d`） | STC-3 | 只留受管 Manager 登錄、容量與指派；Web 全站管理收斂。 |
| STC-5 刪除 AI 主管團隊（Ticket 05） | 完成（`stc-05` `11e2ed2`，殘留清理 `291853d`） | STC-4 | Server、Manager、Web、Skill、工具註冊表中的團隊功能全數刪除。 |
| STC-6 前端 API 收斂（Ticket 06） | 完成（2026-12-11，Herdr Codex GPT-6.2-Astra low `stc-06`，`279e40b`；Chrome 主流程留待 STC-10） | STC-5 | `WhippetApi` 全部必填，刪除 mock；Chrome 主流程通過。 |
| STC-7 腳本、部署與 Worker 清理（Ticket 07） | 完成（2026-12-11，Herdr Codex GPT-6.2-Astra low `stc-07`，`3fb9267`；其餘里程碑腳本於整合時刪除 `ac88f8d`） | STC-2（與 STC-3 並行） | 刪除里程碑腳本與 spike；smoke 改寫為新規格。 |
| STC-11 相容殘留清除（Ticket 11） | 完成（`stc-11a` `f33ce11`、`stc-11b` `24ad80a`、`stc-11c` `59d6d1f`） | STC-3–7 | `scriptOrigin` 只剩 ai/manual、Live offer 必帶 ID、刪除舊提案形狀與舊標籤等相容分支。 |
| STC-8 領域拆分草案（Ticket 08） | 完成（`b49d81d`，補充 `10afa3b`；使用者 2026-12-11 確認） | STC-3–7 | 草案見 `docs/architecture/server-modules-draft.md`。 |
| STC-9 依領域拆分 Server（Ticket 09 → 12–24） | 完成（2026-12-11，Herdr Codex GPT-6.2-Sol ultra；最後合併 `a3c97b3`） | STC-8 | 13 個子任務依 A–G 波次完成；13/14、21/17 衝突由獨立整合分支解決，16/19 衝突由總指揮處理。 |
| STC-10 端到端驗收與合併（Ticket 10） | 完成（2026-12-11，Herdr Codex GPT-6.2-Sol ultra `stc-10` `5d80384`；總指揮最終修正與合併） | STC-9 | Corgi `7f273b2` 快照上 R1–R8 全數通過（fixture `69588ccc1c7f`，[實測結果](../guides/agent-gateway-integration.md)）。驗收中修正撰稿引擎讀取 Corgi v2 harness、Manager 清單排序與本機種子；最終刪除 `needs_confirmation` 舊生命週期。已合併至本機 `develop`，未 push。 |

第 1 波整合（`b0a3640`）：Server 建置與 vet、Worker、Web 通過；Server 整合測試只有 8 個團隊測試因 `contracts/testdata/agent-team.json` 已刪除而失敗，Manager 的 v16 團隊 fixture 測試同因，兩者都由 STC-5 刪除；agent-bridge 測試仍引用已刪除的 Worker spike fixture，交 STC-5 修正。

第 3 波整合（`292a979`）：Server build／vet、整合測試（`-race -p 1`，84s）、Worker、Manager、agent-bridge、Web 建置全數通過。

第 3 階段收尾（`9d5f121` 後）：STC-11 合併後 Server build／vet、整合測試（`-race -p 1`，79s）、Worker、Manager、agent-bridge、Web 全數通過。STC-8 草案補上第 3 階段後新增檔案的歸屬，之後經使用者確認。

第 4 階段整合（`a3c97b3`）：Server build／vet、整合測試（`-race -p 1`，90s）、Worker、Manager、agent-bridge、Web 全數通過。

最終整合（合併前）：Server build／vet、整合測試（`-race -p 1`）、Worker、Manager、agent-bridge、Web 全數通過。單軌收斂與架構重構結案。

## 下一步

[第 1 波交接與下一位 PM 的 Prompt](../requirements/next-steps/pm-prompt.md)（前一輪：[單軌收斂結案交接](../requirements/single-track-consolidation/pm-prompt.md)）。開工時在本表登記承接者。第 1 波（2026-12-11）整合分支 `ops/next-steps` 已合併至 `develop`（`ca0cf30`）並刪除。

| 任務 | 狀態 | 依賴 | 完成條件 |
| --- | --- | --- | --- |
| NX-1 Compose 全堆疊部署驗證 | 完成（2026-12-11，Herdr Codex GPT-6.2-Sol ultra `nx1-compose`，`869f549`／`accfe07`／`ed17e3a`，整合 `d6f07b2`） | — | 從原始碼 `--no-cache` 建置四張映像；`migrate` 成功後 Server／Web 才啟動；正式 profile 種子 0 筆、local 有種子（SQL 核對）；Server 拒絕 Flyway 版本 999／NULL；種子失敗會擋住 Server／Web。Web 同源 API 跑成功與斷言失敗各一筆正式 Run（`b9117d16`、`6a0b2194`），報告 HTTP 200。修正：local 嚴格等待 `seed-local`、專案名與映像標籤去里程碑化（`whippet`／`:local`）、刪 `VITE_USE_MOCK` 與舊 AI Compose、未設定 Corgi 時先回 `gateway_unavailable` 再呼叫意圖分類。 |
| NX-2 本地純 Playwright 路徑實機補驗 | 完成（2026-12-11，Herdr Codex GPT-6.2-Sol ultra `nx2-playwright`，`88bf70b`／`7d94be7`，整合 `3cbd088`） | — | 真實 Manager＋Docker Worker：retest `1d656b21`、inspection `e59f62f1`（失敗例 `d030047e`）、登入驗證 `aa423a32`（未確認範圍回 409）、custom report 預覽 `48e8d740`，含冪等、重排與重拍。黃金任務定義 14/14、離線回放 43/43；live 請求改帶 QA session。`custom-report-acceptance.py`（0/11/1）與黃金 live 題 G01–G14 都需要 Corgi 與真實模型，移到 NX-4。[實測](../guides/agent-gateway-integration.md) |
| NX-3 Web 人工走查 | 受阻（2026-12-11：Chrome 擴充功能未連線；使用者決定先收尾） | NX-1 | 真實 Chrome 走完登入、全站管理、設定提案、撰稿、驗證、發佈、正式 Run 報告、MCP Token。依 README 啟動 local 堆疊（`http://localhost:18080`）。 |
| NX-4 測試 Workspace 試行 | 受阻（2026-12-11：本機沒有真實模型供應商 Key；正式 Key 須由使用者在 Corgi 管理台輸入；使用者決定先收尾） | NX-1 | 使用者指定本機 Compose 清庫重建，接本機 `../corgi`（`b7d7d9b`，相對 `7f273b2` 只改文件）。設定 Corgi Project、Key 與目標，從正常入口完成撰稿與驗證並記錄 ID；一併重跑 `custom-report-acceptance.py` 與黃金 live 題。 |
| NX-5 測試技術債 | 完成（2026-12-11，Herdr Codex GPT-6.2-Astra low `nx5-test-debt`，`1245929`／`6579d09`，整合 `8c6d894`；總指揮 `3a4c5b4`） | — | `go vet`（含 integration）零警告；8 個里程碑檔與 Worker 範例依行為更名，斷言不變。Manager `-race` 下 14 MiB 回應超過 2 秒等待，等待上限放寬到 10 秒（只偵測卡住）。殘留：Manager 仍有 `TestM10*`／`TestM106*`／`TestM109*` 等函式名，以及 `m12*` build tag。`1245929` 尾註誤寫為 `GPT-6`，未改寫歷史。 |
| NX-4 Lab 試行 | 完成（2026-12-12，Codex 總指揮） | NX-1 | Lab 共用 PostgreSQL 的 Whippet 專用庫重建為 Flyway V1，起始 Workspace／Test／Run 各 0 筆。Corgi `cad6d7e` 已發布撰稿及驗證 Agent，訪客網站提案重試後套用為 revision 2。QA 新建 Use Case 遇到空標籤造成列表錯誤，`4aeb857` 已修正，隔離 PostgreSQL 的建立與列表 HTTP 回歸通過。首次驗證遇到 Corgi 租約逾時取消，針對 Lab 的 app_corgi 角色及同名資料庫停用 JIT。QA 從 Web 重新新增「柳橙氣泡飲加購與金額驗證」並以中文描述需求，AI 規劃、撰稿、模組與整體驗證、摘要共 5 筆 Corgi 任務皆成功。撰稿 Run `69c2bf0d-3f47-4718-9f67-0baea1605439` 對應 `task-qNHowDBJoRbibaYrsCbSRY0RDLqM71daL8BvO-dIRws`。整批確認發佈 revision 2，驗證 `3235054b-de5c-4674-9957-cbc08a281ad7`、正式 Run `b94af285-c90d-4fad-bf72-1fb6e2a3a4b5` 報告 HTTP 200，Chromium 1 通過、0 失敗。此案例不涵蓋黃金題及客製報告。 |

第 1 波整合（`3cbd088`）：Server build、`go vet`（含 integration）零警告、整合測試（`-race -p 1`）全綠；Manager `-race` 全綠；Worker、agent-bridge（13/13）、Web 建置通過；黃金任務離線回放 43/43。合併回 `develop` 後清理 worktree、分支與 NX 測試容器／映像。

## Corgi 單軌串接與消費端治理

[需求與驗收 A1–A6](../requirements/corgi-single-track/spec.md) · [契約介面 v1](../../contracts/corgi-single-track-v1.md) · [分工任務](delegation.md#corgi-單軌串接與消費端治理) · [維運作業手冊](../guides/corgi-operations-runbook.md) · 給 Corgi 的消費端建議。本表為唯一進度來源，開工時登記實際承接者。

| 任務 | 狀態 | 依賴 | 交付與完成條件 |
| --- | --- | --- | --- |
| CST-0 規格、契約與維運手冊 | 完成（2026-12-10，總指揮，`c4868e4`） | Corgi `develop @ 7f273b2` | 完成單軌串接規格（A1–A6）、`corgi-single-track-v1.md`（Migration 060、管理 API、錯誤退避矩陣）、維運手冊與給 Corgi 的消費端調整建議。 |
| CST-1 消費端與 Outbound Session 傳輸層（Ticket 01） | 完成（2026-12-10，Herdr `cst-t01` GPT-6.2-Sol max，`e965627`） | CST-0 | 完成單軌 `agentgateway`（`/v1/targets`、具型別 `target`、`{task, dispatch?}`、`Result`、資源租約移除 `workspace_id`、`Retry-After` 與治理判斷）、刪除 `direct_model*`、重構 Outbound Session（WS `/stream` + Long-Poll `/poll`、心跳、`wake`、`session_superseded`/`session_expired`）。合併後 `go -C services/server test -race -count=1 ./internal/agentgateway/...` 通過（3.716s）。 |
| CST-2 Migration 060 與多租戶加密持久層（Ticket 02） | 持久層完成（2026-12-10，Herdr `cst-t02` GPT-6.2-Sol max，`45ea86c`）；管理 API 接線併入 CST-3 | CST-0 | 完成 `060_gateway_single_track.sql`（排空守門、`workspace_gateway_configs` 與派工／租約增量）、`gateway_workspace_config.go`（`SecretVault` 加密存讀、`key_version` 快取與熱輪替、健康狀態寫回）與 `gateway_workspace_config_postgres_test.go`。合併前隔離 PostgreSQL 競態測試（5.077s）與 `go build ./...` 通過。 |
| CST-3 Server 路由、調度、外部接單、瀏覽器租約與韌性整合（Ticket 03） | 完成（2026-12-10，Codex `cst-t03`） | CST-1、CST-2 | 逐 Workspace 加密 Key 與熱輪替、Group 成員對帳及 `not_sent` 重綁、Outbound Session 與資源收據、治理退避已接線，移除直連模型。隔離 PostgreSQL `55433` 定向競態測試、Server `go build ./...`／`go vet ./...`、Corgi `7f273b2` 完整與外部重啟 smoke 通過。Playwright 斷言失敗保留報告。全套整合的 `TestTeamRoutingUpgradePostgres` 在 Wave 1 前基準 `c4868e4` 同樣失敗。 |
| CST-4 單軌 Smoke 腳本更新（Ticket 04） | 腳本完成（2026-12-10，Herdr `cst-t04` GPT-6.2-Sol max，`ab7ddb2`）；實跑併入 CST-5 | CST-0 | 重寫 `scripts/test/gateway-whippet-smoke.py` 對接單軌 Corgi 管理 API（雙 Project、雙人覆核發布、Group 換模、Key 熱輪替、401 暫停恢復、三引擎、Playwright、MCP 與排空回切），移除 `--node-direct-image`。合併後 `py_compile` 與 `--help` 通過。 |
| CST-5 端到端整合驗收、文件回填與合併（Ticket 05） | 完成（2026-12-10） | CST-3、CST-4 | Corgi `7f273b2` 真實 [A1–A6 smoke](../guides/agent-gateway-integration.md#2026-12-10-單軌實測結果) 通過（`7dcf2e7`）。修正 migration 057 新增欄位的歷史快照斷言（`72540b8`）後，完整 PostgreSQL integration/race 通過。已合併至本機 develop 並完成清理。 |

開發與整合驗收已結案。測試 Workspace 的部署與驗證步驟見 PM 試行交接。

## 現行能力摘要

Whippet 管理 Workspace、成員、測試帳號與受管 Manager。測試與 Module 經草稿驗證及人工發佈後可執行並查看報告。Corgi 負責 AI 目標、模型與配額；Whippet 負責 MCP 授權、腳本驗證與執行資源回收。
