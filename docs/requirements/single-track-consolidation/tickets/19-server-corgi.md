# 19: corgi Gateway 領域

**What to build:** Workspace Corgi 設定（加密 Project Key、熱輪替）、目標、admission、派工、Assignment、回呼、Outbound Session、治理退避與任務收據移入 corgi，並與既有 agentgateway 客戶端套件銜接。

**Blocked by:** Ticket 15, Ticket 14

**Status:** done

- [x] 缺少對應目標一律回 gateway_unavailable
- [x] Corgi 網路呼叫在交易提交後進行，重試沿用派工識別
- [x] author 結果回寫以組裝層提供的回呼接上，corgi 不 import author
- [x] Go 套件之間沒有循環相依；`go build ./...` 與 `go vet ./...` 通過
- [x] Server 整合測試（`-tags=integration -race -count=1 -p 1`）全綠；既有測試只調整 import、建構方式與套件位置，斷言不變
- [x] 本領域的 SQL 只在本套件的 store；HTTP handler 只透過 service 介面呼叫
- [x] 跨領域依賴以呼叫端定義的窄介面注入，不反向 import 上層套件

STC-9 子任務；邊界依 [架構草案](../../../architecture/server-modules-draft.md)（使用者 2026-12-11 確認）。

## 交接

`internal/corgi.Service` 提供 `ReadRoute`／`ChangeRoute`、`AdmitAuthor`／`AdmitValidation`、`SaveDispatch`、`ReserveBrowser`、`ClaimExternal`／`StageExternal`、`CallWorker` 與 `Run`。組裝層注入撰稿與 Run 結果回寫、Workspace、存取、節點容量及 transport 回呼。派工與瀏覽器預約提交後才向 Corgi 送出，重試沿用原識別。目標探測、接單鎖、資源回報與工具授權沿用既有交易邊界。Server build 與 vet 通過，`stc_w3` 整合測試全套執行一次，修正 Vault 注入後補跑首輪失敗的 88 個案例及管理路由，均通過。
