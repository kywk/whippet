# 18: customreport 領域

**What to build:** 客製報告的對話 session、工具、預覽、決策、採用與渲染移入 customreport；預覽走本地純 Playwright 佇列。

**Blocked by:** Ticket 17

**Status:** ready-for-agent

- [ ] customreport 只透過 EvidenceReader 讀指定 Run 證據
- [ ] 採用結果由 testcase 在發佈交易中核對
- [ ] Go 套件之間沒有循環相依；`go build ./...` 與 `go vet ./...` 通過
- [ ] Server 整合測試（`-tags=integration -race -count=1 -p 1`）全綠；既有測試只調整 import、建構方式與套件位置，斷言不變
- [ ] 本領域的 SQL 只在本套件的 store；HTTP handler 只透過 service 介面呼叫
- [ ] 跨領域依賴以呼叫端定義的窄介面注入，不反向 import 上層套件

STC-9 子任務；邊界依 [架構草案](../../../architecture/server-modules-draft.md)（使用者 2026-12-11 確認）。
