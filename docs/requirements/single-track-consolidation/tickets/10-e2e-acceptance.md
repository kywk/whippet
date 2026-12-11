# 10: 端到端驗收、文件回填與合併至 develop

**What to build:** 從乾淨資料庫起，在真實 Corgi 單軌上完成 R1–R8 驗收，回填文件後合併回本機 `develop`（不 push）。

**Blocked by:** 09

**Status:** todo

- [x] 隔離 PostgreSQL 以 Flyway 建庫，使用指定版本的 Corgi 原始碼啟動單軌 Gateway、Whippet Server、Manager 與 Docker Worker，執行 `gateway-whippet-smoke.py` 驗證 R1–R4。
- [x] Web 正式建置並以 Chrome 驗證 R6；以搜尋清單驗證 R5；以連結檢查驗證 R7；以相依檢查驗證 R8。
- [x] 在[單軌收斂後實測結果](../../../guides/agent-gateway-integration.md#2026-12-11-單軌收斂後實測結果)記錄環境、版本、Run／task ID 與 R1–R8 結果。
- [ ] 更新實作計畫狀態；合併至本機 `develop`，清理 worktree 與隔離資料庫。

**Owner：** 總指揮／整合。

**驗證：** R1–R8 全數通過，並附實際結果；任何無法驗證的項目註明原因。

### R5 保留字詞與核對方式

- `legacy` 保留在測試案例、測試資料命名及套件鎖定檔，對應舊版封包上限、歷史／報告讀取、拒絕舊 API 等仍需測試的行為。正式程式碼與 schema 搜尋結果為 0。
- `draining` 保留於 Workspace 封存等待在途工作、受管 Manager 排空移出，以及 Corgi Outbound Session 的節點心跳狀態。Corgi 使用節點狀態判斷能否繼續領取新 Assignment。已刪除的 Workspace 派工模式與切換流程皆無相符定義。
- `gateway_mode` 採完整字詞搜尋。字串前綴仍可命中 `WHIPPET_AGENT_GATEWAY_MODEL_IDS` 與 `gateway_model_request`，兩者各自對應 Corgi 模型宣告與 Worker 的模型請求。
