# 05: 完整整合驗收、文件更新、合併與環境清理

**What to build:** 合併所有波次至 `feature/corgi-single-track` 後，以真實 Corgi 單軌二進位檔、隔離 PostgreSQL 與 Whippet Server／Manager／Docker Worker 執行完整整合測試與端到端驗收（A1–A6），將實測證據更新至 `docs/tracking/implementation.md` 與 `docs/guides/agent-gateway-integration.md`，合併回 `develop` 並清除所有暫存 worktree、分支與測試資料庫容器。

**Blocked by:** 03, 04

**Status:** done

- [x] 執行 `go test -tags=integration -race -count=1 ./internal/agentgateway/... ./internal/server/...`（含隔離 PostgreSQL）通過。
- [x] 建置真實 `whippet-server`、`whippet-manager` 與 `../corgi` 二進位檔，跑完單軌 Smoke 驗收並記錄 A1–A6 實測結果與剩餘缺口。
- [x] 更新 `docs/tracking/implementation.md`、`docs/guides/agent-gateway-integration.md` 與各 ticket 狀態。
- [x] 合併 `feature/corgi-single-track` 回 `develop`，移除暫存 worktree、分支與 `whippet-cst-testdb` 容器。

2026-12-10 完成。完整 integration/race 通過（agentgateway 3.853 秒、server 158.708 秒）。[A1–A6 實測紀錄](../../../guides/agent-gateway-integration.md#2026-12-10-單軌實測結果)。整合提交已快轉合併至本機 develop，已清理測試 DB、任務分支與 worktree。
