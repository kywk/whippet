# 22: mcp 領域

**What to build:** MCP 工具清單、呼叫轉接、資源與速率限制移入 mcp，將已授權的互動工具與接單請求轉給各領域 service。

**Blocked by:** Ticket 20, Ticket 21

**Status:** done

- [x] 工具清單與註冊表一致，不含已刪除功能
- [x] 租約、提交與重送紀錄由對應領域 store 管理
- [x] Go 套件之間沒有循環相依；`go build ./...` 與 `go vet ./...` 通過
- [x] Server 整合測試（`-tags=integration -race -count=1 -p 1`）全綠；既有測試只調整 import、建構方式與套件位置，斷言不變
- [x] 本領域的 SQL 只在本套件的 store；HTTP handler 只透過 service 介面呼叫
- [x] 跨領域依賴以呼叫端定義的窄介面注入，不反向 import 上層套件

STC-9 子任務；邊界依 [架構草案](../../../architecture/server-modules-draft.md)（使用者 2026-12-11 確認）。

## 交接

`internal/mcp.Service.Handler` 提供既有 `/mcp` 入口，管理工具、資源、限流與互動請求重送，沿用 `toolregistry` 並透過窄介面委派租約與外部接單。Plan 查詢與模組驗證紀錄透過 `mcpPlanStore` 銜接任務卡 23。Server build、vet 與 `stc_w2` 完整 race 整合測試均通過。
