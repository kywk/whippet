# 技術堆疊

> Agent 多來源改版的模型管理、執行位置及 V1 checksum 依[架構設計](../docs/architecture/agent-access.md)。

[主規範](../AGENTS.md)

- Server 與 Manager：Go。Server 採單一模組化服務；Manager 獨立部署。
- Worker：Node.js／TypeScript，執行 Playwright 與 Agent 工具迴圈。
- 前端：React／TypeScript SPA，靜態部署。MVP 使用簡單表單與列表，先完成流程。
- 資料庫：PostgreSQL，同時保存 MVP 任務佇列；暫不引入 Redis。
- 附件：Server 持久化目錄，透過儲存介面讀寫；遠端 Manager 透過 HTTP 上傳。
- 工作區依角色選擇直連模型、外部 Agent 或 Corgi。受管 Worker 依 Assignment 的 companyAgent.harness 使用 builtin、Vercel 或 Pi。
- 部署：Server 為 Linux Docker；執行節點為 Linux 或 Mac 上的 Docker。執行節點可與 Server 同機或分離。
- 瀏覽器：MVP 先 Chromium；腳本採 TypeScript。Mac Docker 支援不代表原生 macOS Safari 支援。
- 版本在初始化時選擇並固定於工具設定、lockfile 與映像標籤；本文件不重複維護版本清單。
- 尚未定案：具體 Go router、前端元件庫、串流實作套件。由對應 owner 選擇最小可用方案。


Flyway 從 V1 起按連續整數版號遞增，部署端執行 migrate 與 validate。Server 啟動及健康檢查逐版核對歷史順序、成功狀態與 checksum，不自行遷移。Server MCP 使用 Go SDK 的 Streamable HTTP，瀏覽器租約獨立於傳輸連線。
