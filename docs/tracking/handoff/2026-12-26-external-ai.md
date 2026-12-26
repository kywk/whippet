# XA 開工交接

基準 7dae639。[議題 #1](https://github.com/kywk/whippet/issues/1) 記錄需求，實際進度只看[實作計畫](../implementation.md)。本次交付目標文件，尚無產品改動。回退文件可逐檔反向套用本次文件差異，產品上線後按[部署回復](../../architecture/external-ai.md#部署與回復)處理。

## 下一位 Agent

1. 先讀根目錄 AGENTS.md、[分工](../delegation.md)、[規格](../../requirements/external-ai/spec.md)、[架構](../../architecture/external-ai.md)、[契約](../../../contracts/external-ai-v1.md)、[驗收](../../requirements/external-ai/acceptance.md)與[任務卡](../../requirements/external-ai/tickets/README.md)。依進度認領首張可做的卡，起點 XA-01。
2. 核對 services/server/internal 的 mcp/http.go、mcp/tools.go、server/assembly/mcp_wiring.go、core/identity.go 及 workspace 授權。保留既有 /mcp 的管理開關與 Token 邊界。先從組裝後 HTTP 路由寫 A0、A1。驗證未配置即關閉，合成 issuer 登入只列本人可用工作區，撤權即拒絕。
3. XA-01 僅開 workspace_list。不要預先新增整套工具或調用模型。後續對照 plan/plan.go、planner_completion.go、plan_progress.go 及 plan_summaries.go，沿用版本、模組、摘要與發佈核對。
4. 確認隔離根目錄解析在 ~/workspace/tests/whippet/xa-01/，依專案規則設定暫存、快取、DB 掛載和日誌。合成身分只用於測試，不提供正式跳過驗證的開關。保留去敏結果於進度摘要，依規則清理或標記證據。
5. M365 實測需核准的測試租戶、使用者授權、Entra 設定、套件上架權限、可達 HTTPS 路徑及計量存取。缺件記錄於進度，繼續不依賴租戶的項目。不得直接公開服務、發布套件、推送或調整同步。
6. 每卡完成核對驗收與共用入口回歸，更新進度，提交前載入 smart-commit。只提交該卡變更。
