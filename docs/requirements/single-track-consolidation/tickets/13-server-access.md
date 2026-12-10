# 13: access 與 access/audit 領域

**What to build:** 管理員 session、平台角色、Workspace 成員、Agent Token 驗證，以及全站管理稽核移入 access 與 access/audit。登入、角色變更、成員指派、Token 建立與撤銷，從 HTTP 與 MCP 入口的行為不變。

**Blocked by:** Ticket 12

**Status:** ready-for-agent

- [ ] access 提供 Token 授權與成員角色查詢介面，供其他領域注入
- [ ] 稽核寫入可在呼叫端交易內完成（同交易 Append）
- [ ] Go 套件之間沒有循環相依；`go build ./...` 與 `go vet ./...` 通過
- [ ] Server 整合測試（`-tags=integration -race -count=1 -p 1`）全綠；既有測試只調整 import、建構方式與套件位置，斷言不變
- [ ] 本領域的 SQL 只在本套件的 store；HTTP handler 只透過 service 介面呼叫
- [ ] 跨領域依賴以呼叫端定義的窄介面注入，不反向 import 上層套件

STC-9 子任務；邊界依 [架構草案](../../../architecture/server-modules-draft.md)（使用者 2026-12-11 確認）。
