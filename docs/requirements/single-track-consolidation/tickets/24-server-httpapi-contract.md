# 24: httpapi 收斂與舊 Store 移除（contract）

**What to build:** 所有 HTTP handler 移入 httpapi；刪除 `server` 中的別名、舊 `Store` 介面與萬用 `Postgres` struct；`server` 只剩啟動與組裝。符合驗收 R8。

**Blocked by:** Ticket 18, Ticket 22, Ticket 23

**Status:** ready-for-agent

- [ ] `server` 套件不再含業務邏輯或 SQL
- [ ] HTTP handler 不取得 DB，WSS Engine 不持有全域 Store
- [ ] 依 R8 重跑 R1–R4 所需的整合測試全綠
- [ ] Go 套件之間沒有循環相依；`go build ./...` 與 `go vet ./...` 通過
- [ ] Server 整合測試（`-tags=integration -race -count=1 -p 1`）全綠；既有測試只調整 import、建構方式與套件位置，斷言不變
- [ ] 本領域的 SQL 只在本套件的 store；HTTP handler 只透過 service 介面呼叫
- [ ] 跨領域依賴以呼叫端定義的窄介面注入，不反向 import 上層套件

STC-9 子任務；邊界依 [架構草案](../../../architecture/server-modules-draft.md)（使用者 2026-12-11 確認）。
