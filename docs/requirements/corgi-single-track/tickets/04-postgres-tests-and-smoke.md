# 04: 單軌 Corgi 端到端 Smoke 腳本更新

**What to build:** 更新 `scripts/test/gateway-whippet-smoke.py` 以對齊 Corgi 單軌管理與消費端契約：以單軌管理 API 初始化 `whippet` Workspace、兩個獨立 Corgi Project（雙 Workspace 隔離）、Provider 與授權、Company／Project Agents 與 Group、雙人覆核發布清冊、各 Project 的 `non_prod` Key 與節點授權；移除 `--node-direct-image` 分支；新增雙 Workspace 隔離、Group 派工、Key 免重啟熱輪替與 `401 credential_suspended` 暫停恢復案例。

**Blocked by:** None (can start immediately; 依 `contracts/corgi-single-track-v1.md` 與 `../corgi/contracts/http-v1.md` 開發，於 Ticket 05 進行真實執行驗收)

**Status:** ready-for-agent

- [ ] 移除 `--node-direct-image` 相關參數與舊版 `Project ⊃ Workspace` / `GET /v1/agents` 初始化流程。
- [ ] 以 Corgi 單軌管理 API 建立 `whippet` Workspace、兩個獨立 Project、Provider／Grant、Company Agents、Project Agents、含 `ordered` Group 的發布清冊（含雙人覆核發布）與各自 Project Key。
- [ ] 透過新版 `PUT /api/admin/workspaces/{id}/agent-gateway` 設定兩個 Whippet Workspace 的 Corgi 範圍、Key 與 `agent`/`group` targets。
- [ ] 涵蓋驗收：雙 Workspace 獨立 Key 隔離、Group 派工與換模、Key 免重啟熱輪替、三種撰稿引擎（builtin／Vercel／Pi）、Playwright 驗證、MCP 互動瀏覽器與外部接單、排空與回切 `legacy`。
- [ ] 通過 `python3 -m py_compile scripts/test/gateway-whippet-smoke.py` 語法與 CLI 參數檢查。
