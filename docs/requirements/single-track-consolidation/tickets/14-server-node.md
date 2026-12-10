# 14: node 執行節點領域

**What to build:** 受管 Manager 的 WSS 登錄、心跳、容量、占用計算、Workspace 指派與暫停／恢復，以及本地 claim 的席位保留，移入 node。Manager 連線、claim、ReleaseSlots，以及兩路競爭最後一席時只有一方取得的行為不變。

**Blocked by:** Ticket 12

**Status:** done

- [x] 本地 claim 與 Corgi 受管節點共用同一份容量判定與鎖
- [x] Session 與連線 epoch 由 node 持有，其他領域只拿到窄介面
- [x] Go 套件之間沒有循環相依；`go build ./...` 與 `go vet ./...` 通過
- [x] Server 整合測試（`-tags=integration -race -count=1 -p 1`）全綠；既有測試只調整 import、建構方式與套件位置，斷言不變
- [x] 本領域的 SQL 只在本套件的 store；HTTP handler 只透過 service 介面呼叫
- [x] 跨領域依賴以呼叫端定義的窄介面注入，不反向 import 上層套件

STC-9 子任務；邊界依 [架構草案](../../../architecture/server-modules-draft.md)（使用者 2026-12-11 確認）。

## 交接

`internal/node` 提供 `Engine` 的 Manager WSS 登錄、心跳與連線 epoch，以及 `Service` 的指派、暫停／恢復與席位回收；本地 `Claim` 和 Corgi 綁定共用 `DispatchState` 的 Manager 列鎖、`Occupancy` 與 `Connection.Available`。Server build、vet 與 `stc_w3` 整合測試（`-tags=integration -race -count=1 -p 1`）均通過。
