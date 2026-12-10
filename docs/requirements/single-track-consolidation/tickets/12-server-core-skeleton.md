# 12: 核心骨架與組裝層（expand）

**What to build:** 建立所有領域套件都能依賴的共用核心，以及啟動組裝的位置，讓後續各領域可以逐一搬出而不產生循環相依。包含：共用錯誤（NotFound、Conflict、Invalid、Forbidden 等）、ID 產生、DB 與交易輔助（queryDB、交易綁定）、actor／Token context、跨領域共用的值型別。`server` 套件以型別別名與轉呼叫保留舊名稱，所有呼叫端暫不修改。啟動流程改由組裝層建立 Postgres 與各元件，仍只呼叫 schema 版本核對。

**Blocked by:** None (can start immediately)

**Status:** ready-for-agent

- [ ] 共用核心套件只依賴標準庫與第三方，不依賴任何領域套件
- [ ] `server` 透過別名維持舊名稱，現有程式不需改動即可編譯
- [ ] `management_store` 中無呼叫者的引擎、模型、金鑰驗證函式已刪除
- [ ] Go 套件之間沒有循環相依；`go build ./...` 與 `go vet ./...` 通過
- [ ] Server 整合測試（`-tags=integration -race -count=1 -p 1`）全綠；既有測試只調整 import、建構方式與套件位置，斷言不變

STC-9 子任務；邊界依 [架構草案](../../../architecture/server-modules-draft.md)（使用者 2026-12-11 確認）。
