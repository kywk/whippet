# 15: workspace 領域

**What to build:** Workspace 範圍與設定提案、封存、測試帳號、登入驗證狀態、機密存取（SecretVault、憑證解析）移入 workspace。Workspace 建立、提案確認、封存與還原、測試帳號、登入驗證 Run 排入，從正常入口的行為不變。

**Blocked by:** Ticket 13

**Status:** ready-for-agent

- [ ] `execution_gate` 的範圍判定由 workspace 提供
- [ ] Secrets、CredentialTLS、WorkspaceLoginEnabled 由組裝層注入 workspace
- [ ] Go 套件之間沒有循環相依；`go build ./...` 與 `go vet ./...` 通過
- [ ] Server 整合測試（`-tags=integration -race -count=1 -p 1`）全綠；既有測試只調整 import、建構方式與套件位置，斷言不變
- [ ] 本領域的 SQL 只在本套件的 store；HTTP handler 只透過 service 介面呼叫
- [ ] 跨領域依賴以呼叫端定義的窄介面注入，不反向 import 上層套件

STC-9 子任務；邊界依 [架構草案](../../../architecture/server-modules-draft.md)（使用者 2026-12-11 確認）。
