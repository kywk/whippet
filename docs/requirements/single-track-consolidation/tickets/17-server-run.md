# 17: run 領域

**What to build:** 正式 Run、retest、inspection、事件、結果、Artifact 與報告存取移入 run。手動與排程正式 Run、retest、inspection、Artifact 上傳下載、報告權限的行為不變。

**Blocked by:** Ticket 16, Ticket 14

**Status:** done

- [x] run 擁有執行狀態，node 擁有容量；兩者以窄介面協作，保留席位與綁定 attempt 同成敗
- [x] Artifacts 儲存由組裝層注入
- [x] Go 套件之間沒有循環相依；`go build ./...` 與 `go vet ./...` 通過
- [x] Server 整合測試（`-tags=integration -race -count=1 -p 1`）全綠；既有測試只調整 import、建構方式與套件位置，斷言不變
- [x] 本領域的 SQL 只在本套件的 store；HTTP handler 只透過 service 介面呼叫
- [x] 跨領域依賴以呼叫端定義的窄介面注入，不反向 import 上層套件

STC-9 子任務；邊界依 [架構草案](../../../architecture/server-modules-draft.md)（使用者 2026-12-11 確認）。

## 交接

`internal/run.Service` 提供正式 Run、retest、inspection、事件、結果、Artifact、報告證據與活動查詢，由 `Postgres.WithRun` 注入儲存和跨領域介面。node 的席位與 Run attempt 同交易綁定，合入 Corgi 與 Browser 後保留驗證結算、取消時的租約關閉及外部 claim 綁定回呼。Server build、vet 與 `stc_w4` 整合測試（`-tags=integration -race -count=1 -p 1`）皆通過。
