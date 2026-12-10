# Corgi 單軌串接 PM 交接

2026-12-10，Ticket 01–05 已合併至 `develop`，結案提交為 `a55f3b0`。任務分支、worktree 與隔離資料庫 `whippet-cst-testdb` 均已清理。[Ticket 05 結案紀錄](tickets/05-e2e-integration-and-docs.md)

A1–A6 在 Corgi `7f273b2`、Whippet Server／Manager 與 Docker Worker 上完成，使用合成模型。完整 PostgreSQL 整合測試已開啟競態偵測並通過。[逐項實測結果](../../guides/agent-gateway-integration.md#2026-12-10-單軌實測結果)

## 下一步：測試 Workspace 試行

1. 維運負責人選定測試 Workspace，確認部署版本、對應的 Corgi Project、節點授權與可用的 Agent／Group。[Workspace 開通流程](../../guides/corgi-operations-runbook.md)
2. 若升級既有環境，先將已啟用 Gateway 的 Workspace 切至 `draining`。確認全站未結清的派工與瀏覽器租約均為零後，再套用 migration 060。[排空條件](../../../contracts/corgi-single-track-v1.md)
3. 由 Super Admin 設定試行 Workspace 的 Project Key 與目標。從正常對話入口送出撰稿並執行 Playwright 驗證，核對 Corgi Project 歸屬，記錄 Run ID、task ID 與報告結果。若須回切，依整合指南排空後切回 `legacy`。[部署與回切](../../guides/agent-gateway-integration.md#單軌部署與回切)
