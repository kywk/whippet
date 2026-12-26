# Corgi 與 Lab 交付規格

[需求](spec.md) · [Corgi 維運手冊](../../guides/corgi-operations-runbook.md) · [跨主機驗收](../../guides/cross-host-acceptance.md) · [部署證據](../acceptance-reliability/spec.md)

## W1-04 跨產品交接

Whippet 負責查詢、去重、收據驗證與復原。Corgi 負責排程、政策、心跳與租約。Corgi 變更在其自身 repo 登記、審查、驗收及交付，Whippet 只記錄對應 commit、契約與整合結果。未改契約不增加新版端點。

1. 以 2026-12-12 的 `lease_expired` 為基準。重建合成兩個 Project、各一個節點、受管撰稿及 browser.verify。隔離 PostgreSQL 固定資料量、CPU、連線池、租期與版本。觀測冷啟及暖機，分別執行 JIT on/off，不能在共用 Lab 注入故障。
2. 檢查 Corgi `internal/gateway/tasks.go` 的 `operation.expire()` 與治理查詢。記錄交易開始、取得 advisory lock、查詢、心跳、回覆與釋鎖時間。隔離資料用 EXPLAIN ANALYZE 比對規劃、JIT、執行成本，修改性語句回滾。至少各 30 筆查詢與心跳、涵蓋三個租期，記 p50/p95/max、等待數、取消理由與對帳完成時間。
3. 依證據選最小修正。優先減少重複全量掃描、限制每批到期清理、縮短鎖內工作。若改背景清理，領取、工具、續租及完成仍須即時檢查撤權、過期、政策版本和取消。不得單靠放大租期或跳過治理。
4. 交付條件為正常壓力下零非預期過期、零重複派工，GET p95 小於 Whippet 單次對帳期限的一半，最大心跳間隔小於租期一半。A 遭限流、撤權、故障時 B 仍能完成。重跑 E12 及 [R1–R8](../../guides/agent-gateway-integration.md)，比較前後相同負載。回退時還原相符映像和設定，先排空、核對在途收據。Lab 既有角色層 JIT 緩解持續記錄，不自動覆寫。

## W1-05 部署工具

以下指令是待建置介面，目標目錄 `deploy/lab-masa/scripts/`。版本控制保存無機密 Dockerfile、Compose、env.example、操作說明與腳本。私有資料位於部署工作站 `deploy/.local/` 或主機受限目錄。現有本機腳本只作參考，不直接複製歷史憑證、舊 registry 或失效 Compose 引用。

| 工具 | 行為與驗收 |
| --- | --- |
| build.sh | 預設固定 commit，可明選工作目錄快照。四個元件同源，輸出 commit、快照摘要、平台與映像 digest 清單。檢查 A1。 |
| backup.sh | 限 Whippet DB、報告、服務設定及加密金鑰復原指引。備份權限受限，隔離還原後驗證可讀；不得將敏感檔或 SQL dump 放入 QA 證據。 |
| deploy.sh | 先核對主機、掛載、服務標籤、DB 擁有者與目標，取得部署鎖，檢查版本與備份。Lab 離線載入映像，以現有網路及 HTTPS 切換，等待 Flyway、readiness，保留舊映像與對應資料直到驗證完成。一般更新不得清庫。 |
| provision.sh | 預設只顯示差異，顯式套用才建立或修正專屬資源。依序核對 Workspace、Provider 授權、Pool、Project、Managed Node 與精確 host approval、author/browser Agent 指派、發布目錄、Project Key、Whippet 綁定及 Manager 指派。第二次執行無異動，不重發 Key、不覆寫其他租戶。 |
| start-runner.sh | 使用 HTTPS 與固定信任根，核對 Manager ID、Token 來源、Docker socket、Worker digest、journal、意圖分類及 Outbound Provider。重啟保留 journal，拒絕錯版或重複 Manager。 |
| doctor.sh | 預設唯讀，與後台共用檢查項目。回傳文字或遮蔽 JSON，退出碼 0 正常、1 警告、2 阻塞或無法完成必要檢查。 |
| smoke.sh | 顯式指定測試 Workspace 與固定測試站才可建立合成流程。走 E01/E10，核對任務、回收與報告。模型及寫入測試不可由健康輪詢觸發。 |
| reset.sh | 獨立操作，要求環境、專屬庫名稱及明確清除確認。未備份、仍有工作、共用 DB 實例或其他租戶一律拒絕。移除範圍限選定 Whippet 資料，不能執行全域 prune。 |

### 升級與復原

已套用版本不可改寫。歷史相符時先備份，再依序套用新增遷移並驗證既有資料。部署預檢發現差異必須停止原地更新。先在隔離新庫驗收，再依授權切換空白新環境；切換前明列新環境無歷史資料，若需保留既有資料就維持原環境，另案設計資料移轉。不可執行 Flyway repair 掩蓋差異。失敗時停止新寫入，保留新產物，切回舊服務、舊庫與原金鑰，核對健康和一筆舊報告。已產生新寫入時先對帳，不能靜默丟棄。

### 管理員健康頁

新增唯讀 `GET /api/admin/health`，沿用全站管理授權，Project 詳情限可管理範圍。每項提供 component、status（healthy、warning、blocked、unknown）、checkedAt、reasonCode、建議操作與受影響能力。快取 30 秒，超過 90 秒標示過期。單項查詢逾時 3 秒，失敗不得阻塞其他項。只回傳必要狀態，不回傳環境變數、金鑰、供應商原文或其他租戶識別。

檢查 Server、DB、Flyway、儲存、保管庫、Corgi、Provider、目標能力、Project Key 到期、Manager 連線及容量、Worker 可用性、測試站從 Worker 端的最後連線證據。無真實證據時顯示未知。Key 剩 14 天警告、過期阻擋 AI。可用容量為零要區分忙碌與離線。模型不可用時仍允許符合條件的正式純腳本執行。主動檢查需另行確認，以指定範圍執行 smoke，留下操作者與時間。

### Lab 特有依賴

工作站須保持連線。試行時 Worker 使用固定轉送至 Lab 晴日小舖，驗證 TLS，僅允許固定目標與路徑，不轉送 Cookie 或使用者指定目的地。測試前比對網站內容、記錄來源與 Worker 實際 origin。Lab 測試身分與正式發布授權分開，沿用各環境要求。2026-12-12 試行 Project Key 預定 2027-01-11 07:35 台灣時間到期，執行時以管理台現值為準。
