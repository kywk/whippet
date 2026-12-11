# 21: author 撰稿領域

**What to build:** 對話撰稿、意圖與新測試審查 gate、快照、輸出驗證、續寫、外部接單、Workspace 訪談與撰稿 runtime 移入 author。內建、Vercel、Pi 撰稿與外部接單的行為不變。

**Blocked by:** Ticket 16, Ticket 19

**Status:** done

- [x] `manager_intent` 透過 node 的 session 介面送往 Manager
- [x] 工具註冊表讀取抽為 author 與 mcp 共用的唯讀元件
- [x] Go 套件之間沒有循環相依；`go build ./...` 與 `go vet ./...` 通過
- [x] Server 整合測試（`-tags=integration -race -count=1 -p 1`）全綠；既有測試只調整 import、建構方式與套件位置，斷言不變
- [x] 本領域的 SQL 只在本套件的 store；HTTP handler 只透過 service 介面呼叫
- [x] 跨領域依賴以呼叫端定義的窄介面注入，不反向 import 上層套件

STC-9 子任務；邊界依 [架構草案](../../../architecture/server-modules-draft.md)（使用者 2026-12-11 確認）。

## 交接

`internal/author.Service` 由 `Postgres.WithAuthor()` 組裝，提供 `CreateAuthor`、`ContinueAuthor`、`CreateWorkspaceAuthor`、`ClaimExternalAuthor`、`SubmitExternalAuthor` 與 Harness 工具服務，意圖 gate 透過 `node.IntentPeer`，author 與 MCP 共用 `internal/toolregistry`，外部接單沿用 browser 租約交易與綁定回呼。合併卡 20 後 Server build、vet 與 `stc_w5` 完整 race 整合測試通過，補齊交易介面後 12 項相關測試亦通過。
