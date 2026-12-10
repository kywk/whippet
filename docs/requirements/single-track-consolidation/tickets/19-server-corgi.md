# 19: corgi Gateway 領域

**What to build:** Workspace Corgi 設定（加密 Project Key、熱輪替）、目標、admission、派工、Assignment、回呼、Outbound Session、治理退避與任務收據移入 corgi，並與既有 agentgateway 客戶端套件銜接。

**Blocked by:** Ticket 15, Ticket 14

**Status:** ready-for-agent

- [ ] 缺少對應目標一律回 gateway_unavailable
- [ ] Corgi 網路呼叫在交易提交後進行，重試沿用派工識別
- [ ] author 結果回寫以組裝層提供的回呼接上，corgi 不 import author
- [ ] Go 套件之間沒有循環相依；`go build ./...` 與 `go vet ./...` 通過
- [ ] Server 整合測試（`-tags=integration -race -count=1 -p 1`）全綠；既有測試只調整 import、建構方式與套件位置，斷言不變
- [ ] 本領域的 SQL 只在本套件的 store；HTTP handler 只透過 service 介面呼叫
- [ ] 跨領域依賴以呼叫端定義的窄介面注入，不反向 import 上層套件

STC-9 子任務；邊界依 [架構草案](../../../architecture/server-modules-draft.md)（使用者 2026-12-11 確認）。
