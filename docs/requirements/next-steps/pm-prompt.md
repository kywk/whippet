# 單軌收斂後續驗證：第 1 波交接

2026-12-11 暫停，已合併至本機 `develop`（`ca0cf30`），未 push。上一輪交接見[單軌收斂結案交接](../single-track-consolidation/pm-prompt.md)。逐項狀態、Run ID 與 commit 見[進度表](../../tracking/implementation.md#下一步)。

## 現況

| 任務 | 狀態 | 結果 |
| --- | --- | --- |
| NX-1 Compose 全堆疊部署驗證 | 完成 | 依 README 從原始碼建置後，`migrate` 成功 Server／Web 才會啟動。正式 profile 沒有種子資料，local profile 有。Web 正式 Run 成功與斷言失敗各一筆，報告都能開啟。 |
| NX-2 本地純 Playwright 路徑實機補驗 | 完成 | 在真實 Manager 與 Docker Worker 上，retest、inspection、登入驗證、custom report 預覽都通過。[實測](../../guides/agent-gateway-integration.md#nx-2-本機-playwright-實機補驗) |
| NX-5 測試技術債 | 完成 | `go vet`（含 integration）零警告；8 個里程碑命名的測試檔依行為更名。 |
| NX-3 Web 人工走查 | 受阻 | Chrome 擴充功能未連線。 |
| NX-4 測試 Workspace 試行 | 受阻 | 本機沒有真實模型供應商 Key。正式 Key 須由使用者在 Corgi 管理台輸入，Agent 不能代填。 |

整合驗證（合併前）：Server 整合測試（`-race -p 1`）、Manager（`-race`）、Worker、agent-bridge 13/13、Web 建置全數通過，黃金任務離線回放 43/43。合併後 Server build 與 vet 通過。worktree、分支與 NX 測試容器、volume、映像都已清除。

## 本輪行為變更（接手前須知）

- **未設定 Corgi 時提早拒絕**：Workspace 對話與測試撰稿會先檢查 Corgi 路由，未設定就直接回 `gateway_unavailable`，不再先呼叫意圖分類（`ed17e3a`）。整合測試已覆蓋，但還沒在接上真實 Corgi 的環境驗證放行路徑，NX-4 要一併確認。
- **Compose 預設名稱**：專案名稱改為 `whippet`／`whippet-runner`，映像標籤改為 `:local`（可用 `WHIPPET_IMAGE_TAG` 改）。local 啟動要加 `compose.server.local.yml`，Server／Web 會等 `seed-local` 成功才啟動。已刪除 `VITE_USE_MOCK` 與舊的本機 AI Compose。啟動步驟見 [README 本機啟動](../../../README.md#本機啟動)。
- **黃金任務 live 執行需要登入 session**：live 模式要用 `WHIPPET_GOLDEN_SESSION_FILE` 提供 QA 的 session，見 [scripts/test/golden/README.md](../../../scripts/test/golden/README.md)。

## 剩餘工作

### NX-3 Web 人工走查

前提：使用者在 Chrome 開啟 Claude 擴充功能，並登入與 Claude Code 相同的帳號。

1. 依 README 啟動 local 堆疊與 Manager，開啟 `http://localhost:18080`。
2. 依序走完：登入 → 全站管理（Workspace、成員、角色、Manager）→ Workspace 設定提案 → 對話撰稿 → 驗證 → 發佈 → 正式 Run 報告 → MCP Token 管理。
3. 撰稿與驗證需要 Corgi。沒有 Corgi 時，確認畫面顯示 `gateway_unavailable` 的提示合理即可；完整流程留到 NX-4 環境完成後再走。

### NX-4 測試 Workspace 試行

前提：使用者在本機 Corgi（`../corgi`）管理台設定真實模型供應商與 Key。使用者已指定試行環境為本機 Compose，清庫重建。

1. 清庫重建 Whippet（正式 profile），並依 [Corgi 維運手冊](../../guides/corgi-operations-runbook.md)完成 Corgi 的 Workspace、Provider、節點、Project、Project Key。
2. 由 Super Admin 在 Whippet 綁定 Corgi Project、Key 與 `authorTarget`。
3. 從 Web 正常入口完成一次撰稿與驗證，記錄 Run ID、Corgi task ID 與報告。
4. 一併重跑 NX-2 因缺少 Corgi 而無法通過的項目：
   - `custom-report-acceptance.py`：目前 0 通過、11 失敗、1 受阻，全部是 `gateway_unavailable` 或缺少 author／external target。R5 另需故障注入 fixture。
   - 黃金任務 live 題 G01–G14：live 目標守衛要求 `http://127.0.0.1:19087`，執行前須依黃金任務 README 準備環境與 QA manifest。
5. Corgi 版本：`../corgi` 目前在 `b7d7d9b`，相對驗收用的 `7f273b2` 只改了文件。若 Corgi 契約有變，須先重跑 R1–R8 smoke（[重跑單軌驗收](../../guides/agent-gateway-integration.md#重跑單軌驗收)）。

### 可選小項（未排入 NX）

- Manager 仍有以里程碑命名的測試函式（`TestM10*`、`TestM106*`、`TestM109*`、`TestM10Z*`），以及 `m12module`／`m12livecase`／`m12reference` build tag。
- NX-2 的 custom report 預覽是用 SQL 寫入的草稿驗證 fixture 代替 Corgi 驗證；NX-4 完成後應改由真實 `/draft/validate` 取得。
- commit `1245929` 的尾註誤寫為 `GPT-6`，依規則未改寫歷史。

## 派工經驗

- **Codex 子 Agent 啟動方式**：
  `hc run --bg --name <slug> --cwd <worktree> -- codex --no-daemon --model gpt-6.2-sol -c model_reasoning_effort="ultra" -s workspace-write -a on-request --add-dir <repo>/.git --add-dir ~/workspace/worktree/whippet "<任務>"`
  - `--add-dir <repo>/.git` 讓子 Agent 能在 worktree 提交。
  - `danger-full-access -a never` 會被 Claude Code 自動模式拒絕。
- **權限核准**：Docker、loopback 與 git 寫入都會跳出核准畫面，總指揮需要逐一閱讀後核准。本輪使用者授權範圍是「`whippet-nx*` 專案與拋棄式測試容器」，下一輪須重新取得授權。
- **提交尾註**：子 Agent 容易把尾註寫成 `GPT-6`；在任務說明中明確寫出 `Co-Authored-By: GPT-6.2-Sol`（或 `GPT-6.2-Astra`）。
- **連接埠隔離**：平行實跑時，每個任務用不同的 Compose 專案名稱與連接埠。本輪 NX-1 用 18080／18081，NX-2 用 28080–28082。
- **Maestral**：開工前 `maestral pause`，所有 Git 寫入結束後 `maestral resume`。

## 給下一位 PM Agent 的 Prompt

```text
你是 Whippet 專案的 PM／總指揮 Agent。使用繁體中文與台灣用語。

先讀：
1. AGENTS.md（唯一主規範）
2. docs/requirements/next-steps/pm-prompt.md（本交接）
3. docs/tracking/implementation.md 的「下一步」

現況：NX-1、NX-2、NX-5 已完成並合併至本機 develop（ca0cf30），未 push。剩 NX-3（Web 人工走查）與 NX-4（本機 Compose＋../corgi 試行）。規格不變：AI 派工只走 Corgi 單軌、Flyway 單一 V1、不做相容或遷移。

開工前先向使用者確認：
- Chrome 擴充功能是否已連線（NX-3）。
- Corgi 管理台是否已設定真實模型供應商與 Key（NX-4）；Key 由使用者自行輸入。
- 子 Agent 模型，以及 Docker 指令的代為核准範圍。

工作方式：maestral pause → 建整合分支與 worktree（~/workspace/worktree/whippet/<slug>）→ 執行與驗證 → 進度只更新 docs/tracking/implementation.md → 合併回 develop → 清理 worktree、分支與測試容器 → maestral resume。push 與歷史改寫須使用者明確指示。
```
