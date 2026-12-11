# 24: httpapi 收斂與舊 Store 移除（contract）

**What to build:** 所有 HTTP handler 移入 httpapi；刪除 `server` 中的別名、舊 `Store` 介面與萬用 `Postgres` struct；`server` 只剩啟動與組裝。符合驗收 R8。

**Blocked by:** Ticket 18, Ticket 22, Ticket 23

**Status:** done

- [x] `server` 套件不再含業務邏輯或 SQL
- [x] HTTP handler 不取得 DB，WSS Engine 不持有全域 Store
- [x] 依 R8 重跑 R1–R4 所需的整合測試全綠
- [x] Go 套件之間沒有循環相依；`go build ./...` 與 `go vet ./...` 通過
- [x] Server 整合測試（`-tags=integration -race -count=1 -p 1`）全綠；既有測試只調整 import、建構方式與套件位置，斷言不變
- [x] 本領域的 SQL 只在本套件的 store；HTTP handler 只透過 service 介面呼叫
- [x] 跨領域依賴以呼叫端定義的窄介面注入，不反向 import 上層套件

STC-9 子任務；邊界依 [架構草案](../../../architecture/server-modules-draft.md)（使用者 2026-12-11 確認）。

## 交接

HTTP 路由與授權移至 `internal/httpapi`，由 `httpapi.New(Dependencies, …)` 注入領域服務並呼叫 `Handler`。啟動沿用 `assembly.Run(Config, log)`，WSS 透過 `server.NewEngine` 注入派工與瀏覽器介面，移除舊 `Store`、`Postgres` 與別名。Server build、vet 通過。使用 `stc_w2` 執行整套 `-tags=integration -race -count=1 -p 1` 一次，修復快照接線與 Plan 測試建構後，原先失敗的 R1–R4 相關案例與 Flyway 版本核對均通過定向重跑。附加標籤的測試已通過編譯。真實 Corgi 端到端驗收由 STC-10 執行。

`services/server/internal/server` 剩餘檔案與用途

- `engine.go` 處理 Manager WSS 派工與結果的傳輸轉換。
- `engine_browser.go` 處理 WSS 瀏覽器訊息與 Live session 綁定。Live HTTP 入口在 `httpapi`，Live Hub 與 WebSocket Gateway 分別在 `run` 和 `gateway`。
- `assembly/server.go`、`assembly/services.go`、`assembly/web.go` 負責啟動、服務組裝、背景服務生命週期及靜態 Web 監聽。Flyway 版本核對由 `services/server/db/schema.go` 提供。
- `assembly/http.go`、`assembly/manager_work.go`、`assembly/mcp_wiring.go`、`assembly/mcp_plan_store.go` 為 HTTP、WSS 與 MCP 組裝領域服務及交易介面。
- `assembly/access_wiring.go`、`assembly/workspace_wiring.go`、`assembly/browser_wiring.go` 注入授權、Workspace 與瀏覽器服務的跨領域依賴。
- `assembly/author_wiring.go`、`assembly/author_ports.go`、`assembly/author_run_bridge.go`、`assembly/corgi_wiring.go`、`assembly/corgi_completion.go` 接上撰稿、Corgi 與 Run 回呼。
- `assembly/run_wiring.go`、`assembly/testcase_wiring.go`、`assembly/testcase_run_bridge.go`、`assembly/plan_wiring.go`、`assembly/custom_report_wiring.go` 接上執行、草稿驗證、Plan 與客製報告。
- `assembly/*_test.go` 保留跨領域測試與組裝 fixture。定向執行時使用 `./internal/server/assembly`。
