# 15: workspace 領域

**What to build:** Workspace 範圍與設定提案、封存、測試帳號、登入驗證狀態、機密存取（SecretVault、憑證解析）移入 workspace。Workspace 建立、提案確認、封存與還原、測試帳號、登入驗證 Run 排入，從正常入口的行為不變。

**Blocked by:** Ticket 13

**Status:** done

- [x] `execution_gate` 的範圍判定由 workspace 提供
- [x] Secrets、CredentialTLS、WorkspaceLoginEnabled 由組裝層注入 workspace
- [x] Go 套件之間沒有循環相依；`go build ./...` 與 `go vet ./...` 通過
- [x] Server 整合測試（`-tags=integration -race -count=1 -p 1`）全綠；既有測試只調整 import、建構方式與套件位置，斷言不變
- [x] 本領域的 SQL 只在本套件的 store；HTTP handler 只透過 service 介面呼叫
- [x] 跨領域依賴以呼叫端定義的窄介面注入，不反向 import 上層套件

STC-9 子任務；邊界依 [架構草案](../../../architecture/server-modules-draft.md)（使用者 2026-12-11 確認）。

## 交接

`internal/workspace.Service` 提供 Workspace 設定與提案、封存、測試帳號、登入驗證與憑證服務，`ScopeBinding`、`ExecutionBinding` 與 `CheckAssignment` 提供範圍判定。組裝層以 `Postgres.WithWorkspace` 注入設定與交易介面。Server build、vet 與 `stc_w2` 整合測試（`-tags=integration -race -count=1 -p 1`）皆通過，主套件修正測試引用後單獨補跑。
