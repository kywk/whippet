# 16: testcase 領域

**What to build:** 測試、模組、編輯 session、草稿 revision、驗證排入與版本發佈移入 testcase。建立測試、存稿、驗證、發佈、封存、版本歷史與摘要從 HTTP 入口的行為不變。

**Blocked by:** Ticket 15

**Status:** ready-for-agent

- [ ] 報告就緒、驗證 Run 等 run 領域需要的資訊以窄介面取得，不 import run
- [ ] DTO 隨資料主責移入
- [ ] Go 套件之間沒有循環相依；`go build ./...` 與 `go vet ./...` 通過
- [ ] Server 整合測試（`-tags=integration -race -count=1 -p 1`）全綠；既有測試只調整 import、建構方式與套件位置，斷言不變
- [ ] 本領域的 SQL 只在本套件的 store；HTTP handler 只透過 service 介面呼叫
- [ ] 跨領域依賴以呼叫端定義的窄介面注入，不反向 import 上層套件

STC-9 子任務；邊界依 [架構草案](../../../architecture/server-modules-draft.md)（使用者 2026-12-11 確認）。
