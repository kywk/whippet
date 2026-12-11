# 04: 刪除全站 AI 資源管理，抽出執行節點模組（第 3 階段 B）

**What to build:** 刪除 Whippet 端 Agent 設定、供應商金鑰、技能路由、調配提案、AI Token 與 AI MCP 工具。受管 Manager 的登錄、心跳、容量、占用、Workspace 指派與暫停／恢復，抽成獨立的執行節點模組，由 Corgi 受管節點與本地 claim 共用。規格依據見 [spec.md](../spec.md) 的決策 3、5。

**Blocked by:** 03

**Status:** done

- [x] 盤點 `site_ai_*` 的符號：受管 Manager 相關（例如 `siteAIManagerOccupancy`、Manager 登錄與指派）搬到新的執行節點檔案群並更名（例如 `node_registry`、`node_capacity`），其餘刪除。
- [x] V1：刪除 Agent、金鑰、路由、提案、AI Token 相關資料表與欄位；保留並整理 Manager 登錄、指派與狀態表。
- [x] 刪除全站 AI 資源的 HTTP 路由與 MCP 工具，`contracts/tools/registry.json` 同步更新。
- [x] Web：刪除 `AiAgents`、`AiAgentCreate`、`AiResources`、`AiRouting`、`AiManager*`、`aiAdminTypes` 與 `ai-manager.css`；全站管理改為顯示 Workspace、成員、角色與 Manager 狀態（沿用既有元件）。
- [x] 刪除或改寫對應測試；保留並更名 Manager 容量、占用與指派的測試。

- [x] 核對 README、部署範本與本機 MCP 安裝流程的全站 AI 資源殘留。

**Owner：** Server 收斂 Agent。**可寫入：** 同 03，另含 `contracts/tools/`。

**驗證：** Server 整合測試全綠；Web 建置通過；Chrome 檢視全站管理頁；已刪除的 API 回 404；`grep -rn "site_ai\|siteAI"` 零命中，或只剩更名前的說明。

## 交接

已移除全站 AI 資源、金鑰、調配與 agent-bridge 自管登錄，受管 Manager 保留登錄、容量與指派；Server 整合僅 STC-5 的 8 個團隊案例因缺少 `contracts/testdata/agent-team.json` 失敗，節點／角色／登入定向測試及舊 API 404 通過，Web 正式建置通過，實作目錄舊識別零命中。Chrome 依總指揮指示由整合端補驗。

收尾：已清除 README 的模型金鑰部署說明；指定目錄的舊識別搜尋零命中，兩支本機 MCP 部署腳本通過 py_compile。
