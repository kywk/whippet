# 實作計畫

唯一進度來源，只列未完成項目與近期成果。產品行為見 [SPEC.md](../../SPEC.md)，已結案專題與逐批證據見[實作歷史](history.md)。

## 近期成果

### 2026-12-30 介面、測試與相依套件檢視

完成 · Claude Opus 5.6 · 分支 `chore/quality-1230`

- **修正**：工作區設有測試範圍或測試帳號時，互動 Agent 的瀏覽器不會出現在 session 清單，也無法監看。現與憑證檢查採用同一份範圍比對。
- **Web**：共用步驟庫可連到引用的測試，統一「工作區」「共用步驟」用語，修正並排卡片內距、標題焦點框與搜尋提示截斷。閒置時預載測試畫面，靜態資源改送預先壓縮檔。首次下載量隨 React 19.3 由 132.7 增為 140.4 kB（gzip）。
- **驗證一致性**：Server、Manager、Worker 共用一份工具參數案例。Server 因此變嚴，拒絕超出 ±(2⁵³−1) 的整數與超過 16 層的巢狀參數。
- **結構**：拆分 Plan 對話流程與續作、工具參數驗證、Manager 媒體連線共五個函式，行為不變。移除已失效的登入驗收腳本。
- **套件**：Go 1.27.5、React 19.3、TypeScript 7.1、Playwright 1.66.1、Node 26 映像、PostgreSQL 16.16、Flyway 13.15。Worker 與 Agent Bridge 需要 Node.js 22.19 以上。
- **測試**：Server 整合 390 通過、4 略過，Worker 321 通過、10 略過，Agent Bridge 76 通過，Web 16 項通過。以新映像在隔離 Compose 執行種子測試，成功與刻意失敗案例的結果及報告皆正確。
- **文件**：新增[路由索引](../../contracts/http-routes.md)並由單元測試核對，SPEC 補上重做時的細節來源，DESIGN 升為 1.3.5。
- **未驗證**：真實模型與租戶、Linux 沙箱案例、升級後映像的元件與授權盤點。未部署。

### 2026-12-29 全面品質檢視

完成 · Claude Opus 5.6 · 分支 `chore/quality-1229`

- **Web**：網址可分享並支援上一頁、下一頁，輪詢不再造成無謂重繪，React 拆成獨立檔。首次造訪的下載量不變（gzip 約 118 kB），之後每次改版只需重新下載 58 kB。全部寬度通過 axe WCAG 2.2 AA。
- **Server**：nginx 壓縮 API JSON，實測 16.1 kB 降為 0.9 kB，SSE 維持即時。拆分撰稿完成與計畫續作，移除只有測試使用的程式。
- **測試**：Worker 套件由 19 項失敗修復為 305 通過、10 略過。恢復先前無法執行的 Worker bridge 整合測試。Web 以 `npm test` 一次執行 15 項檢查。Server 整合 238 通過、1 略過。
- **文件**：新增根目錄 SPEC.md，DESIGN.md 升為 1.1.0 並以測試核對 token。
- **未驗證**：真實模型與租戶、Linux 沙箱案例、Safari／WebKit。未部署。

待產品決定：

- **修復凍結範圍**：驗證失敗且無法證明是定位或語法問題時，Worker 與 Server 會拒絕所有 AI 腳本修改，QA 明確要求調整時也一樣。需決定是否為人工要求開放例外。
- **續作來源**：受管模型留下的 Module 檢查點，若工作區在續作前改派外部來源，續作會轉到新來源。這與「更換設定只影響新工作」是否衝突，尚待確認。現行行為未改。
- **完整歷程查詢**：未帶 `view` 的 `GET run-activity` 沒有筆數上限，20 萬筆 Run 時回應約 52 MB。為相容保留，可另訂淘汰時程。

## 外部 AI 互動入口 XA

[規格](../requirements/external-ai/spec.md) · [任務卡](../requirements/external-ai/tickets/README.md) · [交接](handoff/2026-12-27-external-ai-rollout.md) · [完成紀錄](history.md#外部-ai-互動入口-xa) · [議題 #1](https://github.com/kywk/whippet/issues/1)

XA-01、03、04、05、07 已完成本機整合，預設關閉。

| 任務 | 狀態 | 剩餘工作 |
| --- | --- | --- |
| XA-02 企業整合 | 受阻 | 未取得核准的 M365 測試租戶，真實登入與上架待驗 |
| XA-06 整合 QA | 受阻 | 待租戶、企業 IdP、試行工作區、HTTPS、套件權限及計量，重跑 A0～A6、A8、成本與關閉演練 |
| XA-08 試行放量 | 受阻 | 待 XA-02、XA-06。核准後從測試環境部署開始 |

## Rudy 通訊遷移

Server 已使用 Rudy v0.2.0，見[完成紀錄](history.md#rudy-通訊遷移)。受阻：一般推論與工具測試保留原限制，待隔離 LLM Gateway 驗證別名上限及 fitContext。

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

## Agent 接入與委派執行

[規格](../requirements/agent-access/spec.md) · [任務卡](../requirements/agent-access/tickets/README.md) · [交接](handoff/2026-12-18-agent-access.md) · [完成紀錄](history.md#agent-接入與委派執行)

AA-01 至 AA-03、AA-05 至 AA-11、AA-14 已完成。

| 任務 | 狀態 | 剩餘工作 |
| --- | --- | --- |
| AA-04、12、13 Corgi SDK、子案與派工 | 進行中 | 已改接新 SDK，待實際 Gateway 隔離驗收 |
| AA-15 全入口驗收 | 進行中 | 全入口 Harness 矩陣、混合部署、`agent_tool` 登入端到端與 Web 實機 |

## QA 測試流程與執行可靠性

[規格](../requirements/qa-workflow/spec.md) · [任務卡](../requirements/qa-workflow/tickets/README.md) · [驗收](../requirements/qa-workflow/acceptance.md) · [交接](handoff/2026-12-12-qa-workflow.md) · [完成紀錄](history.md#qa-測試流程與執行可靠性)

W1、W2 已在隔離環境通過，尚未放行。

| 任務 | 狀態 | 剩餘工作 |
| --- | --- | --- |
| W1-04、W1-05 | 受阻 | Corgi 真實排程與租約過期、Lab 連續部署 |
| W1-06 真實驗收基準 | 受阻 | E01、E10 各一筆真實紀錄 |
| W2-06 一般 QA 走查 | 受阻 | 真人走查，自動化已通過 |
| W3-02 E01 至 E12 | 受阻 | 缺獨立模型與跨主機環境 |
| W3-03 黃金題 | 受阻 | 缺專屬 manifest 與 session |
| W3-04 客製報告 | 受阻 | 缺單一 Test 專用設定與證據 |
| W3-05 放行 | 待辦 | 待 W3-02 至 W3-04 |

NX-3、NX-4 的剩餘走查由 W2-06、W3-02 至 W3-04 接續，原紀錄見[歷史](history.md#下一步)。

## 部署驗證

工作台效能版與 Corgi stop/v1 的實站派工、多人併發待驗，見[工作台紀錄](history.md#工作台體驗與效能)與[交接](handoff/2026-12-23-corgi-stop.md)。
