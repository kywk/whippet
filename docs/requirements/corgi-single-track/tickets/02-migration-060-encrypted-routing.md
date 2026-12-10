# 02: Migration 060 與多租戶加密 Gateway 設定持久層

**What to build:** 建立資料庫遷移 `060_gateway_single_track.sql`（含未結清派工與瀏覽器租約的排空守門、`workspace_gateway_configs` 表、`gateway_author_dispatches` 與 `gateway_browser_reservations` 單軌增量欄位），並實作獨立的 `gateway_workspace_config.go` 提供每個 Whippet Workspace 的 Corgi `(workspace_id, project_id)`、加密 Project Key（沿用 `SecretVault` AES-GCM 與 AAD 綁定）、`agent`/`group` 目標設定、健康錯誤狀態寫回、熱輪替原子更新與在途範圍鎖定保護。

**Blocked by:** None (can start immediately)

**Status:** ready-for-agent

- [ ] 新增 `services/server/migrations/060_gateway_single_track.sql`，在未結清 `gateway_author_dispatches` 或 `gateway_browser_reservations` > 0 時以 `RAISE EXCEPTION` 中止遷移。
- [ ] 建立 `workspace_gateway_configs` 表（含 `corgi_workspace_id`、`corgi_project_id`、`key_version`、`key_nonce`、`key_ciphertext`、`key_expires_at`、三個 target `(type, id)` 檢查約束、`last_health_error_code`、`last_health_checked_at`）。
- [ ] 擴充 `gateway_author_dispatches`（`corgi_workspace_id`、`corgi_project_id`、`target_type`、`target_id`、`assigned_agent_id`、`last_gateway_status`、`last_reason_code`、`retry_after`）與 `gateway_browser_reservations`（`corgi_workspace_id`、`corgi_project_id`、`retry_after`）。
- [ ] 實作 `gateway_workspace_config.go`：以 `SecretVault` 加密／解密 Project Key（AAD 綁定 `workspace_id`、`corgi_workspace_id`、`corgi_project_id`、`key_version`），支援免重啟熱輪替遞增 `key_version`、健康錯誤記錄與清除。
- [ ] 以隔離 PostgreSQL 跑過 `gateway_workspace_config_postgres_test.go`（驗證遷移 060 排空守門、加密存讀、熱輪替與 AAD 竄改拒絕）。
