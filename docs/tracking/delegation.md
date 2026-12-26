# Agent 分工與派工計畫

依任務編號查詢負責角色與寫入範圍。各任務進度與驗收結果統一記錄於 [實作計畫](implementation.md)。

## 外部 AI 互動入口 XA

[任務卡](../requirements/external-ai/tickets/README.md) · [交接](handoff/2026-12-26-external-ai.md)。整合負責人獨寫進度、共用契約與組裝註冊，按卡號移交。各角色包含相應測試，同檔不得並寫。

| 任務 | 角色 | 寫入範圍 |
| --- | --- | --- |
| XA-01 | Server 整合 | 身分、遷移、政策及 MCP 路由 |
| XA-02 | 企業整合 | integrations 下 M365 套件、參考用戶端與部署手冊 |
| XA-03 | 平台工具 | interactive 查詢、報告投影及工具定義 |
| XA-04 | Server 工作流 | 編輯週期、Plan、收據與提案工具 |
| XA-05 | Web | apps/web 審查與回歸，先讀 DESIGN.md 與產品線聯動規則 |
| XA-06、08 | 整合 QA | scripts/test 的 XA 驗收、量測及接入指南 |
| XA-07 | 執行與 Harness | author、plan、run、收件工具及 Web 核准，分段移交 |

## AI 執行效能 WP

[規格](../requirements/ai-performance/spec.md) · [架構](../architecture/ai-performance.md) · [驗收](../requirements/ai-performance/acceptance.md) · [開工](../requirements/ai-performance/pm-prompt.md) · [任務卡](../requirements/ai-performance/tickets/README.md)

