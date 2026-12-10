# 16: testcase 領域

**What to build:** 測試、模組、編輯 session、草稿 revision、驗證排入與版本發佈移入 testcase。建立測試、存稿、驗證、發佈、封存、版本歷史與摘要從 HTTP 入口的行為不變。

**Blocked by:** Ticket 15

**Status:** done

- [x] 報告就緒、驗證 Run 等 run 領域需要的資訊以窄介面取得，不 import run
- [x] DTO 隨資料主責移入
- [x] Go 套件之間沒有循環相依；`go build ./...` 與 `go vet ./...` 通過
- [x] Server 整合測試（`-tags=integration -race -count=1 -p 1`）全綠；既有測試只調整 import、建構方式與套件位置，斷言不變
- [x] 本領域的 SQL 只在本套件的 store；HTTP handler 只透過 service 介面呼叫
- [x] 跨領域依賴以呼叫端定義的窄介面注入，不反向 import 上層套件

STC-9 子任務；邊界依 [架構草案](../../../architecture/server-modules-draft.md)（使用者 2026-12-11 確認）。

## 交接

`internal/testcase.Service` 提供測試、模組目錄、編輯 session、草稿、驗證排入、封存、版本發佈與歷史摘要，並提供 `ReadDraftState`、`RequireEditingDraft` 與 `PublishBatchVersion` 供同一交易內協作。`Postgres.WithTestcase` 注入 Run、Corgi 派工、撰稿與報告證據介面。Server build、vet 與 `stc_w2` 整合測試（`-tags=integration -race -count=1 -p 1`）皆通過。
