# RF 驗收、量測與回退

[規格](spec.md) · [流程圖](../../architecture/refactor.md) · [任務卡](tickets/README.md) · [進度](../../tracking/implementation.md#系統改善-rf)

## 環境與證據

依 [AA 隔離操作](../agent-access/operations.md)準備專用空庫、工作區 A/B、分離權限、假帳密與成功／斷言失敗站。確認 TEST_DATABASE_URL 指向可丟棄的測試庫，禁止指向共用 Lab 或正式資料。先記錄基準 SHA、版本、硬體、資料量及測試命令。變更前後使用相同設定及資料種子。先跑受影響基線，失敗時記錄並暫停該項，跳過的案例列未驗。

每項回報「任務、SHA、入口、資料組、操作、預期、實際、通過／失敗／未驗、證據位置、回退版本」。只留合成 ID、狀態、計數、耗時、錯誤代碼與摘要。原始機密、請求本文、模型內容及可識別附件不得進版控或貼入交接。跨批證據索引依[追蹤規則](../../../.agent-rules/tracking.md)建立，結果只更新進度表。

## 可重跑的檢查

以下各行自根目錄按受影響範圍執行，使用專案既有依賴。Worker 先重新編譯，Go 整合測試查閱逐案輸出。

```sh
(cd services/manager && go test -count=1 ./... && go vet ./...)
(cd runtimes/worker && npm run typecheck && npm run build && npm run test:author && npm run test:adapter && npm run test:runtime && npm run test:memory)
(cd runtimes/worker && node --test dist/author/module-staging.test.js dist/author/snapshot-runtime.test.js dist/author/workspace-interview.test.js)
(cd services/server && go test -count=1 ./... && go vet ./...)
(cd services/server && go test -tags=integration -count=1 -v ./internal/server/assembly -run 'Corgi|History')
npm --prefix runtimes/agent-bridge run build
(cd services/server && go test -tags integration,m12reference -count=1 -v ./internal/server/assembly -run 'TestReferenceWorkerMCPClaimToolSubmitAndRecovery|TestFrozenSnapshotMCPAndSubmitRecovery')
(cd apps/web && npm run build && node scripts/check-workspace-api.mjs && node scripts/check-corgi-polling.mjs)
git diff --check
```

Web 在另一終端以 `npm --prefix apps/web run preview -- --host 127.0.0.1 --port 5187 --strictPort` 啟動剛建置的版本，再跑 `node apps/web/scripts/check-test-history.mjs`。此腳本使用攔截回應。真實流程依 [AA 測試說明](../../../scripts/test/agent-access/README.md)跑 `sh scripts/test/agent-access/run.sh` 與 `sh scripts/test/agent-access/bridge-run.sh`，逐項對照 [AA 案例](../agent-access/acceptance.md)。模擬模型、HTTP 替身、真實 Gateway 及真實宿主分欄記錄。既有腳本未覆蓋者另補，不從退出碼推定完成。

## 驗收矩陣

| 案例 | 操作 | 必須觀察到的結果 |
| --- | --- | --- |
| R01 | 同一假值以原文、JSON、Query、Path 進入日誌、巢狀 ZIP、HTML 及附件。另測空值、重疊、附件改名、損毀與超限 | 正常報告可讀、失敗數不變、附件引用正確。無合成機密殘留，破損及超限依原規則拒絕，Module 重複鍵仍拒絕 |
| R02 | 無 secrets、正常值、工具結果、模型輸出、Module 暫存與 checkpoint 分別帶入合成敏感值 | 逐分支比對原始錯誤碼、事件次數、候選稿及工具副作用。禁止輸出敏感值或以失敗稿發佈 |
| R03 | 50、500、2000 筆 Run，各配一半數量的 AI 訊息，每則查兩個 ID。另測缺件、重複、跨測試切換及驗證失敗 | 連結、順序、狀態與重新整理一致。每版可見清單建索引至多一次。記錄含建表時間與瀏覽器提交時間，分開報告 |
| R05 | GET 延遲 12 秒，跨兩次 5 秒間隔。A → B → A、隱藏、重新顯示、卸載、403、暫時錯誤、手動核對與封存交錯 | 每代在途 GET 至多一筆，舊成功／失敗不更新畫面，無殘留計時器，恢復只讀一次，寫入不重送 |
| R04 | 隔離 PostgreSQL 與 HTTP 替身重播正常、429、回應遺失、取消、撤權、重啟、回條缺件及晚到成功 | 比對搬移前後的呼叫序列、Attempt、稽核、採認次數與終態。已送未明不得重送，取消後不得採認，其他來源零誤派 |
| R06 | 拆分前後用同一組 fixture 走原公開入口，涵蓋成功、錯誤、無效回應與取消 | 保留所有既有斷言，逐一比對 URL、方法、本文、signal、解析及 ApiError。Web 可建置且無循環匯入 |
| R07 | 依下節比較送件、查詢、取消和復原 | 提供原始統計、阻塞歸因、是否啟用試驗及回退依據 |
| R08 | 比較同一測試的完整、分頁及指定 ID 三種讀法 | 原契約、權限、順序、游標、欄位不變。記錄每種讀法的成本及已知消費端 |

### H 共用 Harness

每批整合從下列正常入口逐列記錄放行與拒絕。各入口使用自身具備的能力，外部入口驗證 Server 的判定。若缺宿主或未配對，列出未驗原因及補測方式。

| 入口 | 放行 | 拒絕 |
| --- | --- | --- |
| 內建 Agent | 合法工具、候選稿與正式驗證 | 敏感結果、超出預算 |
| Vercel adapter | 同一受管任務及工具 | 敏感輸出、取消後提交 |
| Pi adapter | 同一受管任務及工具 | 越界工具、敏感輸出 |
| MCP 互動 | 授權工作區的工具呼叫 | 跨區存取、未授權工具 |
| MCP 接單 | 有效租約領件並回報 | 過期租約、撤權及重複副作用 |

整合另跑成功及故意斷言失敗各一條。比對 Run、Attempt、工具副作用次數、正式驗證與發佈結果。容量 1 時確認回收前不可接下一筆。涉及 Corgi 時加驗真實隔離 Gateway 的 Discovery、子案、A2A 及 receipt/v1，缺環境時保留缺口。

## 第四批決策

[派工試驗與量測證據](../../tracking/handoff/2026-12-20-refactor.md#rf-07-排程決策) · [歷程查詢重跑方式](history-cost.md)

以下數量為可重現的試驗設計，並非產品 SLA。R03 暖機 10 次後取 25 次中位數。R07、R08 每組先暖機，至少三輪，每輪至少 30 筆有效觀測，分列中位數、P95、失敗與逾時數。樣本不足時提供逐筆值，不推估 P95。時間分布與正確性分開判定。

- **R07** 固定 A 區 10 筆新送件、B 區已有任務及一筆取消，分別使用即時回應、每筆延遲 3 秒、429、無回應。首筆送出後提出取消。記錄 Tick 耗時、入列到送件、取消意圖到首次處理、到期至查詢及復原等待。三輪皆發現控制工作被新送件阻塞，且等待較即時組多出至少一個 2 秒排程間隔，才啟動[隔離試驗](../../architecture/refactor.md#rf-07-的條件式試驗)。以兩個 Server 實例、程序重啟及競爭取消重跑，另執行 Go race 檢查。若出現重複副作用、終態倒退、工作區飢餓或取消等待未改善，保留循序版。其餘選可改善的最小並行度，交獨立上線提案。
- **R08** 固定欄位大小，建立 100、1000、10000 筆含進度的 Run。量測 SQL 時間、掃描列數、回應 bytes、Server 配置量、首頁及完整走訪耗時。列出 Web、腳本和已知外部用戶的查詢模式，未知流量標未驗。若無受影響呼叫端或未測得實際負擔，保留現況。若已知列表因全量讀取付出明顯成本，先驗同一列表改用既有摘要能否保留所需欄位和順序。不能等價遷移則交契約差異及相容方案，不截斷回應。

## 回退演練

| 批次 | 停止條件與操作 |
| --- | --- |
| 1 | 遮罩、拒絕或錯誤碼差異時停止交付，隔離相關產物，回到前版受管映像並重跑 R01、R02、H |
| 2 | 錯區、錯誤連結或請求重疊時換回前版 Web，重讀目前狀態，核對寫入次數，不重做封存 |
| 3 | 派工序列或 API 差異時分別還原對應 Server 或 Web 建置。先停領、核對進行中 Attempt，再恢復查詢與對帳 |
| 4 | 結束試驗，恢復原排程與查詢，保留未知結果及量測摘要。僅清理本次建立的隔離資源 |
