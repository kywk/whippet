# 技術決策

版本以 `go.mod`、`package.json`、lockfile 與 Dockerfile 為準。以下是設定檔看不出的決定：

- **Server** 是單一 Go 模組化服務，領域邊界見[架構](../docs/architecture/design.md#server-模組邊界)。Manager 獨立部署，可與 Server 同機或分離。
- **佇列**用 PostgreSQL，不引入 Redis。附件存 Server 持久化目錄，遠端 Manager 以 HTTP 上傳。
- **Web** 是靜態部署的 React SPA，沿用原生 History API 與 `apps/web/vendor/` 的共用 UI 套件，不加路由或元件庫。
- **瀏覽器**只支援 Chromium，產品腳本用 TypeScript。Mac 上的 Docker 不等於原生 Safari 支援。
- **引擎**由 Assignment 的 `companyAgent.harness` 選擇 `builtin`、`vercel` 或 `pi`。
- **遷移**由部署端執行 Flyway migrate 與 validate。Server 只核對版本順序與 checksum，不自行遷移。
