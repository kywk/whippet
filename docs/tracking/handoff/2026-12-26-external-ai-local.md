# XA 本機整合交接

產品基準 `095a0af`，分支 `feature/external-ai`。狀態與去敏驗收摘要見[實作計畫](../implementation.md#外部-ai-互動入口-xa)。原始[開工交接](2026-12-26-external-ai.md)保留為規劃快照。

## 接續順序

1. 補 XA-02 真實 A2。依[接入手冊](../../../integrations/README.zh-TW.md)取得核准租戶、測試群組、Entra 委派與套件權限、第二企業 IdP、HTTPS 路徑及計量。不得沿用合成 issuer、測試憑證或開發登入作為真實企業授權。
2. 依[部署手冊](../../../deploy/interactive.md)在核准環境核對 V1、V2、Server、Web 與 [1.2 工具清單](../../../contracts/tools/interactive-v1.json)。先用獨立空庫或經核准的移轉副本。後續修正已還原 XA 前 V1，歷史相符可直接升至 V2。已套用開發版 XA 合併基線者先停下核對。先驗關閉，再試算映射與政策。只在指定工作區逐步開放 minimal、read、propose。
3. 依[驗收表](../../requirements/external-ai/acceptance.md)執行 XA-06。將雙入口與原生對話使用的固定版本、要求 ID、派工、模型與帳單分階段對帳，使用[成本工具](../../../scripts/test/external-ai/README.zh-TW.md)核對漏項。A6 須在同一提案完成正式成敗、摘要、人工發佈與重送，不能只引用分段回歸。
4. 有異常先撤寫入、停用入口、撤回套件與路由。確認外部路徑回 404，舊 MCP 仍依原權限運作，清點收據及已派工作。保留原庫與配對映像。依更新後的[任務卡](../../requirements/external-ai/tickets/README.md)，XA-07、XA-08 開發與隔離驗收獨立進行，真實放量仍須通過 XA-06。

## 回歸入口

- Server 組裝測試在 `services/server/internal/server/assembly/interactive*_test.go`。用隔離 PostgreSQL、Node 與相符 Flyway 執行 `go test -tags integration ./internal/server/assembly -run '^TestXA' -count=1`。匯入命令整合測試另需遷移至 V2 的隔離庫。
- 企業用戶端以 `node --test integrations/clients.test.mjs` 核對註冊表。Web 以 `apps/web/scripts/check-chat-plan.mjs` 核對審查、相似選擇、版本及失敗保留。測試副本、快取與產物依[驗證規範](../../../.agent-rules/verification.md)隔離。
