# 23: plan 領域

**What to build:** Use Case Plan 的編排、拆分、重試、續作、組合與整批發佈移入 plan。

**Blocked by:** Ticket 21, Ticket 17

**Status:** ready-for-agent

- [ ] Plan 發佈在 plan service 開的交易內，透過 testcase 介面發佈已固定的模組與組合版本；中途 revision 衝突整筆回滾
- [ ] Go 套件之間沒有循環相依；`go build ./...` 與 `go vet ./...` 通過
- [ ] Server 整合測試（`-tags=integration -race -count=1 -p 1`）全綠；既有測試只調整 import、建構方式與套件位置，斷言不變
- [ ] 本領域的 SQL 只在本套件的 store；HTTP handler 只透過 service 介面呼叫
- [ ] 跨領域依賴以呼叫端定義的窄介面注入，不反向 import 上層套件

STC-9 子任務；邊界依 [架構草案](../../../architecture/server-modules-draft.md)（使用者 2026-12-11 確認）。
