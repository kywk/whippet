# 20: browser 互動瀏覽器領域

**What to build:** MCP 互動瀏覽器租約、憑證授權、呼叫去重與回收移入 browser，經 corgi 送出瀏覽器要求。

**Blocked by:** Ticket 19

**Status:** ready-for-agent

- [ ] 跨 Workspace 或跨 Token 存取回 404
- [ ] 同交易核對擁有者、租約與 request ID 後才保留呼叫
- [ ] Go 套件之間沒有循環相依；`go build ./...` 與 `go vet ./...` 通過
- [ ] Server 整合測試（`-tags=integration -race -count=1 -p 1`）全綠；既有測試只調整 import、建構方式與套件位置，斷言不變
- [ ] 本領域的 SQL 只在本套件的 store；HTTP handler 只透過 service 介面呼叫
- [ ] 跨領域依賴以呼叫端定義的窄介面注入，不反向 import 上層套件

STC-9 子任務；邊界依 [架構草案](../../../architecture/server-modules-draft.md)（使用者 2026-12-11 確認）。
