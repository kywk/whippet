# Whippet 專案規範

Self-hosted Playwright 平台。使用繁體中文與台灣用語；優先交付可操作的 MVP。

## 工作方式

- 本地實驗環境的測試與部署腳本、設定及說明統一放在 `local/`，不得加入 Git。
- 先讀與任務相關的檔案，沿用已確認決策。一般實作選擇由負責 Agent 決定。
- 以可執行的垂直切片推進；必要檢查通過後進入下一項，不為 MVP 建立完整企業治理。
- 總指揮負責排程、介面協調與整合；獨立模組可交給專業 Agent。每個檔案同時只有一位 owner。
- 規則以本檔為主，細則按需讀取；使用者指示優先。CLAUDE.md 只作入口。

## Worktree

- 預設建立於 `~/workspace/worktree/whippet/<name>`；`<name>` 用分支或任務的簡短 slug。
- 範例：`git worktree add ~/workspace/worktree/whippet/w3-retest -b codex/w3-retest`。
- 不要建在 `/private/tmp`（系統清理後會變成 prunable），也不要放在 repo 的 `.worktrees/`。
- 合併後清理：`git worktree remove <path>`、`git worktree prune`，再以 `git branch -d` 刪除已併入 main 的分支。

## Agent Harness

- 調整任何 Harness 規則或新增 Agent／adapter 前，先讀 [共用 Harness 規格](docs/requirements/usecase-agent-platform.md#agent-harness)。同次變更一併處理內建 Agent、MCP 互動／接單與第三方框架 adapter。
- 對話意圖與資料信任、Workspace 範圍、工具、機密、預算、取消與去重、腳本來源、驗證與發佈均由 Whippet 強制執行。模型迴圈依任務快照及工具介面執行。
- 每次改動都要從內建 Agent、MCP 與各個已支援的第三方 adapter 的正常入口驗證放行與拒絕。MCP 依變更涵蓋互動及接單，交付時回報各入口的實際結果與驗證缺口。

## 細則索引

| 細則 | 讀取時機與用途 |
| --- | --- |
| [tech-stack.md](.agent-rules/tech-stack.md) | 選擇執行環境或新增依賴時讀取 |
| [project-structure.md](.agent-rules/project-structure.md) | 新增檔案或調整目錄時讀取 |
| [tracking.md](.agent-rules/tracking.md) | 接續任務與交接時讀取 |
| [verification.md](.agent-rules/verification.md) | 選擇測試範圍與回報完成時讀取 |
| [commit-message.md](.agent-rules/commit-message.md) | 每次 Git 提交前，依此規範撰寫並核對標題、內文與尾註 |

## 需求與任務入口

- 通訊與工具介面見 [Whippet 契約](contracts/whippet-v1.md)、[Corgi Go SDK v2 契約](contracts/corgi-consumer-sdk-v2.md) 與 [客製報告契約](contracts/custom-report-v1.md)。

- Corgi v2 串接依[消費端架構](docs/architecture/corgi-consumer-sdk.md)與[操作手冊](docs/guides/corgi-operations-runbook.md)核對 REST Discovery、自動 Subproject、A2A 1.0 及 receipt/v1。[Lab Masa](deploy/lab-masa/README.md)工具從根目錄以 `python3 -B deploy/lab-masa/test_tools.py -v` 驗證。私有設定及金鑰不得寫入版本庫。

- Agent 接入、Corgi Go SDK v2 與 Playwright 委派依[定案規格](docs/requirements/agent-access/spec.md)、[架構](docs/architecture/agent-access.md)、[目標契約](contracts/agent-access-v1.md)與[首批開工說明](docs/requirements/agent-access/pm-prompt.md)。AA 計畫取代舊 CS 開工草案。

- 修改功能或判斷範圍：讀 [MVP 規格](docs/requirements/mvp.md)。
- Use Case、模組庫、MCP 或 Agent adapter：讀 [Use Case 與 Agent 平台化規格](docs/requirements/usecase-agent-platform.md)。
- 修改資料、API、Worker 或通訊：讀 [架構與協定](docs/architecture/design.md)。
- 單軌收斂與架構重構（2026-12-11 結案；Server 模組邊界見架構設計）：讀 [規格](docs/requirements/single-track-consolidation/spec.md)。
- 開始開發或選擇下一項：讀 [實作計畫](docs/tracking/implementation.md)。QA 測試流程與執行可靠性見 [規格](docs/requirements/qa-workflow/spec.md)、[首批開工說明](docs/requirements/qa-workflow/pm-prompt.md) 與 [隔離驗收交接](docs/tracking/handoff/2026-12-12-qa-workflow.md)。先前 NX 驗證見 [第 1 波交接](docs/requirements/next-steps/pm-prompt.md)。
- 派工、並行或變更共同介面：讀 [分工計畫](docs/tracking/delegation.md)。

## 完成與交接

交付時回報變更、實際檢查與剩餘限制；更新受影響任務即可。僅文件建立不代表實作完成。目前已進入實作與整合：可安裝專案依賴與建置所需映像。使用者已授權階段性 Git commit；推送與歷史改寫另依明確指示。
