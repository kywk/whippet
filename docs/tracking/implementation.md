# MVP 實作計畫

需求與技術邊界見 [MVP 規格](../requirements/mvp.md) 與 [架構設計](../architecture/design.md)。

## 外部 AI 互動入口 XA

[開工交接](handoff/2026-12-26-external-ai.md) · [任務與前置](../requirements/external-ai/tickets/README.md) · [分工](delegation.md) · [議題 #1](https://github.com/kywk/whippet/issues/1)

2026-12-27 · 本機功能整合 · [企業試行交接](handoff/2026-12-27-external-ai-rollout.md)

- 完成 · Codex · 2026-12-26 · Flyway V1 還原至 d4a3b67，V2 新增外部 MCP。隔離 PostgreSQL 16.16、Flyway 13.13.0 驗證原地升級保留舊資料、空庫結構相同與重跑無差異。啟動及健康檢查 8/8、A0/A1 PostgreSQL、Lab 封裝 9/9、通用部署預檢 3/3 通過。
- 完成 · Server 整合 · XA-01 預設關閉的委派入口、身分與工作區政策。隔離 PostgreSQL A0/A1 2/2、既有 MCP 基準 16/16、Lab 打包 7/7 通過。[停用與 V1 升級方式](../../deploy/interactive.md)。
- 受阻 · 企業整合 · XA-02 [套件與用戶端](../../integrations/README.md)已交付。最小 M365 schema 3/3、正式契約 Node 6/6、A2 合成雙 issuer 與 Node 對 Go TLS 實測通過。未取得核准 M365 測試租戶，真實登入與上架待驗。
- 完成 · 平台工具 · XA-03 八項唯讀工具、欄位政策與分頁。A3 通過原生 Run 比對、去敏、跨區拒絕及限流。[成本比較工具](../../scripts/test/external-ai/README.md)合成測試 5/5，真實費用未知。
- 完成 · Server 工作流 · XA-04 收據、相似分流、草稿與 Plan 提案。A4、原生 Plan 與相似案例 28/28、匯入整合 6/6、Server 單元 11 套件通過。確認前零 Run，換版重送保留原版號。
- 完成 · Web · XA-05 審查連結、來源、費用與缺件提示。Web 建置、1280/390 合成瀏覽器與 Chromium/WebKit 對話回歸通過。A5 關閉入口後仍能審查，全複用重複確認只排一筆正式驗證。A6 本機 Bridge 真 Chromium 成功與斷言失敗、人工發佈放行與拒絕通過。未走真實租戶全流程。
- 受阻 · 整合 QA · XA-06 已提供[本機驗收與量測缺漏檢查](../../scripts/test/external-ai/README.md)。本機 A8 代表案例通過，涵蓋 builtin、vercel、pi、Bridge、舊 MCP 互動與接單、直連、Corgi 及新入口。模型端使用替身。待核准租戶、企業 IdP、試行工作區、HTTPS、套件權限及計量，重跑雙入口 A0～A6、A8 與成本及關閉演練。未部署。
- 完成 · Server、Web · XA-07 Web 明選外部撰稿、切回背景、核准與待辦已整合。隔離建置及 Chromium 1280/390 合成審查與原流程通過。原生階段保留 pending，審查另顯示核准狀態。V2 升 V3 保留資料與歷史，與空庫同結構，重跑無差異。預設關閉。Go 單元、vet、Plan 回歸、A7 合成 Worker 與 PostgreSQL 14/14 通過，涵蓋逾時、取消、撤權、失敗修復、重送、切回背景及正式版本執行。
- 完成 · 企業整合與 QA · XA-08 [第三方指南與能力矩陣](../../integrations/README.md)、M365 與企業用戶端明選 external 共 17 項，原模式維持 1/9/13 項。工具契約 1.3 離線 9/9，量測 5/5。
- 完成 · 整合 QA · 2026-12-27 · PostgreSQL 16.16、Flyway 13.13.0、Go 1.26.12 隔離整合。verify.py --browser 組裝 26/26，無略過或缺項，涵蓋雙 issuer 權限縮限、XA-07、原生 Plan、既有 MCP、直連、Corgi、真 Chromium 跨堆疊成功與斷言失敗、人工發佈門檻。匯入 6/6、Lab 封裝 9/9、Release 預檢 3/3。Web 回歸採合成 API，外部收件流程使用合成 Worker 證據。
- 受阻 · 試行負責人 · XA-08 真實放量待 XA-02、XA-06 前置。取得核准後，從測試環境部署驗證開始，重跑雙入口 A0～A8、同批成本及關閉回復演練。未公開服務或發佈套件。

## 通用部署

- 完成 · Codex · 2026-12-26 · [通用人工發布](../../deploy/release.md)與回復指南。隔離副本本機測試 3/3 通過，實跑兩端 Compose config，模擬映像檢查與啟動，未部署或還原。

## Web 介面整合

- 完成 · Codex · 2026-12-26 · Whippet UI 1.0.0 修正低高度收合提示、首頁按鈕名稱與 WebKit 快捷鍵焦點順序，合併桌面重複截圖。Web 正式建置、RailHead 單元 2/2 及 Chromium、WebKit 工作區合成回歸通過，涵蓋 1024×450 與 1440×900 的滑鼠及 Tab 提示、手機管理抽屜返回首頁。
- 完成 · Codex · 2026-12-26 · Whippet UI 1.0.0 整合登入、工作區與全站管理側欄。Web 建置、工作區、版本歷史、對話、客製報告與 W2-06 合成回歸（Chromium 18、WebKit 3）通過。未連實站。

## 文件整理

- 完成 · Codex · 2026-12-26 · 精簡 README 與 Agent 入口，依角色指派、兩次確認與 E12 取消行為校正規格。核對 Web、Server、契約、文件連結與差異，未執行產品測試。

## Rudy 通訊遷移

以下 PostgreSQL 數量只計 assembly 頂層測試，子案例不重複計入。派工切換與 v0.1.1 升級時的 26 項通過包含 18 項 `TestCorgi` 開頭的測試，另加管理 1、Bridge 回收 3、MCP 互動與接單及權限 3、直連撰稿 1。獨立驗收以 `-run Corgi` 篩選名稱任意位置含 Corgi 的測試，包含上述 18 項及 3 項 `WithoutCorgi`，共 21 項通過。兩種篩選都另有 1 項 `TestCorgiControlLatency` 需 RF07=1，預設略過。

- 完成 · Claude Opus 5.6 · 2026-12-25 · 升級 Rudy v0.2.0（0844f25），程式不必修改。Rudy 新增的預設回應上限不影響 Whippet，Corgi 與模型檢查已各自設定上限。Server 全套、競態、vet、Lab Masa 檢查通過。PostgreSQL 競態 `-run Corgi` 26 過、1 略過。隔離 Gateway df0f1632 共 4 項通過。未重跑映像建置、Worker adapter 與 MCP 選測。
- 完成 · Codex · 2026-12-24 · 升級 Rudy v0.1.2（7db7774）。隔離查件測試確認拒絕重複或大小寫衝突的協定欄位，保留合法 metadata。Server 全套、競態、vet、映像建置、Lab Masa 7 項、Worker adapter 35 項通過。PostgreSQL 競態 `-run Corgi` 26 過、1 略過，另驗管理、Bridge 與 MCP 7 項通過。隔離 Gateway 1f1e4f76、df0f1632 各 4 項通過。
- 完成 · Codex · 2026-12-24 · RU-25 補驗回條拒絕、訂閱提前查件、取消未送達、停止證據不符、待補件與授權階段。暫時未送出及金鑰暫缺改用退避，區分本機拒絕與遠端拒絕。新增 5 項頂層測試後，PostgreSQL 競態 `-run Corgi` 共 26 過、1 略過。M02、M05、M08、M09 突變均被資料庫測試攔下。Server 全套、競態、vet、Worker adapter 35 項、兩版隔離 Gateway 各 4 項通過。
- 完成 · Codex · 2026-12-24 · 升級 Rudy v0.1.1（23e47e4）。模組校驗、Server 全套與競態、vet、PostgreSQL 競態選測 26 項（略過控制延遲實驗）、隔離 Gateway 1f1e4f76 與 df0f1632 各 4 項通過。實測缺少 status.state 時拒絕採用遠端自填的 a2a.state。
- 完成 · Codex · 2026-12-24 · Server Go 1.26、SDK v0.1.0 與[切換手冊](../guides/corgi-operations-runbook.md)。模組校驗、Server 全套與競態、vet、PostgreSQL assembly 競態（略過效能與跨棧情境）、Worker adapter 35 項、Lab Masa 7 項及快照建置映像通過。隔離 Gateway 1f1e4f76 經 Whippet 驗證一次送件及驗簽，三項欄位突變均被攔下。上游 Gateway 測試 22 過，星號 targets 一項失敗。
- 完成 · Codex · [模型清單](../../services/server/README.md#直連模型診斷與切換)改用 Rudy Discover，管理 API 實測拒絕零連線、放行一次 GET。重新導向仍封鎖，診斷採 endpoint_not_approved。工具測試獨立保留。
- 完成 · Codex · Rudy Discover 探索母案與子案，EnsureSubproject 先查後建。封存保留官方 SDK。只驗 Task 回條與單一 JSON data。隔離 Gateway 1f1e4f76 完成探索、建案、沿用及一次派工驗簽。既有母案均使用正式 ID，Gateway 同步升級。
- 完成 · Codex · 2026-12-24 · 固定 Rudy v0.1.0（aa26e2a）。全新公開模組下載與校驗、Server 全套與競態、vet、映像建置、Lab Masa 7 項、Worker adapter 35 項、PostgreSQL 競態選測 22 項（略過控制延遲實驗）、隔離 Gateway 4 項通過。Rudy model 與 runner 114 項通過，含兩種協定的 Turn.Input 順序及結果不明時不呼叫 OnTask。已記錄[任務保存條件](../architecture/corgi-consumer-sdk.md#切換-rudy-任務-api-的保存條件)。
- 受阻 · Codex · 一般推論與工具測試保留原限制，等待隔離 LLM Gateway 別名上限及 fitContext 驗證。嚴格意圖檢查留在 Whippet。
- 完成 · Codex · 2026-12-24 · Rudy v0.1.0 接手送件、查件、取消、查回與訂閱。以 taskId 識別，舊 contextId 保留。派工 12 項驗收、Server 全套與競態、vet、PostgreSQL 競態選測 26 項（略過控制延遲實驗）、Worker adapter 35 項通過。隔離 Gateway 1f1e4f76 與 df0f1632 各通過 4 項。誤重送、跳過驗簽與略過來源版本核對的突變均被測試攔下。

## Corgi 消費端 4d7acc01

完成 · Codex · 2026-12-23 · 只向可用別名送件，拒絕後不重送，補上[重建切換步驟](../guides/corgi-operations-runbook.md#切換至-corgi-4d7acc01)。SDK、Server、Web、Bridge、隔離 PostgreSQL 競態選測通過。Worker 15 項失敗與 `9b92fb6` 相同。僅驗合成資料，未連實站。

## 工作台體驗與效能

完成 · Codex · 2026-12-23 · 工作區狀態篩選、分頁、執行概覽、延後載入歷史證據與編輯器、腳本差異及活動查詢。相較 `31a6c12`，本機 1,000 筆案例的摘要請求由 40 降至 10 次，模擬 API 畫面就緒中位數 444 → 124 ms。PostgreSQL 16 的 1 萬筆紀錄集中／平均分布時，Go 整批讀取中位數分別為 710 → 32 ms、435 → 44 ms。

Web 建置、Chromium／WebKit 選測、21 組模擬流程、Go 全套單元測試、活動查詢整合與競態檢查、Nginx 靜態檔壓縮通過。`ca5ded5` 已移除重新驗證，E12 過期情境只驗證拒絕舊動作與保留取消紀錄。本機比較報告見 `~/workspace/tests/whippet/ux-perf-1223/results/index.html`。

Lab Masa 已部署 `31a6c12-ux-a634d5763c3f`。桌面與手機登入頁、靜態檔壓縮及 3 個工作區的活動查詢通過。切換前後資料筆數一致，Manager 維持離線，實際派工與多人併發待驗。

## Corgi stop/v1

完成 · Codex · aa44ccd 保留取消派工至回收及人工對帳。SDK、PostgreSQL、上游 Gateway 與 Web 選測通過，實站待驗。見[交接](handoff/2026-12-23-corgi-stop.md)。

## AI 執行效能 WP

[規格](../requirements/ai-performance/spec.md) · [架構](../architecture/ai-performance.md) · [驗收](../requirements/ai-performance/acceptance.md) · [開工](../requirements/ai-performance/pm-prompt.md) · [任務卡](../requirements/ai-performance/tickets/README.md)

本地進度與實站驗收分開記錄。[分工](delegation.md#ai-執行效能-wp)列出寫入範圍。

| 波次 | 任務 | 前置 | 狀態 | Owner | 成果與驗證 |
| --- | --- | --- | --- | --- | --- |
| W0 | [WP-01 基準與時間線](../requirements/ai-performance/tickets/wp-01.md) | 設計文件 | 待辦 | — | — |
| W1 | [WP-02 共享租約與接手](../requirements/ai-performance/tickets/wp-02.md) | WP-01 | 進行中 | ai-perf-w1 | Corgi 租約、操作鍵、共用容量與非同步首送已接線。隔離雙 Dispatcher 自然到期接手 6.058 秒，真實雙 Server 與下游去重待驗。 |
| W2 | [WP-03 Corgi 長任務契約](../requirements/ai-performance/tickets/wp-03.md) | WP-02、上游 W2 能力 | 進行中 | SDK 整合 | 本地 SDK 已加入長任務復原能力檢查與依 messageId 查詢，終態另取成果驗簽，查件測試通過。待上游實站互通。 |
| W3 | [WP-04 事件派工與控制](../requirements/ai-performance/tickets/wp-04.md) | WP-03 | 進行中 | Server 排程 | 本地已接事件喚醒、派工接手與控制，PostgreSQL 競爭測試通過。雙排程器關閉通知後補掃，送件、原鍵查詢與寫入各一次。實際雙機與延遲分布待驗。 |
| W3 | [WP-05 關頁續跑與摘要](../requirements/ai-performance/tickets/wp-05.md) | WP-04 | 進行中 | Server 工作流 | 本地已接工作流版本、摘要去重與收據／編輯週期事件，PostgreSQL 跨連線重讀、摘要競爭、發佈門檻與雙擊測試通過。關頁續跑與漏訊實站驗收待做。 |
| W3 | [WP-06 前臺事件更新](../requirements/ai-performance/tickets/wp-06.md) | WP-05 | 進行中 | Web | 本地已接版本通知、合併重讀、204 續訂與斷線退避。型別檢查及合成 API 測試通過，含切區、隱藏、舊回應與拒絕存取。P06 實站十分鐘基準與候選 GET、事件流量、降幅及繪製 P95 待量測。 |
| W4 | [WP-07 預熱與隔離](../requirements/ai-performance/tickets/wp-07.md) | WP-06 | 進行中 | Manager、Worker | 預設逐件，空白預熱採單次使用。Node 真實入口接合成 Gateway，冷暖各 100 筆成功，ready P95 379.9／4.5 ms，暖啟另需預熱等待 P95 388.6 ms。取消及殘留探測 6 項通過。待相容映像、完整 Manager、Docker、瀏覽器及雙機失效。 |
| W4 | [WP-08 分類與完整輸入預算](../requirements/ai-performance/tickets/wp-08.md) | WP-07 | 進行中 | Harness | Worker 依任務與本則意圖限制工具，最終送出含工具結果以 UTF-8 位元組加 512 保守估算。12/13 則、31999/32000/32001、較小視窗、巨型結果、歧義與跨區誘導通過。內建、Vercel、Pi 放行與拒絕通過。117 過、1 跳過。目標 tokenizer、MCP 互動與接單、完整 H 待驗。 |
| W5 | [WP-09 分類修復與斷言保護](../requirements/ai-performance/tickets/wp-09.md) | WP-08 | 進行中 | 驗證引擎 | Test 草稿接分類、單點差異限制、Run 累計及重驗。離線 Worker 與 Server 測試通過。隔離 PostgreSQL 兩次入列後取消，第三次拒絕。合成頁 Chromium 擷取 DOM 與 trace，唯一 test id 標籤修正後原斷言通過。待跨重啟、完整 AST、網路重試、Module 與 H。 |
| W5 | [WP-10 品質評估](../requirements/ai-performance/tickets/wp-10.md) | WP-09 | 進行中 | 品質 QA | [六類固定題與版本評分](../../scripts/test/golden/p10.md) 已接入。原 14 題定義、5 項合成測試通過。QA 封存集、限額採集端、實測品質成本與 H 待驗。 |
| W6 | [WP-11 雙副本真實驗收](../requirements/ai-performance/tickets/wp-11.md) | WP-10、全案 W1–W5 整合 | 進行中 | 整合 QA | [合成演練](../../scripts/test/wp-11.sh) Chromium 經測試 HTTP 表單建立訪談，關頁停 A 續租，B 於 5.972 秒以原鍵查詢，復開讀得 succeeded。送件與回覆各 1，晚交拒絕，搜尋兩反例攔截。同程序雙 Dispatcher，錄影為事件監看（非產品 UI）。獨立副本、真模雙片、回退與 H 待驗。 |

## 系統改善 RF

2026-12-20 四批交付。受管 22/22、Bridge 18/18、部署 10/10。補齊 Bridge 測試收尾與 Reference Worker 測資，Vercel、Pi 各兩案通過。限制見[交接與量測結果](handoff/2026-12-20-refactor.md)。

[規格](../requirements/refactor/spec.md) · [架構流程圖](../architecture/refactor.md) · [任務卡](../requirements/refactor/tickets/README.md) · [驗收](../requirements/refactor/acceptance.md) · [開工](../requirements/refactor/pm-prompt.md) · [分工](delegation.md#系統改善-rf)

| 批次 | 交付門檻 |
| --- | --- |
| 1 機密處理 | 遮罩結果與分支錯誤一致，各入口放行與拒絕有證據 |
| 2 對話與子案 | 歷史連結一致、長對話量測、切區與延遲測試通過 |
| 3 模組整理 | API 請求相容、隔離 PostgreSQL 派工回歸通過 |
| 4 效能決策 | 交兩份量測結論。若需改變排程或契約，另開實作卡 |

每批整合依驗收矩陣 H 核對各入口，缺環境須明列缺口。獨立工作可先行，未驗項不宣告通過。

| 批次 | 任務 | 前置 | 狀態 | Owner | 成果與驗證 |
| --- | --- | --- | --- | --- | --- |
| 0 | RF-00 設計與開工文件 | 83f6f72 | 完成 | Codex | 2026-12-20 四批八卡，115 個文件連結與四張 Mermaid 語法通過。現行 Web API 76 項與訊息復原檢查通過。 |
| 1 | [RF-01 Manager 機密遮罩](../requirements/refactor/tickets/rf-01.md) | RF-00 | 完成 | rf-01 | 7ab11da，日誌與產物共用替換規則。83ab237 整合 Manager 280 通過、1 跳過，vet 通過。 |
| 1 | [RF-02 Worker 敏感輸出判斷](../requirements/refactor/tickets/rf-02.md) | RF-00 | 完成 | rf-02 | 1afd585，集中八處檢查、合併重複測試。83ab237 Worker 型別、建置通過，244 通過、1 跳過。 |
| 2 | [RF-03 對話 Run 索引](../requirements/refactor/tickets/rf-03.md) | 第 1 批整合 | 完成 | rf-03 | 29c3c01，以可見 Run 建索引。a07fc14 補兩個 evidence 回應後瀏覽器歷程回歸通過。 |
| 2 | [RF-05 子案輪詢與切區](../requirements/refactor/tickets/rf-05.md) | 第 1 批整合 | 完成 | rf-05 | d407702，慢速 GET、切區、過期、權限、寫入競爭及合併後輪詢驗證通過。 |
| 3 | [RF-04 Corgi 派工分檔](../requirements/refactor/tickets/rf-04.md) | 第 2 批整合 | 完成 | rf-04 | e9a358b，38 個函式內容一致，精簡重複斷言。7087d06 隔離 PG Corgi 7/7、單元 11/11。 |
| 3 | [RF-06 Web API 領域拆分](../requirements/refactor/tickets/rf-06.md) | 第 2 批整合 | 完成 | rf-06 | 83cf93e，保留 api.ts 匯出。7087d06 Web 建置、API 76 項、訊息復原、輪詢及歷程瀏覽器測試通過。 |
| 4 | [RF-07 慢速派工與控制延遲](../requirements/refactor/tickets/rf-07.md) | RF-04 與第 3 批整合 | 完成 | rf-07 | 2c09d46、3d21058，循序與 1／2／4 名額隔離 race 試驗 200 組通過，零重送。保留正式循序版。 |
| 4 | [RF-08 完整歷史查詢成本](../requirements/refactor/tickets/rf-08.md) | RF-06 與第 3 批整合 | 完成 | rf-08 | 2453a94，3d21058 隔離 PostgreSQL 16.11 實測 810 筆，零失敗與逾時。保留現有摘要與全量契約。 |

## Agent 接入與委派執行

2026-12-19 [Corgi Go SDK v2](../../contracts/corgi-consumer-sdk-v2.md) 已改接母案診斷、子案管理、A2A 與回條驗簽。以本機 HTTP 替身驗證，實際 Gateway 仍待隔離驗收。以下批次紀錄屬先前版本。

[規格](../requirements/agent-access/spec.md) · [架構圖](../architecture/agent-access.md) · [目標契約](../../contracts/agent-access-v1.md) · [任務卡](../requirements/agent-access/tickets/README.md) · [驗收](../requirements/agent-access/acceptance.md) · [開工](../requirements/agent-access/pm-prompt.md) · [分工](delegation.md#agent-接入與委派執行)

| 批次 | 交付門檻 |
| --- | --- |
| 1 獨立部署 | AA-01 至 03 在無 Corgi 下建工作區、直連撰稿並驗證。AA-04 另交上游介面實證或逐項缺口，獨立路徑可先交付。**2026-12-17 已達門檻**：`scripts/test/agent-access/run.sh` 22/22（模擬模型、真實 Server／Manager／Worker／Chromium／PG），D1 已修；真實模型與 Web 瀏覽器實機未驗 |
| 2 外部接單 | AA-05 至 07 從外部主動連入，完成配對、受管瀏覽器接單、取消與重連。**2026-12-18 已達門檻**：QA-W2 真實堆疊（Bridge E2E 18 項，含真實 Claude Code CLI 一次與 MCP 接單嚴格斷言）；A2A 宿主為模擬，Web 實機未驗 |
| 3 委派試跑 | AA-08 至 10 在 Agent 主機檢查環境與站台，授權取得測試帳號，完成逐站登入與試跑。**2026-12-18 已達門檻**（隔離 PG＋真實 Chromium；agent_tool 登入跨堆疊端到端交 AA-15） |
| 4 正式驗證及 Corgi | AA-11 獨立驗收。AA-12、13 交付兩工作區不同子案、核准派工及證據，缺上游能力時分列受阻。**2026-12-18 已達門檻**：AA-11 完成；AA-12／13 以真實 Gateway 驗管理與派工，G1／G3／G4 受阻項明確拒絕 |
| 5 候選版本 | AA-14、15 移除舊路徑，兩種部署、所有入口及拒絕情境完成實測後交接。**2026-12-18 未完全達門檻**：舊路徑已移除、獨立部署實測通過、交接文件完成；全入口矩陣與混合部署仍待補測，Corgi 上游 G1–G4 受阻 |

| 批次 | 任務 | 前置 AA | 狀態 | Owner | 成果與實際驗證 |
| --- | --- | --- | --- | --- | --- |
| 設計 | AA-00 開工文件 | 無 | 完成 | Codex | 2026-12-17 規格、架構、契約、分工與驗收文件。未執行產品驗收。 |
| 1 | [AA-01 路由與資料基線](../requirements/agent-access/tickets/aa-01.md) | 無 | 完成 | Server 核心（Claude Sonnet 5.5） | 2026-12-17 單一 V1 新增 agent_* 等 18 表、啟動驗單一 V1 與 checksum、移除建區 dev-* 成員種子；agentaccess 兩級授權、預設複製、交易內路由快照、ApplyPolicy、DB 收據。隔離 PG 整合測試通過（agentaccess、assembly 全套）。舊 gateway_* 表留待 AA-14。 |
| 1 | [AA-02 直連模型與本地驗證](../requirements/agent-access/tickets/aa-02.md) | 01 | 完成 | 受管執行（Claude Sonnet 5.5） | modelchannel 支援 Responses／Chat Completions 與工具、端點核准、Probe；受管 author 准入、本地 Manager 領件、relay 注入金鑰（Worker 無 Key）、撤權取消。httptest 假模型與隔離 PG 整合通過，三引擎各一允許兩拒絕。真實模型未驗。 |
| 1 | [AA-03 來源管理與角色指派](../requirements/agent-access/tickets/aa-03.md) | 01 | 完成 | 全端管理（Claude Sonnet 5.5） | 全站／工作區來源、政策、指派 API（WithReceipt 冪等、ApplyPolicy、409）與 Web 頁；總指揮統一金鑰封存並接上 probe。httpapi 測試與真實 DB 定向整合通過，web build 通過。瀏覽器實機未驗。 |
| 1 | [AA-04 Go SDK v2 串接實證](../requirements/agent-access/tickets/aa-04.md) | 無 | 已改接，待實機驗收 | Corgi 整合 | 本機 HTTP 替身驗證分頁、別名、A2A 與回條。 |
| 2 | [AA-05 Bridge 身分與接單服務](../requirements/agent-access/tickets/aa-05.md) | 01、02 | 完成 | Server 接單（Claude Sonnet 5.5） | B/* 配對（一次性碼、限速、並發一次）、輪替、check-in、claim、租約三元組、心跳、tool／submit 收據、release、reconcile、撤銷；MCP 接單與 Bridge 共用候選稿套用與唯讀工具核心；外部撰稿租用受管瀏覽器席位（不綁 Corgi）。QA-W2 真實堆疊驗過。MCP 收據仍用 external_author_tool_calls（併入 delivery_receipts 需交易內收據介面，列殘留）。 |
| 2 | [AA-06 常駐轉接器與三種宿主介面](../requirements/agent-access/tickets/aa-06.md) | 05 | 完成 | Bridge（Claude Sonnet 5.5） | 常駐 Bridge、journal、MCP／A2A／CLI 三介面、登入元件接線。QA-W2 真實堆疊：配對、check-in、真實 Chromium 探測、claim→tool→submit、同碼併發僅一成功、輪替、離線恢復、回應遺失重送一次、取消後遲到提交 409、撤銷即停；A2A 用模擬宿主；CLI 以真實 Claude Code 2.1.351 一次成功。OpenClaw 未安裝。 |
| 2 | [AA-07 配對與接單監看](../requirements/agent-access/tickets/aa-07.md) | 03、05 | 完成 | Web 接單（Claude Sonnet 5.5） | 配對碼一次性顯示、個體清單與狀態、撤銷確認，欄位與 Server 一致；web build 通過，瀏覽器實機未驗。 |
| 3 | [AA-08 執行環境與站台探測](../requirements/agent-access/tickets/aa-08.md) | 05、06 | 完成 | 執行資格（Claude Sonnet 5.5） | 執行政策、探測挑戰、Bridge 真實 Chromium 目錄與站台檢查、ResolveRoute 與 Claim 探測閘門、檢查結果頁；隔離 PG 與 Bridge 41 項測試通過。Web 未實機。 |
| 3 | [AA-09 帳密模式與授權交付](../requirements/agent-access/tickets/aa-09.md) | 08 | 完成 | 登入與機密（Claude Sonnet 5.5） | managed／agent_tool／agent_direct 三模式、兩段式一次性交付、稽核、帳號模式頁；真實 PG＋Chromium 跨堆疊 T10 通過。 |
| 3 | [AA-10 委派探索與試跑](../requirements/agent-access/tickets/aa-10.md) | 08、09 | 完成 | Playwright 執行（Claude Sonnet 5.5） | 六階段委派試跑、本地批次執行器、範圍／取消／席位、試跑無發佈資格、repair 不降斷言；真實 PG 與 Chromium 測試通過。 |
| 4 | [AA-11 正式證據與發佈門檻](../requirements/agent-access/tickets/aa-11.md) | 10 | 完成 | 驗證與報告（Claude Sonnet 5.5） | validate 與 release_run 委派、Bridge 跑真實 Playwright bundle、核發時固定預期集合、隔離附件、受管複驗、completion hooks、人工發佈交易與拒絕矩陣（隔離 PG＋真實 Chromium）。Plan 批次整批發佈未完整端到端，交 AA-15。契約 §3 已同步。 |
| 4 | [AA-12 母案與子案管理](../requirements/agent-access/tickets/aa-12.md) | 01、03、04 | 已改接，待實機驗收 | Corgi 整合 | 母案診斷、子案冪等建立與查回、逐別名狀態、永久封存。 |
| 4 | [AA-13 Corgi 派工與節點](../requirements/agent-access/tickets/aa-13.md) | 11、12 | 已改接，待實機驗收 | Corgi 整合 | GetAgent 解析子案別名，A2A 送查取消，驗證 receipt/v1 後套用候選。 |
| 5 | [AA-14 移除舊派工與部署整合](../requirements/agent-access/tickets/aa-14.md) | 07、11、13 | 完成 | 清理與部署（Claude Sonnet 5.5，14a／14b） | 移除 Corgi 單軌 Gateway、六張 gateway_* 表與兩個舊欄位、舊 Workspace runtime UI；Manager 旗標改 WHIPPET_MANAGED_AUTHOR／WHIPPET_MANAGED_BROWSER（hello managedBrowser）；Corgi 部署變數全改選用；四映像乾淨建置、Bridge 打包與安裝文件、停派回收恢復演練 10/10、獨立部署 smoke 通過；P11 MCP 接單根因為測試腳本，已修並嚴格通過。全套 verify 綠。Linux 主機與混合部署未驗。 |
| 5 | [AA-15 全入口驗收與交接](../requirements/agent-access/tickets/aa-15.md) | 14 | 部分完成 | 整合 QA（Claude Sonnet 5.5） | 2026-12-18 `scripts/test/agent-access/acceptance.sh` 串接重跑：run.sh 22/22、bridge-run 全過（MCP 接單嚴格斷言、真實 Claude Code 一次）、部署演練 10/10、定向整合測試。逐案結果與缺口見[交接文件](handoff/2026-12-18-agent-access.md)。未驗：全入口 Harness 橫向矩陣、agent_tool 登入端到端、Plan 批次含新 Module 整批發佈、T16 Linux／跨主機／WebRTC／窄畫面；真實模型端點未提供。T05／T14／T15 受 Corgi G1–G4 阻擋。 |

## Corgi 消費端 SDK 遷移

舊 CS-00 為 2026-12-13 的設計紀錄。原 CS-01 至 CS-08 已由上方 AA 計畫取代，不再依舊卡派工。[原規格](../requirements/corgi-consumer-sdk/spec.md)保留供差異查核。

## QA 測試流程與執行可靠性

[隔離驗收交接（2026-12-12）](handoff/2026-12-12-qa-workflow.md)整理版本、證據和回退方式。從 W1-06 真實基準接續，放行判定見本節任務表。

[規格](../requirements/qa-workflow/spec.md) · [系統設計](../architecture/qa-workflow.md) · [任務卡](../requirements/qa-workflow/tickets/README.md) · [驗收](../requirements/qa-workflow/acceptance.md) · [開工交接](../requirements/qa-workflow/pm-prompt.md) · [分工](delegation.md#qa-測試流程與執行可靠性)

**2026-12-12**　Lab 首次試行完成，修正 `4aeb857`，證據見下方 NX-4 Lab 試行與[歷史基線](../requirements/qa-workflow/acceptance.md)。首批以 Whippet `dc85b4d`、Corgi `cad6d7e` 為基準。共同介面採系統設計第二至四節的收據、存取權、錯誤分類與快照規則，證據採驗收矩陣「每輪證據範本」。準備隔離 PostgreSQL、Docker、Go、Node，真實整合另需測試 Workspace、Corgi、模型、Manager 及 Worker。

W1 交付可恢復的受理與派工，W2 交付兩次主要決策的 QA 流程，W3 交付真實案例及放行報告。舊表 NX-3、NX-4 保留先前環境與受阻紀錄，本輪由 W2-06、W3-02 至 W3-04 接續相關驗收。單一 Lab 案例不代表整組已通過。

| 任務 | 狀態與承接者 | 前置 | 完成條件 |
| --- | --- | --- | --- |
| [W1-01](../requirements/qa-workflow/tickets/w1-01.md) 非同步訊息受理 | 完成 · qa-w1-01（隔離驗證） | — | 兩入口各 30 筆、慢回、兩分頁競態、撤權、重啟及拒絕路由，核對 Run 數量。 |
| [W1-02](../requirements/qa-workflow/tickets/w1-02.md) 結果對帳與原案例復原 | 隔離通過 · qa-w1-02（E11/E12 部分） | W1-01 | E11、E12 在原案例恢復，雙擊無重複、過期快照拒絕、容量 1 不早釋放。 |
| [W1-03](../requirements/qa-workflow/tickets/w1-03.md) 模型輸出與預算保護 | 隔離通過 · qa-w1-03 | — | 錯後成功、連錯、無剩餘額度、已執行工具不重播，受管及 MCP 各入口附結果。 |
| [W1-04](../requirements/qa-workflow/tickets/w1-04.md) Corgi 排程效能與租約 | 隔離通過 · qa-w1-04（真實環境受阻） | — | 正常壓力無逾期，撤權有效，跨專案不飢餓；E12、R1–R8 交由整合者重跑。 |
| [W1-05](../requirements/qa-workflow/tickets/w1-05.md) Lab 部署與健康檢查 | 隔離通過 · qa-w1-05（Lab 未部署） | — | 連續部署兩次不清庫或重發 Key，錯庫拒絕，斷開 Provider 能定位且正式 Run 可用。 |
| [W1-06](../requirements/qa-workflow/tickets/w1-06.md) 真實驗收基準 | 受阻 · qa-w1-06（已凍結基準） | — | 現行 E01、E10 各一筆，E11/E12 可重現；不以 DB 填值或假模型作真實通過。 |
| [W2-01](../requirements/qa-workflow/tickets/w2-01.md) QA 對話互動原型 | 完成 · qa-w2-01（原型） | — | E01 兩次主要決策，E10 不引導改預期，E12 不顯示危險重跑。 |
| [W2-02](../requirements/qa-workflow/tickets/w2-02.md) 對話工作區整合 | 隔離通過 · qa-w2-02 | W2-01,W1-01 | 重整、切換案例及延遲回應不串案；相似、澄清、取消及鍵盤送出通過。 |
| [W2-03](../requirements/qa-workflow/tickets/w2-03.md) 自動推進及驗收摘要 | 隔離通過 · qa-w2-03（定位修復限人工） | W1-02,W1-03 | 關頁仍完成，手動與自動競態只建一次，摘要失敗不重跑網站，舊結果不能發佈。 |
| [W2-04](../requirements/qa-workflow/tickets/w2-04.md) 進度與錯誤復原介面 | 隔離通過 · qa-w2-04 | W2-02,W2-03 | E09–E12、取消與回收中、過期確認、離線重連；未知狀態禁止派工。 |
| [W2-05](../requirements/qa-workflow/tickets/w2-05.md) QA 用語與進階資訊 | 隔離通過 · qa-w2-05 | W2-04 | 一般路徑不用解讀內部名詞；窄畫面、鍵盤、狀態宣告、Chromium 與 WebKit 控制項高度通過。 |
| [W2-06](../requirements/qa-workflow/tickets/w2-06.md) 一般 QA 全流程走查 | 自動化通過 · qa-w2-06（真人受阻） | W2-05,W1-04,W1-05,W1-06 | E01、E10–E12、兩次決策及人工操作次數；真人與自動化結果分列。 |
| [W3-01](../requirements/qa-workflow/tickets/w3-01.md) 擴充晴日小舖 | 完成 · qa-w3-01（站點） | W1-06 | 分別驗證 E02–E10 預期值、錯價及去重，無真實付款或真實個資。 |
| [W3-02](../requirements/qa-workflow/tickets/w3-02.md) E01 至 E12 正式驗收 | 受阻 · 缺獨立模型與跨主機環境 | W3-01,W2-06 | 連續 5/5，負向皆正確拒絕，保留每次失敗及重測紀錄。 |
| [W3-03](../requirements/qa-workflow/tickets/w3-03.md) 黃金題真實模型驗收 | 受阻 · 缺專屬 manifest 與 session | W2-06 | 分列 PASS、FAIL、UNVERIFIED 與受阻，無改題、降門檻或把離線當 live。 |
| [W3-04](../requirements/qa-workflow/tickets/w3-04.md) 客製報告驗收 | 受阻 · 缺單一 Test 專用設定與證據 | W2-06 | 十二項逐項核對預覽、證據、拒絕與發佈條件，不沿用 SQL 合成成功結果。 |
| [W3-05](../requirements/qa-workflow/tickets/w3-05.md) 試行總驗收與交接 | 未放行 · 待 W3-02 至 04 | W3-02,W3-03,W3-04 | 每項有判定及可查證據；阻擋項未清不得宣告整體通過。 |

### 首批隔離驗證（2026-12-12）

- **批次範圍**　W1 隔離整合候選 `9532222`，產品映像來源 `76552ae`，其後只改驗收程式與契約。測試用 PostgreSQL 16.16 與 Flyway 13.13.0，Server build、integration vet、專屬 TEST_DATABASE_URL 的 integration race 單序列測試皆通過，assembly 116.270 秒，確認有建庫及執行。Web build 通過。以下相對證據路徑以 `deploy/.local/qa-workflow/first/` 為根，僅存於本機。
- **R1**　`5137365`、`6b572cf`。PostgreSQL 16.16、Flyway、Chromium 及正式 Web API，意圖與路由使用隔離替身。舊版服務層等候 15.036 秒。新版兩入口各 30 筆，測試與訪談 p95 分別 17.2、8.8 毫秒，60 個不同 Run。遺失回應、查詢暫時 404、同鍵原文重送及重整接續後，15 秒意圖逾時令收據失敗，未建立 Run。另驗同鍵競態、撤權、重啟、相似、澄清、拒絕、取消、限流和安全重試。可用專屬 TEST_DATABASE_URL 搭配 `go -C services/server test -tags=integration,receiptbrowser -count=1 -run TestWebReceiptLatency -v ./internal/server/assembly` 重現。
- **R2**　`7a5e9b4`。隔離 PostgreSQL 與模擬 Corgi，模組及整體重驗同鍵競態只建立一筆。整體原 Run `28388e47-c18d-42df-9d99-5e6fa9f69b79` 維持取消，保留舊證據，新 Run `94e5447e-3522-45f6-a06b-988223727efd`。使用者取消、未知原因、缺件及過期皆拒絕。容量 1 在回收與結算前不放行第二筆。Chromium 合成回覆測得取消零寫入、確認一次 POST。證據 `recovery.log`、`revalidate/`，ID 屬隔離測試，非持久化服務。E11/E12 真實斷線矩陣尚未跑完。
- **R3**　`538d324`。Worker 專項 15/15，受管引擎和 bridge 回歸 243 通過、3 失敗、1 略過。基準同樣失敗於技能提示、客製報告 strict 與 M109 觀測事件。`9a0847a` 對齊實際引用的 recipe、巢狀選填欄位與診斷入口，開啟本機瀏覽器測試後 247/247，見 `/private/tmp/w103-tests.ZPdb8z/full.log`。MCP 互動與外部接單在隔離 PostgreSQL 驗證，未涵蓋真實模型與跨主機發佈。證據 `/private/tmp/w103.PYizin/{target,full,mcp}.log`。
- **R4**　Corgi 獨立分支 `qa/w1-04` 的 `c3131cd`。JIT 開啟時心跳 p95 由 95.449 降至 57.019 ms，停用時由 93.059 降至 67.251 ms。兩租戶隔離已測。證據 `/private/tmp/corgi-w104.rrLF8P/summary.txt`。未切換共用 Corgi，需獨立 Project 與核准目標驗 E12。
- **R3／R4 入口**　以本機 Corgi、TLS Manager、Docker Worker 和合成模型測試。builtin、Vercel、Pi 均通過授權撰稿及正式驗證，檢查跨工作區拒絕。builtin 範例 Run `c450e294-5cbb-4127-a01a-f4b7fa5dfe54`，task （固定前綴 `task-`，識別值 `n1nAHlIshwr31wiUz4hg6-HET0v0YT3yOk6OBjuCCak`）。MCP 互動跨 Token 拒絕與回收、接單重啟接續與過期提交拒絕見 `gw-mcp.log`。首輪輪替後等待退避逾時見 `gw1.log`，分段重測發現暫停 Project 後新建請求依契約遭 503 拒絕，見 `gw-fault.log`。改為等本地與遠端均回收再注入，核對已知停用時不建立新 Run。整合重跑 `gw-w1-final.log` 完成。401、403 需重設鍵版本，以原鍵續送，429 遵守 10 秒，另一 Project 可用。426、502 降級長輪詢，代理記錄一次連線重設，MCP 仍接續成功。逐入口預算耗盡、網頁擴權及真實端到端拒絕矩陣仍未完整。
- **R5**　`1cc038f` 完成離線工具、專屬空庫連續部署、還原、憑證輪替與錯庫拒絕。修正非 root Worker 檔案權限後，離線成功及故意失敗皆有報告。Provider 斷線用 TLS 替身，尚未實測跨服務中斷。證據 `/private/tmp/w105.BHhVsD/worker-retry.log`。新版 V1 僅可部署至新庫，保留原服務、庫、金鑰和報告供回退，不修補舊庫 checksum。
- **R5 整合**　`76552ae` 空庫離線包 `/private/tmp/whippet-qa-dc85/w1-bundle`，linux/arm64。兩次部署保留標記與報告，HTTPS、還原、管理金鑰輪替、回退、錯庫與 V1 不符拒絕均通過。無網路 Worker 跑真實失敗斷言取得 ZIP、MD、PNG，成功無 trace。證據 `manifest.json`、`w1-deploy.log`、`w1-worker.log`。隔離網路已移除，共用 Lab 未變更。
- **R5／R8**　`45dad37` 的本機 Worker 手動入口 E01 成功、E10 預期 NT$120 實際 NT$100，保留失敗 HTML。E11 用替身 runtime、E12 用 HTTP 故障端點。未取得本輪專屬模型、Workspace、跨主機 Manager 與 Corgi task，不能計入正式連勝。證據保存在本機 `deploy/.local/qa-workflow/first/`，含 `round-2tv8xp/{E01,E10}/output/report.html`、`faults-yWoNwZ/`、`browser-client.log`。黃金題定義通過，離線回放 43/43，真實評分仍待執行。
- **R6／R8**　`fef07b4` 原型 Chromium、WebKit 寬 1280／390 px，同列控制項 44 px。站點 `86bddae` 保留 v1，v2 首輪 E04、05、06、08 修正後重測通過，未驗正式平台。W2-02 接續正式對話，R2、R7 依復原與自動摘要交付另驗。

### 第二批隔離驗證（2026-12-12）

本機證據以 `deploy/.local/qa-workflow/second/` 為根。第一批 `d00ee65` 已合入 feature 分支，真實試行仍受阻。

- **R1／R2／R8**　`3f8d8d1` 重跑 v1。Worker manual E01 成功，E10 原預期 120、實際 100，失敗 Run `bd54f212-fb9e-4d70-a193-1d93ce5bb38f`。見 `round-V8Nq0r/{E01,E10}/output/report.html`。E11 三個斷點及 E12 五種故障在本機替身重測通過，見 `faults-OVrR62/`。正式 Corgi 租約過期實驗待驗。
- **R3／R4**　`2db7230` 以合成 Provider、Chromium、runAuthor 逐一進入 builtin、Vercel、Pi。每個引擎均驗工具預算耗盡、直接越界與網頁誘導，未授權站點請求數均為零。MCP `d339ab4` 先誤判內部錯誤碼，依 session 對外契約改驗 tool_unavailable、原租約可用及零請求。接單拒絕跨 Workspace 提交與代發佈，未新增版本，合法提交與正式驗證成功。見 `gw-denials.log`、`gw-scope.log`。使用第一批 Server、Manager、Worker 與 Corgi `c3131cd`，非 live。
- **R6**　`86bf5be` 正式 Web 以合成 API 回覆測試，Chromium／WebKit 寬 1280、390 均通過，控制項 44 px。見 `test-085139.log`、`publish-settle.log`、`stage-retry.log`。
- **R7**　`abc9d3e` 首輪 Use Case 誤用單一 Test 的客製報告入口，修正為拒絕衝突且不擴大權限。八組自動摘要、單步、競態、補漏、預算、證據與撤權情境通過，見 `w203-76552a-{integration,final}.log`。兩次摘要請求分配給首次和人工重試各 90 秒，無用量收據扣足該次配額。沒有可證明僅定位變更的結構化證據時保留人工修復。Server 整合測試 assembly 118.772 秒。
- **R2／R7**　`bb6573b` 綁定派工時的 Worker 映像，異動或原有版本資訊消失拒絕舊證據。新舊均無版本的舊版 Manager 仍相容，無法辨識其映像是否更換。隔離 PostgreSQL 17 測試發現舊摘要所引用候選消失回 404，`8ae059d` 改為授權後回 409，PostgreSQL 16 的四項競態測試確認未寫入版本。見 `verified.log`、`final.log`、`stale.log`。新版 V1 必須另建空庫，第一批映像不可配第二批 schema。
- **R2／R6**　`3c44ca1` 對話與進階 Plan 共用可用動作。Chromium、WebKit 模擬 API 的 E09–E12、未知狀態、撤權、重連及過期確認通過，另驗發佈 6 項。步驟重試並行首輪一筆等候頁面載入逾時，保留原紀錄，單跑 200 寬窄畫面通過。見 `w204/{chat,publish,retry,retry-200}.log`。
- **R3／R4／R7**　`08a63a8` 新 V1、Server 及 Manager 再接 Corgi `c3131cd`、Docker Worker 與合成模型。三個受管引擎、MCP、金鑰輪替、暫停、限流、長輪詢及恢復通過。降級時本機代理記錄一次連線重設，後續 MCP 正常結算。Run `28afd26b-33c8-43c3-8d27-dd9730a6c426` 對應 （固定前綴 `task-`，識別值 `A_WQRpzIgvFSfIe0OXTs7a2kuwNDz7MYMLuvr0EIDGs`）。見 `gw-w2-image.log`，專屬資料卷與網路已移除。
- **R1／R5**　凍結 `fef41c6`。Server build、integration vet、專用 PostgreSQL 16 integration race 通過，assembly 136.615 秒。Chromium 真實 API 的測試及設定訊息各 30 筆，p95 20.6／15.9 ms，60 個相異 Run。遺失回應、同鍵重送與重整後在 17.097 秒取得 15 秒意圖逾時的失敗收據，request `6576f890-fc89-4749-a080-61b970ffbdb9` 無 Run。見 `w2-final-server.log`、`w2-receipt.log`。以 `/private/tmp/whippet-qa-dc85/w2-bundle` 另建空庫，連續部署兩次保留報告、還原、金鑰輪替、回退及拒絕錯庫、V1 不符均通過。見 `manifest.json`、`w2-deploy.log`。
- **R6**　`fef41c6` 登入、篩選、操作列在 Chromium／WebKit 寬 1280 和 390 均為 44 px。發佈後唯讀腳本移入進階區，原測試定位失敗，修正後以鍵盤展開核對內容。另驗對話、歷程、客製報告介面及步驟重試。見 `w205/{5,6}/`。未驗實機讀屏，剪貼簿採模擬。
- **R6／R8**　`73bcae9` 對 `fef41c6` 的靜態 Web 以合成 API 走查，管理員與 QA 分開，無 SQL 或直接 API 代點。首輪因合成摘要缺欄位、錯價文字落在收合區等失敗。修正腳本後 21/21 通過。Chromium 與 WebKit 的 E01 均兩次主要決策，含檢閱報告與重開分頁，桌機 8 次點擊、窄版 10 次，各 6 次按鍵。受理後、製作中、待發佈重整可恢復，關頁另開需從清單選原案。Chromium 另驗遺失回覆、權限異動、E10–E12 等。見 `w206/whippet-w206-round-f9AF7G/operations.tsv`、逐案 JSON 與截圖。真人走查與提示次數未驗。

### 第三批試行門檻（2026-12-12）

- **W3-01**　`86bddae` 合入 `1d1a982`。原始站點輪次保留在 `deploy/.local/qa-workflow/site/`。同一來源 `v2-a4GpeQ` 用 Chromium 跑 E01–E10 站點檢查均符合預期，包含 E10 故意錯價。此層沒有平台 Run 或 Corgi task。
- **W3-02**　正式 E01 未執行，連勝 0/5。E02、E03、E04、E05、E06、E07、E08、E09、E10 僅站點或隔離證據；E11、E12 僅替身及局部整合。缺核准的獨立 Workspace、Corgi Project、模型預算、跨主機 Manager／Worker 與真人 QA。先確認環境後以五個全新 Workspace 逐輪驗證六條斷言，保留每輪報告。
- **W3-03**　G01–G14 各題均 BLOCKED，實測 0/14。定義與離線回放 43/43 僅驗評分器。待提供 19087 專用 manifest 與 0600 session。
- **W3-04**　單一 Test 的 R1–R7、builtin、Vercel、Pi、MCP 互動、MCP 接單各項均 BLOCKED，實測 0/12。缺獨立 REPORT_CONFIG、三個核准目標、R5 故障條件與真實 draft/validate 證據。不能以 Use Case 或 SQL 代填。
- **W3-05**　真人走查與三組正式驗收均未完成，維持不放行。由整合者依驗收矩陣重核。部署使用第二批封裝、全新空庫與獨立金鑰。回退使用原服務及配對的庫、金鑰和報告，勿覆寫舊 Lab 或修改 Flyway checksum。本次隔離驗收未合回 develop。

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

以下為 2026-12-11 第 1 波紀錄。接續工作請查對應專題的狀態與驗收缺口。

[第 1 波交接與下一位 PM 的 Prompt](../requirements/next-steps/pm-prompt.md)（前一輪：[單軌收斂結案交接](../requirements/single-track-consolidation/pm-prompt.md)）。開工時在本表登記承接者。第 1 波（2026-12-11）整合分支 `ops/next-steps` 已合併至 `develop`（`ca0cf30`）並刪除。

| 任務 | 狀態 | 依賴 | 完成條件 |
| --- | --- | --- | --- |
| NX-1 Compose 全堆疊部署驗證 | 完成（2026-12-11，Herdr Codex GPT-6.2-Sol ultra `nx1-compose`，`869f549`／`accfe07`／`ed17e3a`，整合 `d6f07b2`） | — | 從原始碼 `--no-cache` 建置四張映像；`migrate` 成功後 Server／Web 才啟動；正式 profile 種子 0 筆、local 有種子（SQL 核對）；Server 拒絕 Flyway 版本 999／NULL；種子失敗會擋住 Server／Web。Web 同源 API 跑成功與斷言失敗各一筆正式 Run（`b9117d16`、`6a0b2194`），報告 HTTP 200。修正：local 嚴格等待 `seed-local`、專案名與映像標籤去里程碑化（`whippet`／`:local`）、刪 `VITE_USE_MOCK` 與舊 AI Compose、未設定 Corgi 時先回 `gateway_unavailable` 再呼叫意圖分類。 |
| NX-2 本地純 Playwright 路徑實機補驗 | 完成（2026-12-11，Herdr Codex GPT-6.2-Sol ultra `nx2-playwright`，`88bf70b`／`7d94be7`，整合 `3cbd088`） | — | 真實 Manager＋Docker Worker：retest `1d656b21`、inspection `e59f62f1`（失敗例 `d030047e`）、登入驗證 `aa423a32`（未確認範圍回 409）、custom report 預覽 `48e8d740`，含冪等、重排與重拍。黃金任務定義 14/14、離線回放 43/43；live 請求改帶 QA session。`custom-report-acceptance.py`（0/11/1）與黃金 live 題 G01–G14 都需要 Corgi 與真實模型，移到 NX-4。[實測](../guides/agent-gateway-integration.md) |
| NX-3 Web 人工走查 | 受阻（2026-12-11：Chrome 擴充功能未連線；使用者決定先收尾） | NX-1 | 真實 Chrome 走完登入、全站管理、設定提案、撰稿、驗證、發佈、正式 Run 報告、MCP Token。依 README 啟動 local 堆疊（`http://localhost:18080`）。 |
| NX-4 測試 Workspace 試行 | 受阻（2026-12-11：本機沒有真實模型供應商 Key；正式 Key 須由使用者在 Corgi 管理台輸入；使用者決定先收尾） | NX-1 | 使用者指定本機 Compose 清庫重建，接本機 `../corgi`（`b7d7d9b`，相對 `7f273b2` 只改文件）。設定 Corgi Project、Key 與目標，從正常入口完成撰稿與驗證並記錄 ID；一併重跑 `custom-report-acceptance.py` 與黃金 live 題。 |
| NX-5 測試技術債 | 完成（2026-12-11，Herdr Codex GPT-6.2-Astra low `nx5-test-debt`，`1245929`／`6579d09`，整合 `8c6d894`；總指揮 `3a4c5b4`） | — | `go vet`（含 integration）零警告；8 個里程碑檔與 Worker 範例依行為更名，斷言不變。Manager `-race` 下 14 MiB 回應超過 2 秒等待，等待上限放寬到 10 秒（只偵測卡住）。殘留：Manager 仍有 `TestM10*`／`TestM106*`／`TestM109*` 等函式名，以及 `m12*` build tag。`1245929` 尾註誤寫為 `GPT-6`，未改寫歷史。 |
| NX-4 Lab 試行 | 完成（2026-12-12，Codex 總指揮） | NX-1 | Lab 共用 PostgreSQL 的 Whippet 專用庫重建為 Flyway V1，起始 Workspace／Test／Run 各 0 筆。Corgi `cad6d7e` 已發布撰稿及驗證 Agent，訪客網站提案重試後套用為 revision 2。QA 新建 Use Case 遇到空標籤造成列表錯誤，`4aeb857` 已修正，隔離 PostgreSQL 的建立與列表 HTTP 回歸通過。首次驗證遇到 Corgi 租約逾時取消，針對 Lab 的 app_corgi 角色及同名資料庫停用 JIT。QA 從 Web 重新新增「柳橙氣泡飲加購與金額驗證」並以中文描述需求，AI 規劃、撰稿、模組與整體驗證、摘要共 5 筆 Corgi 任務皆成功。撰稿 Run `69c2bf0d-3f47-4718-9f67-0baea1605439` 對應 （固定前綴 `task-`，識別值 `qNHowDBJoRbibaYrsCbSRY0RDLqM71daL8BvO-dIRws`）。整批確認發佈 revision 2，驗證 `3235054b-de5c-4674-9957-cbc08a281ad7`、正式 Run `b94af285-c90d-4fad-bf72-1fb6e2a3a4b5` 報告 HTTP 200，Chromium 1 通過、0 失敗。此案例不涵蓋黃金題及客製報告。 |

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
| CST-5 端到端整合驗收、文件回填與合併（Ticket 05） | 完成（2026-12-10） | CST-3、CST-4 | Corgi `7f273b2` 真實 A1–A6 smoke 通過（原始紀錄見 `git show 7dcf2e7:docs/guides/agent-gateway-integration.md`）。修正 migration 057 新增欄位的歷史快照斷言（`72540b8`）後，完整 PostgreSQL integration/race 通過。已合併至本機 develop 並完成清理。 |

開發與整合驗收已結案。測試 Workspace 的部署與驗證步驟見 PM 試行交接。

## 現行能力摘要

Whippet 管理 Workspace、成員、測試帳號與受管 Manager。測試與 Module 經草稿驗證及人工發佈後可執行並查看報告。工作區依角色選用直連模型、外部 Agent 或 Corgi。Whippet 負責 MCP 授權、腳本驗證與執行資源回收。
