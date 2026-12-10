# 12: 核心骨架與組裝層（expand）

**What to build:** 建立所有領域套件都能依賴的共用核心，以及啟動組裝的位置，讓後續各領域可以逐一搬出而不產生循環相依。包含：共用錯誤（NotFound、Conflict、Invalid、Forbidden 等）、ID 產生、DB 與交易輔助（queryDB、交易綁定）、actor／Token context、跨領域共用的值型別。`server` 套件以型別別名與轉呼叫保留舊名稱，所有呼叫端暫不修改。啟動流程改由組裝層建立 Postgres 與各元件，仍只呼叫 schema 版本核對。

**Blocked by:** None (can start immediately)

**Status:** done

- [x] 共用核心套件只依賴標準庫與第三方，不依賴任何領域套件
- [x] `server` 透過別名維持舊名稱，現有程式不需改動即可編譯
- [x] `management_store` 中無呼叫者的引擎、模型、金鑰驗證函式已刪除
- [x] Go 套件之間沒有循環相依；`go build ./...` 與 `go vet ./...` 通過
- [x] Server 整合測試（`-tags=integration -race -count=1 -p 1`）全綠；既有測試只調整 import、建構方式與套件位置，斷言不變

STC-9 子任務；邊界依 [架構草案](../../../architecture/server-modules-draft.md)（使用者 2026-12-11 確認）。

## 交接

`internal/core` 提供 `ErrNotFound`、`ErrConflict`、`ErrInvalid`、`ErrForbidden`、`NewID`／`ValidID`、`DBError`、`Scanner`，以及共用值型別 `ActiveAttempt`、`Event`、`Envelope`、`ManagerHello`、`ModuleABI`、`SourceVersion`、`ChatMessage`。領域 store 由組裝層注入 `*sql.DB`，依實際需求接受 `core.QueryDB`、`core.Execer` 或 `core.DBTX`。跨領域寫入由最外層 service 開啟並提交交易，把同一個 `*sql.Tx` 注入各參與的 store。入口完成驗證後，透過 `WithActor`、`WithWorkspaceGrant`、`WithAgentToken` 綁定 `Actor`、`WorkspaceGrant`、`AgentToken`，用對應的 `*FromContext` 取值，並以 `AuthorizeWorkspace` 核對已有 grant 的 Workspace。`internal/server/assembly.Run(Config, log)` 接收執行設定、建立 Postgres 與各元件，啟動時核對 Flyway schema 版本。現有 `server` 呼叫透過 `core_compat.go` 銜接，仍在用的 Project Key 驗證移至 Corgi Workspace 設定。Server build、vet 與 `stc_w1` 整合測試（`-tags=integration -race -count=1 -p 1`）均通過。
