# 01: 規格、契約與文件收斂（第 1 階段）

**What to build:** 讓 repo 只剩一套現行文件。把契約 v1–v16 合併成一份現行 Whippet 契約，刪除所有相容、排空、回切條文，並刪除歷史交接、開發日誌、研究與里程碑指南。AGENTS.md 與 `.agent-rules` 索引同步更新。規格依據見 [spec.md](../spec.md) 的決策 1。

**Blocked by:** None (can start immediately)

**Status:** blocked

- [x] 新增 `contracts/whippet-v1.md`：以 v16 為主體，回溯 v1–v15 中仍有效的 HTTP、WSS、Worker 訊息與 MCP 工具定義。不收錄全站 AI 資源、AI 主管團隊、`author_engine`、`gateway_mode`、本地 AI 派工與 `node_direct` 等內容。刪除 `contracts/mvp-v*.md`；`contracts/testdata/` 與 `contracts/tools/` 只保留現行契約引用的部分。
- [x] `contracts/corgi-single-track-v1.md`：刪除 Migration 060 排空守門、`gateway_mode`、舊欄位清空與回切章節；資料表定義改為引用 Flyway baseline。
- [x] `docs/requirements/corgi-single-track/spec.md`：刪除 A6 與「排空、回切、`legacy`」相關條文；A5 改為「五入口」驗收，不寫相容。`pm-prompt.md` 與 tickets 目錄已結案，直接刪除。
- [x] `docs/architecture/agent-gateway.md`：刪除「舊資料與切換」「回切判準」「升級前已綁定」等段落，只描述現行單軌架構；`design.md` 同步刪除本地 AI 派工、團隊與全站 AI 資源。
- [x] 刪除 `docs/requirements/agent-team/`；`site-management/spec.md` 的「AI 資源與調配」改寫為「受管 Manager 狀態與指派」；`acceptance-reliability`、`agent-gateway` 需求逐段檢查，只留現行條文，整份失效則刪除。
- [x] 刪除 `docs/tracking/devlog/`、`docs/tracking/handoff/`、`docs/research/`、`docs/tracking/m10z-acceptance-*.md`。指南只保留現行操作：`corgi-operations-runbook`、`agent-gateway-integration`（刪除回切）、`mcp-agent`、`live-view`、`inspection-bridge`、`cross-host-acceptance`、`whippet-acceptance`；其餘（`agent-team`、`local-m1`、`m2-drafts`、`m3-authoring`、`opencode-go`）刪除，內容仍有效者併入 `whippet-acceptance`。
- [x] `docs/tracking/implementation.md` 與 `delegation.md`：歷史章節濃縮為一段「現行能力摘要」，只保留本次重構與 Corgi 單軌結案兩節。
- [x] 更新 `AGENTS.md` 索引、`.agent-rules/project-structure.md`、`.agent-rules/tech-stack.md`（新增 Flyway，刪除 M12 spike 敘述與 `pi` dev-only 說明）。
- [ ] 以腳本檢查 repo 內 Markdown 相對連結全部有效。

**Owner：** 總指揮／文件 Agent。**可寫入：** `AGENTS.md`、`.agent-rules/`、`contracts/`、`docs/`。

**驗證：** 連結檢查零錯誤；`grep -rn "legacy\|draining\|回切\|mvp-v1[0-6]\?\.md" docs contracts AGENTS.md` 只剩說明「已移除」的必要語句。

## 未決事項

- 全庫連結有 32 處位於寫入範圍外，另有 3 處位於要求逐字保留的追蹤章節，指向指定刪除的交接與提示檔，須由總指揮決定如何更新。
- 關鍵字搜尋命中受保護的規格、任務卡及追蹤原文。Corgi 節點登錄與心跳的停止領件旗標屬上游協定，逐站驗證 fixture 的 scriptOrigin 屬腳本來源；兩者均與 Workspace 派工模式無關。

## 交接

現行契約三份，歷史文件已清理；全庫 Markdown 相對連結仍有 35 處失效，AGENTS.md 連結均有效。