每檔一位負責人，共用檔依前置順序交接。由整合負責人更新[進度](implementation.md#ai-執行效能-wp)。

| 任務 | 角色 | 寫入範圍及相應測試 |
| --- | --- | --- |
| [WP-01 基準與時間線](../requirements/ai-performance/tickets/wp-01.md) | 效能 QA | scripts/test 下 WP 基準與量測腳本 |
| [WP-02 共享租約與接手](../requirements/ai-performance/tickets/wp-02.md) | Server 資料層 | services/server 資料遷移與認領儲存層 |
| [WP-03 Corgi 長任務契約](../requirements/ai-performance/tickets/wp-03.md) | SDK 整合 | contracts 的 Corgi 契約、third_party/corgi-sdk-go 與契約測試 |
| [WP-04 事件派工與控制](../requirements/ai-performance/tickets/wp-04.md) | Server 排程 | services/server/internal/corgi 與派工 assembly 測試 |
| [WP-05 關頁續跑與摘要](../requirements/ai-performance/tickets/wp-05.md) | Server 工作流 | services/server 的 Plan、訊息收據、摘要儲存與 Whippet API 契約 |
| [WP-06 前臺事件更新](../requirements/ai-performance/tickets/wp-06.md) | Web | apps/web/src 與 apps/web/scripts |
| [WP-07 預熱與隔離](../requirements/ai-performance/tickets/wp-07.md) | Manager | services/manager 與 runtimes/worker 啟動回收入口 |
| [WP-08 分類與完整輸入預算](../requirements/ai-performance/tickets/wp-08.md) | Harness | runtimes/worker/src/author、skills、contracts/tools 與 MCP 授權測試 |
| [WP-09 分類修復與斷言保護](../requirements/ai-performance/tickets/wp-09.md) | 驗證引擎 | Worker 修復流程與 Server 驗證決策層 |
| [WP-10 品質評估](../requirements/ai-performance/tickets/wp-10.md) | 品質 QA | scripts/test/golden 與評估腳本 |
| [WP-11 雙副本真實驗收](../requirements/ai-performance/tickets/wp-11.md) | 整合 QA | deploy 隔離演練設定與 scripts/test 故障腳本 |

## 系統改善 RF

[規格](../requirements/refactor/spec.md) · [架構流程圖](../architecture/refactor.md) · [任務卡](../requirements/refactor/tickets/README.md) · [驗收](../requirements/refactor/acceptance.md) · [開工](../requirements/refactor/pm-prompt.md) · [進度](implementation.md#系統改善-rf)

整合負責人持有兩份追蹤檔、跨模組介面、共用測試堆疊與交接。每批開工先登記具名 owner 及測試檔名。不得同時編輯同一檔案。整合 QA 使用各卡交付的版本逐入口驗收，回報證據及缺口，不直接修改實作。第 3 批接手前由第 2 批交回 Web 共用檔案。第 4 批兩張卡使用獨立資料庫及測試檔，效能量測錯開執行。

| 任務 | 專責 | 寫入範圍 |
| --- | --- | --- |
| [RF-01 Manager 機密遮罩](../requirements/refactor/tickets/rf-01.md) | 受管執行 | services/manager/internal/manager/credential_artifacts.go 與對應測試 |
| [RF-02 Worker 敏感輸出判斷](../requirements/refactor/tickets/rf-02.md) | Worker Harness | runtimes/worker/src/author/loop.ts 與對應測試 |
| [RF-03 對話 Run 索引](../requirements/refactor/tickets/rf-03.md) | Web 歷程 | apps/web/src/ConversationPanel.tsx、apps/web/scripts/check-test-history.mjs |
| [RF-05 子案輪詢與切區](../requirements/refactor/tickets/rf-05.md) | Web 子案 | apps/web/src/CorgiLink.tsx 與獨立輪詢測試 |
| [RF-04 Corgi 派工分檔](../requirements/refactor/tickets/rf-04.md) | Server 派工 | services/server/internal/corgi/dispatch*.go、internal/server/assembly/corgi_dispatch* 測試 |
| [RF-06 Web API 領域拆分](../requirements/refactor/tickets/rf-06.md) | Web 介面 | apps/web/src/api.ts、src/api/、scripts/check-workspace-api.mjs（後兩者相對 apps/web） |
| [RF-07 慢速派工與控制延遲](../requirements/refactor/tickets/rf-07.md) | Server 效能 | services/server/internal/corgi 派工基準測試及獨立 assembly 測試 |
| [RF-08 完整歷史查詢成本](../requirements/refactor/tickets/rf-08.md) | 資料效能 | services/server/internal/run 歷程基準測試及獨立 assembly 測試 |

## Agent 接入與委派執行

[規格](../requirements/agent-access/spec.md) · [架構圖](../architecture/agent-access.md) · [目標契約](../../contracts/agent-access-v1.md) · [任務卡](../requirements/agent-access/tickets/README.md) · [驗收](../requirements/agent-access/acceptance.md) · [開工](../requirements/agent-access/pm-prompt.md) · [進度](implementation.md#agent-接入與委派執行)

總指揮管理跨模組契約、共用檔案與整合。一人一檔，開始前在進度表填具名 owner，重疊路徑先列實際檔名。V1 由 AA-01 統一收斂，後批的資料差異交同一 owner 處理。Web 共用 api.ts、types.ts 與路由由 AA-03 依序交 AA-07、08、09、11、12。Bridge 核心由 AA-06 統整，探測、登入、執行及證據各用獨立模組。共用組裝檔交總指揮。AA-11 和 AA-12 可並行，AA-13 於兩者後整合。

| 任務 | 專責 | 寫入範圍 |
| --- | --- | --- |
| [AA-01 路由與資料基線](../requirements/agent-access/tickets/aa-01.md) | Server 核心 | db/migration/V1__schema.sql、db/schema.go、internal/agentaccess、workspace 建立交易 |
| [AA-02 直連模型與本地驗證](../requirements/agent-access/tickets/aa-02.md) | 受管執行 | internal/author、run、browser、manager、worker/src/author 與模型通道 |
| [AA-03 來源管理與角色指派](../requirements/agent-access/tickets/aa-03.md) | 全端管理 | agent 管理 HTTP、apps/web/src 的全站與工作區頁、API 型別 |
| [AA-04 Go SDK v2 串接實證](../requirements/agent-access/tickets/aa-04.md) | Corgi 整合 | 隔離 SDK fixture、Corgi 差異報告。不得改動共用 Gateway |
| [AA-05 Bridge 身分與接單服務](../requirements/agent-access/tickets/aa-05.md) | Server 接單 | internal/mcp、author/external*、Bridge HTTP、agentaccess 租約 |
| [AA-06 常駐轉接器與三種宿主介面](../requirements/agent-access/tickets/aa-06.md) | Bridge | runtimes/agent-bridge、skills/whippet-worker |
| [AA-07 配對與接單監看](../requirements/agent-access/tickets/aa-07.md) | Web 接單 | apps/web/src 的配對、節點清單、任務狀態頁 |
| [AA-08 執行環境與站台探測](../requirements/agent-access/tickets/aa-08.md) | 執行資格 | agentaccess 探測、Bridge 探測模組、工作區目錄與站台設定 |
| [AA-09 帳密模式與授權交付](../requirements/agent-access/tickets/aa-09.md) | 登入與機密 | workspace 測試帳號、憑證交付 API、Bridge 登入元件與帳號設定頁 |
| [AA-10 委派探索與試跑](../requirements/agent-access/tickets/aa-10.md) | Playwright 執行 | Bridge 執行器、Worker 共用收集器、run 與工作區階段政策 |
| [AA-11 正式證據與發佈門檻](../requirements/agent-access/tickets/aa-11.md) | 驗證與報告 | run 證據收件、附件、testcase、plan、Bridge 報告收集與 QA 結果頁 |
| [AA-12 母案與子案管理](../requirements/agent-access/tickets/aa-12.md) | Corgi 管理 | services/server/go.mod、go.sum、internal/corgi 連線與建立、全站母案及子案 UI、建置設定 |
| [AA-13 Corgi 派工與節點](../requirements/agent-access/tickets/aa-13.md) | Corgi 執行 | internal/corgi 派工回條與節點、agentgateway、server/assembly/corgi* |
| [AA-14 移除舊派工與部署整合](../requirements/agent-access/tickets/aa-14.md) | 整合與維運 | deploy、建置腳本、舊 client、部署及現行契約入口 |
| [AA-15 全入口驗收與交接](../requirements/agent-access/tickets/aa-15.md) | 整合 QA | scripts/test、隔離驗收與 docs/tracking/handoff |

## Corgi 消費端 SDK 遷移

舊 CS-00 為 2026-12-13 的設計紀錄。原 CS-01 至 CS-08 已由上方 AA 計畫取代，不再依舊卡派工。[原規格](../requirements/corgi-consumer-sdk/spec.md)保留供差異查核。

## QA 測試流程與執行可靠性

[規格](../requirements/qa-workflow/spec.md) · [系統設計](../architecture/qa-workflow.md) · [任務卡](../requirements/qa-workflow/tickets/README.md) · [驗收](../requirements/qa-workflow/acceptance.md) · [開工交接](../requirements/qa-workflow/pm-prompt.md) · [進度](implementation.md#qa-測試流程與執行可靠性)

總指揮持有共同契約、AGENTS.md、追蹤文件及跨模組組裝衝突的整合權。每次開工先指定具名承接者。表中為責任範圍，不代表可同時修改同一檔。共享檔由當批 owner 落筆，其他人提供介面需求與測試案例。

- **第一批**　W1-01 先持有 V1、HTTP 路由、Web API 與訊息入口，再交 W1-02。W1-03 負責模型輸出。W1-04 在 Corgi 獨立工作，W1-05 先交部署與唯讀檢查，後台接線由總指揮協調。W1-06 先凍結基準，W2-01 只做原型。
- **第二批**　W2-02 與 W2-03 依已鎖定的動作欄位平行，整合後依序 W2-04、05、06。W3-01 可在 W1-06 後獨立擴充站點，保留原版 E01。
- **第三批**　W3-02、03、04 分開使用 Workspace、資料庫、工作目錄及證據目錄。共用 Manager 或模型額度不能隔離時，序列執行實測。W3-05 彙整。純測試派工依[驗證規範](../../.agent-rules/verification.md)辦理。

| 任務 | 負責角色 | 寫入範圍 | 交接 |
| --- | --- | --- | --- |
| [W1-01](../requirements/qa-workflow/tickets/w1-01.md) | Server API | author、httpapi、assembly、V1、apps/web/src/api.ts 與送出端 | 實作持久受理、背景分類、取消、同鍵重放、相似案例與重整接續，Web 先提供最小可操作狀態。 |
| [W1-02](../requirements/qa-workflow/tickets/w1-02.md) | Workflow | plan、run、corgi、Manager journal 介面、復原端點及必要 Web 控制 | 增加可用動作投影、同快照重驗、遺失回覆查詢、容量與副作用檢查，保留舊終態及證據。 |
| [W1-03](../requirements/qa-workflow/tickets/w1-03.md) | AI Runtime | runtimes/worker/src/author、skills、agent-bridge 對應測試 | 驗 schema、來源與機密，只允許一次無工具的格式更正，保留原用量並處理取消。 |
| [W1-04](../requirements/qa-workflow/tickets/w1-04.md) | Corgi | Corgi repo 的 gateway、DB 測試與跨產品證據 | 依量測修正到期掃描與鎖範圍，核對兩租戶隔離，交付版本、部署與回退差異。 |
| [W1-05](../requirements/qa-workflow/tickets/w1-05.md) | DevOps | deploy/lab-masa、管理健康 API 與後台獨立元件 | 提供八支工具、同源清單、診斷與管理員頁，演練空庫、憑證輪替及回復。 |
| [W1-06](../requirements/qa-workflow/tickets/w1-06.md) | QA | scripts/test/qa-workflow、晴日小舖基準 fixture | 建立可重設站點、故意錯價及隔離斷線控制，分開測試準備與瀏覽器操作。 |
| [W2-01](../requirements/qa-workflow/tickets/w2-01.md) | Product Design | 獨立原型及 qa-experience.md 的補充圖 | 交付寬窄畫面、進度卡、單一主要動作、發佈檢視、用語與焦點順序。 |
| [W2-02](../requirements/qa-workflow/tickets/w2-02.md) | Web | App、TestWorkspace、ConversationPanel、WorkspaceConversation | 在對話內確認步驟、呈現報告和版本差異、確認發佈；使用現有 Plan 能力，保留分步模式。 |
| [W2-03](../requirements/qa-workflow/tickets/w2-03.md) | Workflow | plan、testcase、author、assembly 與摘要測試 | 實作自動摘要、並發去重、候選變更失效、受限定位修復及批次發佈檢查。 |
| [W2-04](../requirements/qa-workflow/tickets/w2-04.md) | Web | Plan 面板、復原表單、進度卡與狀態映射 | 提供查詢、繼續、重新驗證、修正與保留差異，摘要自動進行時移除多餘操作。 |
| [W2-05](../requirements/qa-workflow/tickets/w2-05.md) | Web | 登入、工作區、報告、共用樣式及進階面板 | 統一用語，預設呈現步驟與結果，進階保留唯讀腳本和追蹤資訊。 |
| [W2-06](../requirements/qa-workflow/tickets/w2-06.md) | QA | 瀏覽器驗收腳本與操作證據 | 從空案例完成製作至正式報告，插入斷線、錯價及權限異動，記錄需要提示的位置。 |
| [W3-01](../requirements/qa-workflow/tickets/w3-01.md) | QA Fixture | 測試站與合成資料 | 提供可隔離重設的資料與請求計數，故障開關只能由測試控制端操作。 |
| [W3-02](../requirements/qa-workflow/tickets/w3-02.md) | QA | E 系列腳本、結果清單與報告 | 五輪完整 E01，實測 E02–E12，交叉核對任務 ID、時間與副作用。 |
| [W3-03](../requirements/qa-workflow/tickets/w3-03.md) | AI QA | scripts/test/golden 與獨立 QA manifest | 先驗定義與回放，再依原評分器逐題執行 G01–G14，保留未判定原因。 |
| [W3-04](../requirements/qa-workflow/tickets/w3-04.md) | Report QA | custom-report-acceptance.py、隔離故障 fixture | 使用真實 draft/validate 取得證據，執行 R1–R7 與三個引擎、兩個 MCP 入口。 |
| [W3-05](../requirements/qa-workflow/tickets/w3-05.md) | 整合 | docs/tracking、交付摘要與操作指南 | 整理環境差異、失敗、回退、責任人與尚未覆蓋項，更新開工入口。 |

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

以下保留開發期間的分工。三個波次均已完成，結案結果見[實作計畫](implementation.md#corgi-單軌串接與消費端治理)，部署試行見 PM 交接。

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
