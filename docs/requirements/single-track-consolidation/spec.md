# 單軌收斂與架構重構規格

> 歷史規格。Corgi 必經與逐工作區 Project Key 已由[多來源指派](../agent-access/spec.md)及[母案與子案契約](../../../contracts/corgi-consumer-sdk-v2.md)取代。Server 拆分結果見[模組邊界](../../architecture/design.md#server-模組邊界)。

Whippet 以 Corgi 單軌為唯一 AI 派工路徑，刪除探索期留下的並行機制、相容分支與 dead code。資料庫改由 Flyway 從單一 baseline 建立，最後依領域重整 Server 架構。[實作計畫](../../tracking/implementation.md#單軌收斂與架構重構) · [分工任務](../../tracking/delegation.md#單軌收斂與架構重構) · [任務卡](tickets/) · [開工交接](pm-prompt.md)

決策來源：2026-12-10～11 與使用者兩輪確認（Q1–Q13），結論見文末〈已確認決策〉。

## 問題陳述

Whippet 在 M1–M12、Agent Gateway、AI 主管團隊、全站 AI 資源與 Corgi 單軌之間多次轉向。每次轉向都保留了舊路徑、切換開關與升級相容，導致：

- 同一件事有多個來源。AI 派工可走 Whippet 本地 Manager claim、AI 主管團隊派工或 Corgi 三條路，由 Workspace 的 `gateway_mode`（`legacy`／`draining`／`gateway`）切換；撰稿引擎由 Workspace `author_engine`、全站 AI 技能路由與 Corgi `companyAgent.harness` 三處決定。
- 模型金鑰、Agent、團隊與配額在 Whippet 與 Corgi 兩邊都能管理，與「模型連線與計費帳本統一由 Corgi 管理」的規格衝突。
- 61 支增量 migration 含大量排空守門、相容預設值與已廢欄位。自寫的啟動遷移器與測試耦合，無法交給標準工具管理。
- Server 主套件有 276 個檔案，`Postgres` 同時負責資料存取、業務規則與派工。開發者與 Agent 難以判斷修改的影響範圍。
- 契約 v1–v16、50 份交接與歷史里程碑腳本混雜，新進者無法分辨哪些才是現行規格。

專案尚未正式上線，不需要保留任何舊資料、舊介面或回切能力。

## 解決方案

- **唯一規格**：現行需求、架構與契約各只有一份，歷史文件由 git 保存。
- **唯一 AI 派工路徑**：撰稿、外部 MCP 接單、撰稿後自動驗證與 MCP 互動瀏覽器一律經 Corgi 單軌。不經模型的 Playwright 執行（正式 Run、retest、inspection、登入驗證）留在 Whippet 的 PostgreSQL 佇列，由受管 Manager claim。
- **唯一引擎來源**：撰稿引擎由 Corgi Assignment 的 `harness` 決定；受管撰稿或外部接單由命中的 Corgi 目標決定。
- **Flyway 建庫**：單一 baseline。正式環境由 Flyway 一次性服務建庫；Server 只核對 schema 版本，不執行遷移。種子資料只在本機與測試載入。
- **整組刪除**：Whippet 端全站 AI 資源管理（保留受管 Manager 登錄與容量）、AI 主管／Worker 團隊、Workspace 引擎設定、M12 spike、前端 mock 與選用 API、歷史腳本。
- **依領域重構**：Server 依領域拆成子套件，HTTP 只做轉換，跨領域透過窄介面。

## 使用者故事

### 平台維運與部署

1. 作為系統維運人員，我希望在空的 PostgreSQL 執行一次 Flyway 就建出完整 schema，部署與重建環境時不用依序重播數十支歷史 migration。
2. 作為系統維運人員，我希望 Compose 啟動時先跑 Flyway 一次性服務、成功後才啟動 Server，不會讓 Server 連到半成品 schema。
3. 作為系統維運人員，我希望 Server 啟動時發現 schema 版本與程式預期不符就拒絕啟動並說明預期與實際版本，不會在錯誤的 schema 上默默運作。
4. 作為系統維運人員，我希望正式環境的資料庫不會被寫入範例 Workspace 或範例測試，只有本機與測試環境才載入種子資料。
5. 作為系統維運人員，我希望 Server 環境變數只剩 Corgi 單軌、受管節點、Manager 與儲存相關設定，沒有已失效的模型金鑰、引擎或派工模式變數。
6. 作為系統維運人員，我希望部署目錄只剩現行的 Compose 與設定範本，不必判斷哪些里程碑腳本還能用。
7. 作為系統維運人員，我希望 Workspace 一旦設定 Corgi Project Key 與目標就直接走 Corgi，不需要切換 `legacy`／`draining`／`gateway`，也沒有排空回切程序要維護。

### Super Admin 與全站管理

8. 作為 Super Admin，我希望全站管理只呈現 Workspace、成員、全站角色與受管 Manager 狀態，不再出現已由 Corgi 接手的 Agent、模型金鑰、技能路由與團隊設定。
9. 作為 Super Admin，我希望查看受管 Manager 的連線、心跳、容量與占用，並可指派 Workspace、暫停或恢復新派工。
10. 作為 Super Admin，我希望 Workspace 的 Corgi Project、Key 與三個目標仍透過現行管理 API 設定，而且是 Workspace 啟用 AI 的唯一開關。
11. 作為 Super Admin，我希望未設定 Corgi 的 Workspace 送出 AI 工作時得到明確的 `gateway_unavailable`，不會被悄悄改走本地路徑。
12. 作為 Super Admin，我希望 Workspace 封存仍能停止新任務、等候或取消在途工作，此功能不受刪除 Gateway 排空機制影響。

### Workspace 成員（QA／管理員）

13. 作為 Workspace 成員，我希望對話撰稿、修正與 Use Case 規劃照常可用，引擎選擇交給 Corgi 維運，不必在 Workspace 設定裡挑引擎。
14. 作為 Workspace 成員，我希望撰稿後的自動驗證、發佈與報告流程不變。
15. 作為 Workspace 成員，我希望發佈後的正式 Run、retest、inspection 與登入驗證在沒有 Corgi 設定時也能執行，因為它們不需要模型。
16. 作為 Workspace 成員，我希望 Web 介面不再出現無法使用的引擎設定、團隊資源或 AI 主管頁面。
17. 作為 Workspace 成員，我希望 custom report、模組庫、測試帳號與版本歷史的行為維持現狀。

### 外部 Agent 與 MCP

18. 作為持 Workspace Agent Token 的外部 MCP Agent，我希望 `task_claim`、`task_submit` 與互動瀏覽器租約照常運作，跨 Workspace、跨 Token 存取仍被拒絕。
19. 作為外部 MCP Agent，我希望 MCP 工具清單不再列出主管、團隊或 AI 資源管理工具，只列我實際可用的工具。
20. 作為 agent-bridge 參考 Worker 的使用者，我希望它仍能依現行契約接單與回報。

### 開發者與 AI Agent

21. 作為開發者，我希望每項需求、架構與契約只有一份現行文件，AGENTS.md 索引的每個連結都指向現行內容。
22. 作為開發者，我希望不必再讀 v1–v16 契約差異，只需讀一份現行 Whippet 契約與一份 Corgi 單軌契約。
23. 作為開發者，我希望 Server 依領域拆成子套件，修改某個領域時能從套件邊界看出影響範圍。
24. 作為開發者，我希望 HTTP handler 只做請求解析、授權入口與回應轉換，業務規則集中在領域服務。
25. 作為開發者，我希望跨領域相依透過窄介面，不再讓所有功能掛在同一個 `Postgres` struct 上。
26. 作為開發者，我希望 Postgres 整合測試以 Flyway 建出的 schema 執行，測試與正式環境走同一套遷移檔。
27. 作為開發者，我希望整合測試的資料庫隔離快速可靠，不因每個測試重跑 Flyway 而變慢。
28. 作為開發者，我希望程式中不再出現 `legacy`、`draining`（Gateway 語意）、團隊派工、全站 AI 金鑰與 `author_engine` 等分支。
29. 作為開發者，我希望前端 `WhippetApi` 介面全部是必填方法，沒有「舊或 mock adapter」的選用欄位。
30. 作為開發者，我希望測試檔依行為命名，而不是依里程碑或 Wave 命名。
31. 作為 AI Agent，我希望能從 AGENTS.md 一路讀到現行規格與任務卡，不會誤用已廢棄的歷史交接或契約。

### 驗收與品質

32. 作為 QA 負責人，我希望在乾淨的資料庫與真實 Corgi 單軌上跑完五個 AI 入口與本地正式 Run 的端到端驗收。
33. 作為 QA 負責人，我希望 401、403、429 退避與 Key 熱輪替在重構後仍通過。
34. 作為 QA 負責人，我希望每個階段提交前，Server、Manager、Worker 與 Web 的建置和測試都已全綠。

## 實作決策

### 1. 規格與文件收斂

- 現行規格為 Corgi 單軌規格與契約、MVP、Use Case 與 Agent 平台、custom report、全站管理、Workspace 測試帳號、AI Workspace 規格，以及架構設計文件。
- 契約 v1–v16 合併成一份現行 Whippet 契約，涵蓋 HTTP、WSS、Worker 訊息與 MCP 工具；Corgi 單軌契約與 custom report 契約保留。工具註冊表維持單一來源。
- 規格中所有相容、排空、回切、升級前資料沿用與遷移守門條文一律刪除，包括 Corgi 單軌 A6、Agent Gateway 架構文件的「舊資料與切換」與「回切判準」。
- AI 主管團隊規格刪除；全站管理規格刪除「AI 資源與調配」一節，改寫為受管 Manager 狀態與指派。
- devlog、handoff、research 與只描述歷史里程碑的指南直接刪除（git 歷史已保存）。實作計畫與分工計畫只保留本次與現行的結果摘要。
- AGENTS.md 與 `.agent-rules` 的索引、專案結構、技術堆疊同步更新。技術堆疊新增 Flyway，移除已裁撤的 M12 spike 敘述。

### 2. AI 派工：只走 Corgi 單軌

- 刪除 Workspace 的 `gateway_mode`。Workspace 是否啟用 AI 只看是否存在有效的 Corgi 設定（Project、Key、目標）。
- 撰稿、外部接單與瀏覽器驗證的 admission：設定缺少對應目標時一律回 `gateway_unavailable`，不得退回本地執行。
- 刪除「切換前建立的 Run 沿用原派工來源」的所有分支，以及 Plan 的 gateway 執行旗標等只為區分來源而存在的欄位。
- 刪除 Gateway 的 `draining` 狀態、待清計數與回切流程。Workspace 封存的停止接單與等候在途是獨立機制，予以保留。
- Corgi 單軌的消費端治理（401、403、429 退避）、Key 熱輪替、Group 成員對帳、Outbound Session 與能力錯配取消維持現行行為。

### 3. 本地執行：純 Playwright 工作

- 正式 Run、retest、inspection run、Workspace 登入驗證 Run 與 custom report 證據預覽留在 PostgreSQL 佇列，由受管 Manager 以現行 claim 機制領取，不需要 Corgi 設定。
- 受管 Manager 的 WSS 登錄、心跳、容量、占用計算、Workspace 指派與暫停／恢復，抽成獨立的「執行節點」模組。Corgi 受管節點的容量判斷與本地 claim 共用同一份占用計算。

### 4. 引擎決策

- 刪除 Workspace `author_engine` 及其設定 API、UI 與 admission 判斷。
- 受管撰稿的引擎只看 Corgi Assignment `companyAgent.harness`（builtin、vercel、pi）。缺少或未知的 harness 以現行拒絕碼結清，不設預設引擎。
- 一般 Web／對話撰稿依 Workspace 的 Corgi 設定派工。有 `authorTarget` 時優先走受管撰稿；只有 `externalTarget` 時建立外部接單任務；兩者皆無時回 `gateway_unavailable`。
- Worker 保留 builtin、Vercel、Pi 三個引擎與共用 Harness；刪除 M12 spike、比較程式與只供比較使用的依賴。
- 如果 Worker 或 Manager 仍有「直接持有模型金鑰」的路徑，且只服務已刪除的本地 AI 派工，就一併刪除。模型呼叫只走 Corgi 受管節點的 gateway 傳輸。

### 5. 刪除全站 AI 資源管理

- 刪除 Whippet 端 Agent 設定、供應商金鑰、技能路由、調配提案、AI Token 與 AI MCP 工具，以及對應資料表、API、Web 頁面和型別。
- 保留部分見決策 3 的執行節點模組。

### 6. 刪除 AI 主管與 Worker 團隊

- 刪除主管與 Worker 的報到、心跳、名冊、改派、團隊派工、團隊 MCP、主管 Skill、團隊稽核與容量，以及 Manager 的團隊 Worker 啟停。
- 刪除 Agent Token 上的團隊關聯欄位與相關檢查。派工入口只剩「受管節點（Corgi Assignment）」與「外部 MCP 接單」。
- 刪除前端 AI 主管與團隊頁面、Run 的團隊事實顯示與對應型別。

### 7. 資料庫：Flyway

- 遷移檔採 Flyway 命名，只有一份 `V1__schema.sql`，依現行規格重寫：只保留現行表與欄位，不含排空檢查、相容預設值與已廢欄位。在本次重構合併前，V1 可直接修改，不新增 V2。
- Compose 新增 Flyway 官方映像的一次性 `migrate` 服務，Server 依賴它成功完成。映像標籤固定版本。
- Server 移除自寫遷移器與 `schema_migrations`。啟動時讀取 `flyway_schema_history`，與編譯時嵌入的預期版本比對；不符、失敗紀錄或無紀錄都拒絕啟動。
- 種子資料（預設 Workspace、範例測試）移到本機專用位置，透過 Flyway 只在 local profile 載入（獨立 location 或 `afterMigrate` callback），寫法須可重複執行。
- 提供本機重建指令：清空資料庫並以 Flyway 建庫與載入種子資料。

### 8. 前端

- `WhippetApi` 所有方法改為必填。刪除 mock adapter、AI 主管 mock，以及已刪除功能的頁面、樣式與型別。
- 全站管理呈現 Workspace、成員、全站角色與受管 Manager 狀態。Corgi 設定維持只提供管理 API，不做 UI。

### 9. 腳本與部署

- 保留黃金任務集、Gateway 單軌 smoke、custom report 驗收與現行 Playwright 驗收規格。Gateway smoke 改寫為符合新規格：刪除排空回切步驟，新增本地正式 Run 與「未設定 Corgi 回 `gateway_unavailable`」。
- 刪除里程碑專用腳本、`m10z-*` 診斷腳本、M11 E2E 環境腳本、已失效的 AI Compose 檔與暫存產物。使用者未追蹤的手動腳本不動。

### 10. 架構重構（第 4 階段）

- Server 依領域拆成子套件。候選領域：存取與身分、Workspace（含測試帳號、封存）、測試／草稿／版本、Run／報告／Artifact、Plan 與 Use Case、撰稿、Corgi Gateway、MCP、custom report、執行節點。
- 每個領域各有 store 與 service；HTTP handler 只負責轉換；跨領域透過窄介面；交易邊界由 service 決定。
- 實際邊界在第 3 階段刪除完成後，依剩餘相依圖產出目錄草案，**經使用者確認後才動手**。Manager 與 Worker 的模組調整併入同一份草案。

### 11. 執行流程

- 在 `~/workspace/worktree/whippet/refactor-single-track` 開分支 `refactor/single-track`（依專案 AGENTS.md 的 worktree 規定），基於 `develop`。
- 四個階段依序推進：文件 → Flyway → 刪除 dead code → 架構重構，最後做端到端驗收。每次提交都須編譯通過，受影響的測試全綠。
- 依使用者授權可以 commit，不 push，不改寫歷史。

## 測試決策

### 好測試的標準

- 只驗證外部可觀察行為：HTTP／MCP 回應、資料庫最終狀態、Corgi 收到的請求、Worker 訊息。不測試私有函式或內部結構。
- 刪除功能時，對應測試一併刪除；保留功能的測試不得為了通過而弱化斷言。
- 依行為重新命名里程碑命名的測試（例如 `m8`、`m10z-wave*`），內容不變。

### 測試縫合點（由高到低，盡量只用最高層）

1. **端到端（最高層）**：隔離 PostgreSQL（以 Flyway 建庫）、真實 Corgi 單軌、Whippet Server、Manager 與 Docker Worker，執行改寫後的 Gateway 單軌 smoke。先例：現行 Gateway 單軌 smoke 與 Corgi 單軌 A1–A5 實測。
2. **Server HTTP／MCP 邊界 + 真實 PostgreSQL**：沿用現行 Postgres 整合測試與模擬 Corgi（HTTP + Outbound Session）測試伺服器。這是第 3、4 階段的主要回歸網，重構時保留不動，作為行為不變的證據。
3. **Schema 縫合點**：Flyway `migrate` + `validate` 在空資料庫成功；Server 版本核對在「版本相符、版本不符、無歷史」三種情況分別啟動或拒絕。

### 測試資料庫隔離

- 整合測試的 `TestMain` 以 Flyway 建一個 template database，每個測試以 `CREATE DATABASE … TEMPLATE` 取得獨立資料庫，取代現行「每個測試各建 schema 再跑遷移器」。
- Flyway 執行方式：優先用本機 CLI，否則用固定版本的官方 Docker 映像。兩者都不可用時明確失敗，不跳過。

### 各模組驗證

| 模組 | 驗證 |
| --- | --- |
| Server | `go build ./...`、`go vet ./...`、`go test ./...` 與整合測試（含 `-race`） |
| Manager | `go build ./...`、`go test ./...` |
| Worker | 型別檢查與 `npm test` |
| agent-bridge | 既有測試 |
| Web | `tsc` 與正式建置；以 Chrome 走一次全站管理、對話撰稿與正式 Run 主流程 |

## 驗收情境

| 編號 | 驗收情境（從正常入口驗證） |
| --- | --- |
| R1 Flyway 建庫 | 空 PostgreSQL 執行 `migrate` 服務成功，`validate` 通過；Server 隨後正常啟動。手動將 schema 版本改錯或清空 `flyway_schema_history` 後，Server 拒絕啟動並輸出預期與實際版本。正式 profile 不含範例資料，local profile 含種子資料。 |
| R2 唯一 AI 路徑 | 已設定 Corgi 的 Workspace：builtin、Vercel、Pi 對話撰稿、撰稿後驗證、MCP 互動瀏覽器與 MCP 外部接單全部通過，越界存取回 404。未設定 Corgi 的 Workspace 送出撰稿回 `gateway_unavailable`，且沒有任何本地 AI 派工發生。 |
| R3 本地 Playwright | 未設定 Corgi 的 Workspace 可執行已發佈測試的正式 Run、retest、inspection 與登入驗證，報告與 Artifact 正常產生。 |
| R4 治理韌性 | 401 `credential_suspended`、403 `project_suspended`、429 `rate_limited` 退避，以及 Key 熱輪替，行為與 Corgi 單軌 A3 相同。 |
| R5 刪除徹底 | 已刪除的 API 路徑回 404，MCP 工具清單不含團隊與 AI 資源工具。程式碼與 schema 不再含 `gateway_mode`、`author_engine`、`schema_migrations`、團隊與全站 AI 金鑰相關表與分支（以搜尋清單核對，例外須在任務卡說明）。 |
| R6 Web | 正式建置通過；全站管理只顯示 Workspace、成員、角色與 Manager 狀態；不出現引擎設定、AI 資源與團隊入口。 |
| R7 文件 | AGENTS.md 索引所有連結有效；現行契約只有 Whippet、Corgi 單軌、custom report 三份；不存在 devlog、handoff、research 目錄。 |
| R8 架構 | Server 依已確認草案拆分，套件之間無循環相依；HTTP handler 不直接執行 SQL；R1–R4 全部重跑通過。 |

## 排除範圍

- 不修改 `../corgi` 原始碼。
- 不新增功能，也不改變保留功能的使用者可見行為（刪除的功能除外）。
- 不提供任何資料遷移、舊資料保留或回切；既有環境一律清庫重建。
- 不做 Corgi 設定的 Web UI。
- 不為 Web 新增自動化測試框架；前端以建置加 Chrome 主流程檢視驗收。
- 不 push、不改寫歷史、不合併到 `main`。

## 已確認決策

| 編號 | 決策 |
| --- | --- |
| Q1 | 現行規格範圍如決策 1；契約 v1–v16 合併；相容條文刪除；歷史文件直接刪除。 |
| Q2 | AI 派工只走 Corgi 單軌，移除 `legacy`／`draining`；未設定回 `gateway_unavailable`。 |
| Q3 | Flyway Docker 一次性服務；Server 只核對版本；測試走同一套 Flyway 檔。 |
| Q4 | 重寫單一 `V1__schema.sql`；種子資料只在本機與測試載入。 |
| Q5 | 依專案 worktree 規定開分支；分四階段提交，每階段須建置與測試全綠。 |
| Q6 | 刪除全站 AI 資源管理，保留受管 Manager 登錄、容量與指派。 |
| Q7 | 整組刪除 AI 主管／Worker 團隊。 |
| Q8 | 引擎由 Corgi `harness` 決定，刪除 `author_engine`；保留三個引擎，刪除 M12 spike。 |
| Q9 | 純 Playwright 執行留在本地 Manager claim。 |
| Q10 | 前端 API 全部必填，刪除 mock。 |
| Q11 | 清除歷史里程碑腳本與部署殘留，保留黃金任務集與現行驗收腳本。 |
| Q12 | 第 4 階段依領域拆子套件，草案經確認後執行。 |
| Q13 | 每階段跑各模組建置與測試；最後在真實 Corgi 上做端到端驗收；commit 不 push。 |
