# 02: Flyway 單一 baseline、版本核對與測試基礎（第 2 階段）

**What to build:** 以 Flyway 取代自寫遷移器。從現行 61 支 migration 產出乾淨的 `V1__schema.sql`；Compose 先跑 Flyway 一次性服務；Server 只核對 schema 版本；整合測試改用 Flyway 建 template database。規格依據見 [spec.md](../spec.md) 的決策 7 與測試決策。

**Blocked by:** 01（文件需先定義現行 schema 範圍；可與 01 後段並行）

**Status:** done

- [x] 在隔離 PostgreSQL 套用現行 `001`–`060` 後以 `pg_dump --schema-only` 取得基準，手工清理成 `services/server/db/migration/V1__schema.sql`：刪除排空 `DO` 區塊、相容 `DEFAULT ''`、`workspaces.gateway_*_agent_id` 等已廢欄位，以及只為遷移存在的索引與觸發器。第 3 階段要刪除的表暫時保留，由 03–05 直接修改 V1。
- [x] 種子資料移到 `deploy/db/seed-local/`（`afterMigrate` callback 或獨立 location），寫法可重複執行；正式 profile 不載入。
- [x] Compose：`compose.server.yml`（及 TLS 變體）新增使用固定版本 `flyway/flyway` 映像的 `migrate` 一次性服務，Server 以 `depends_on: condition: service_completed_successfully` 等它完成。local profile 另加種子資料 location。
- [x] Server：刪除 `Postgres.Migrate`、`migrations` embed 套件與 `schema_migrations`。新增啟動版本核對：讀 `flyway_schema_history`，比對編譯時從遷移檔名嵌入的最新版本；遇到版本不符、`success=false` 或沒有紀錄時拒絕啟動，錯誤訊息包含預期與實際版本。
- [x] 測試：新增共用測試輔助，在 `TestMain` 以 Flyway（本機 CLI 優先，否則用固定版本 Docker 映像）建 template database，每個測試以 `CREATE DATABASE … TEMPLATE` 取得隔離資料庫並在結束時刪除。約 80 個呼叫 `p.Migrate` 的測試改用此輔助。Flyway 不可用時明確失敗。
- [x] 新增本機重建指令 `scripts/db/reset-local.sh`（清空、migrate、seed），更新部署指南。
- [x] 刪除 `services/server/migrations/` 目錄。

**Owner：** Server 資料 Agent。**可寫入：** `services/server/db/`、`services/server/migrations/`（刪除）、`services/server/cmd/server/`、`postgres.go` 的遷移段落、測試共用輔助與各 `*_postgres_test.go` 的建庫呼叫、`deploy/compose.server*.yml`、`deploy/db/`、`scripts/db/`、`docs/guides/` 部署段落。

**驗證：** 空資料庫 `flyway migrate` 與 `validate` 通過；版本核對三種情境（相符、不符、無紀錄）各有一個測試；Server 完整 `go test -tags=integration -race -count=1 ./...` 通過，時間與重構前同級（記錄前後耗時）。

## 交接

Flyway 13.13.0 在空庫完成 migrate／validate，Server 版本相符、不符、空歷史與失敗紀錄皆通過；完整 Go 整合測試（integration、race、-count=1、-p 1）由 235.18 秒降至 117.01 秒，M12 特殊標籤 go vet 通過。部署指南請由總指揮整合：正式與 TLS Compose 先跑 migrate，開發加 `--profile local` 載入種子；本機清庫重建用 `scripts/db/reset-local.sh`。整合測試帳號需可連 postgres 並建立資料庫。
