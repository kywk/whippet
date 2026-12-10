# 21: author 撰稿領域

**What to build:** 對話撰稿、意圖與新測試審查 gate、快照、輸出驗證、續寫、外部接單、Workspace 訪談與撰稿 runtime 移入 author。內建、Vercel、Pi 撰稿與外部接單的行為不變。

**Blocked by:** Ticket 16, Ticket 19

**Status:** ready-for-agent

- [ ] `manager_intent` 透過 node 的 session 介面送往 Manager
- [ ] 工具註冊表讀取抽為 author 與 mcp 共用的唯讀元件
- [ ] Go 套件之間沒有循環相依；`go build ./...` 與 `go vet ./...` 通過
- [ ] Server 整合測試（`-tags=integration -race -count=1 -p 1`）全綠；既有測試只調整 import、建構方式與套件位置，斷言不變
- [ ] 本領域的 SQL 只在本套件的 store；HTTP handler 只透過 service 介面呼叫
- [ ] 跨領域依賴以呼叫端定義的窄介面注入，不反向 import 上層套件

STC-9 子任務；邊界依 [架構草案](../../../architecture/server-modules-draft.md)（使用者 2026-12-11 確認）。
