# Whippet QA 隔離驗收交接｜2026-12-12（台北）

**接手從 W1-06 真實基準開始。** 本輪交付隔離驗收，尚未放行。共用 Lab 保持原狀，交接分支尚未合回 develop。請先看[實作計畫](../implementation.md#qa-測試流程與執行可靠性)的最新判定，再依[分工](../delegation.md#qa-測試流程與執行可靠性)載入當輪任務卡。本頁只記錄交接當日的版本、證據與接續順序。

## 版本與部署邊界

- Whippet 在 `feature/qa-workflow`，交接基準 `6935eec`。W1 整合 `d00ee65`、W2 整合 `73bcae9`、W3-01 站點 `1d1a982`。第二批產品封裝來源為 `fef41c6`，本機暫存於 `/private/tmp/whippet-qa-dc85/w2-bundle`（linux/arm64）。使用前比對 manifest 與映像，暫存失效時依[部署規格](../../requirements/qa-workflow/operations.md)重建。
- Corgi 另在 `qa/w1-04` 的 `c3131cd`，工作目錄為 `~/workspace/worktrees/corgi/qa-w1-04`。尚未切換共用 Corgi。JIT 開啟時隔離心跳 p95 從 95.449 降至 57.019 ms，跨主機租約仍待驗。
- 新 V1 需全新空庫與獨立金鑰。隔離環境連續部署兩次保留報告，備份還原、管理金鑰輪替和回退成功，錯庫與 V1 不符均遭拒。回退時一併切回原服務、配對的資料庫、金鑰及報告，勿清庫、改 Flyway checksum 或混用兩批映像。見[升級與復原](../../requirements/qa-workflow/operations.md#升級與復原)。

## 從哪裡查證

下表相對路徑以本機 `deploy/.local/qa-workflow/second/` 為根。資料卷與測試網路已移除，識別碼供查閱紀錄。換機後需取得遮蔽過的證據或另開新輪，保留原失敗紀錄。

| 驗收重點 | 實際觀察 | 證據 |
| --- | --- | --- |
| R1 受理 | 真實 Web API 搭配意圖替身，兩入口各 30 筆，p95 為 20.6／15.9 ms，共 60 個 Run。另模擬回應遺失、同鍵原文重送與重整，15 秒意圖逾時後於 17.097 秒取得失敗收據，未建 Run。 | `w2-receipt.log`，request `6576f890-fc89-4749-a080-61b970ffbdb9` |
| R2 安全重驗 | 舊 Run 維持取消且保留證據，同鍵競態僅建一筆新 Run。 | `../first/recovery.log`、`../first/revalidate/` |
| R3、R4 入口 | 合成模型搭配本機 Corgi、TLS Manager、Docker Worker。builtin、Vercel、Pi 驗預算、越界及網頁誘導拒絕。MCP 互動與接單驗合法提交、跨權限拒絕與重啟接續。 | `gw-w2-image.log`、`gw-denials.log`、`gw-scope.log` |
| R5 建置與部署 | Server 建置、整合 vet、專屬 PostgreSQL 16 race 單序列測試通過。Web 建置通過，先建 Worker 再測 Manager。 | `w2-final-server.log`、`w2-deploy.log`、`manifest.json` |
| R6、R7 QA 操作 | 合成 API 的瀏覽器走查 21/21，E01 兩次主要決策。Chromium、WebKit 寬 1280／390 px 同列控制項 44 px。重整接續，關頁另開須從清單選原案。摘要重試不重跑站點。 | `w206/whippet-w206-round-f9AF7G/operations.tsv`、`w203-76552a-final.log` |
| R8 案例 | Worker 手動入口 E01 成功，E10 刻意錯價，預期 120、實際 100，失敗報告可讀。E11、E12 使用替身。v2 站點 E01–E10 已核對，站點檢查不計平台連勝。 | `round-V8Nq0r/E10/output/report.html`、`faults-OVrR62/`、`../site/v2-a4GpeQ/` |

- 安全重驗由 `28388e47-c18d-42df-9d99-5e6fa9f69b79` 產生 `94e5447e-3522-45f6-a06b-988223727efd`。E10 失敗 Run 為 `bd54f212-fb9e-4d70-a193-1d93ce5bb38f`。
- 跨元件 Run 為 `28afd26b-33c8-43c3-8d27-dd9730a6c426`。查詢 task 時將前綴 `task-` 接上 `A_WQRpzIgvFSfIe0OXTs7a2kuwNDz7MYMLuvr0EIDGs`。
- 舊 Manager 若前後都缺映像版本，無法辨識映像異動。缺少足以證明僅變更定位的結構化證據時，保留人工修復。實機讀屏與真人提示次數未驗。

## 下一輪順序與放行條件

1. **先盤點環境。** 可先離線核對 manifest、映像、站點版本與證據目錄。取得核准的獨立 Workspace、Corgi Project、模型預算及跨主機 Manager／Worker 後，按 [W1-06](../../requirements/qa-workflow/tickets/w1-06.md) 凍結基準，先跑 E01 與 E10，記錄 E11、E12 重現條件。故障注入限隔離環境。
2. **安排真人走查。** 依 [W2-06](../../requirements/qa-workflow/tickets/w2-06.md) 由管理員設定範圍，再由未參與實作的 QA 用一般帳號只操作 Web，分列決策、點擊、等待、提示與復原。
3. **分開三組正式驗收。** 各組隔離 Workspace、資料庫、工作及證據目錄。共用容量或預算時依序執行。以下數字代表實測覆蓋，未執行項目不計失敗。

| 任務 | 交接時實測 | 下一步 |
| --- | --- | --- |
| [W3-02](../../requirements/qa-workflow/tickets/w3-02.md) 晴日小舖 | E01 連勝 0/5 | 使用五個全新 Workspace 逐輪核對六條斷言，完成 E02–E12、拒絕與跨主機復原。 |
| [W3-03](../../requirements/qa-workflow/tickets/w3-03.md) 黃金題 | 真實模型 0/14 | 備妥 19087 專用 manifest 與權限 0600 的 QA session。離線 43/43 只驗評分器。 |
| [W3-04](../../requirements/qa-workflow/tickets/w3-04.md) 客製報告 | 單一 Test 0/12 | 備妥獨立 REPORT_CONFIG、三個核准目標及 R5 故障條件。保留真實 draft／validate 證據，禁用 SQL 代填。 |

最後由整合者依 [W3-05](../../requirements/qa-workflow/tickets/w3-05.md) 與[驗收矩陣](../../requirements/qa-workflow/acceptance.md)逐項核對 R1–R8、各波門檻及[每輪證據](../../requirements/qa-workflow/acceptance.md#每輪證據範本)。更新實作計畫，保留受阻、未驗及重測紀錄。阻擋項未清前維持不放行。
