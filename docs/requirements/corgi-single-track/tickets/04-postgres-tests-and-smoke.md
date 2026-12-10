# 04: 單軌 Corgi 端到端 Smoke 腳本更新

**What to build:** 更新 `scripts/test/gateway-whippet-smoke.py` 以對齊 Corgi 單軌管理與消費端契約：以單軌管理 API 初始化 `whippet` Workspace、兩個獨立 Corgi Project（雙 Workspace 隔離）、Provider 與授權、Company／Project Agents 與 Group、雙人覆核發布清冊、各 Project 的 `non_prod` Key 與節點授權；移除 `--node-direct-image` 分支；新增雙 Workspace 隔離、Group 派工、Key 免重啟熱輪替與 `401 credential_suspended` 暫停恢復案例。

**Blocked by:** None。腳本依 [Whippet 單軌契約](../../../../contracts/corgi-single-track-v1.md) 與 Corgi 的 `http-v1.md`、`project-workbench-publication.md` 開發。

**Status:** done

- [x] 移除 `--node-direct-image` 與舊版 `Project ⊃ Workspace`、`GET /v1/agents` 初始化流程。
- [x] 以 Corgi 單軌管理 API 建立 `whippet` Workspace、兩個獨立 Project、Provider 與 Workspace Grant、Company／Project Agents、各 Project 的 `non_prod` Key 及節點 `projects` 授權。兩位具名管理者分別提案與覆核含 `ordered` Group 的發布清冊。
- [x] 透過新版 `PUT /api/admin/workspaces/{id}/agent-gateway` 設定兩個 Whippet Workspace 的 Corgi 範圍、Key 及三個 `agent`／`group` 目標。
- [x] 新增雙 Workspace 隔離、Group 派工與換模、Key 免重啟熱輪替、`401 credential_suspended` 退避與恢復，以及三種撰稿引擎（builtin／Vercel／Pi）、Playwright 驗證、MCP 互動瀏覽器與外部接單、排空與回切 `legacy` 的驗收斷言。
- [x] `python3 -m py_compile scripts/test/gateway-whippet-smoke.py` 與 `python3 scripts/test/gateway-whippet-smoke.py --help` 均通過。

## Ticket 05 交接

使用整合後的 Whippet 二進位檔與 Worker 映像執行完整 smoke。以 `--gateway-binary` 啟動 Corgi 時，腳本會使用 `--corgi-root` 對應的 checkout 執行 Flyway，並以隔離環境的兩組具名緊急登入憑證完成覆核。若指定 `--gateway-origin`，須提供 `--run-tag`、`--gateway-publisher-token-file` 與 `--gateway-reviewer-token-file`，並預先核准該次 Project 與節點組合。

Corgi 單軌派工要求節點宣告 Agent 資源 manifest v2 的 `layered_load` 能力並回報載入收據。外部接單節點以 `kind: worker`、`model_route: external` 報到，授權限於主要 Project。兩項節點相容性與完整端到端結果由 Ticket 05 實測確認。
