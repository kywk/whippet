# 10: 端到端驗收、文件回填與合併至 develop

**What to build:** 從乾淨資料庫起，在真實 Corgi 單軌上完成 R1–R8 驗收，回填文件後合併回本機 `develop`（不 push）。

**Blocked by:** 09

**Status:** todo

- [ ] 隔離 PostgreSQL 以 Flyway 建庫；啟動真實 `../corgi` 單軌、Whippet Server、Manager 與 Docker Worker；執行改寫後的 `gateway-whippet-smoke.py`，涵蓋 R1–R4。
- [ ] Web 正式建置並以 Chrome 驗證 R6；以搜尋清單驗證 R5；以連結檢查驗證 R7；以相依檢查驗證 R8。
- [ ] 在 `docs/guides/agent-gateway-integration.md` 記錄實測結果（環境、版本、Run／task ID、結果）。
- [ ] 更新實作計畫狀態；合併至本機 `develop`，清理 worktree 與隔離資料庫。

**Owner：** 總指揮／整合。

**驗證：** R1–R8 全數通過，並附實際結果；任何無法驗證的項目註明原因。
