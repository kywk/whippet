# 05: 整組刪除 AI 主管與 Worker 團隊（第 3 階段 C）

**What to build:** 刪除主管與 Worker 的報到、名冊、改派、團隊派工、團隊 MCP、主管 Skill、團隊稽核與容量，以及 Manager 的團隊 Worker 啟停與前端團隊頁面。派工入口只剩 Corgi Assignment 與外部 MCP 接單。規格依據見 [spec.md](../spec.md) 的決策 6。

**Blocked by:** 04

**Status:** done

- [x] Server：刪除 `team_*.go`（約 5,900 行）與對應測試；刪除 Agent Token 上的 `team_worker_id` 等團隊欄位，以及 Gateway、MCP、存取檢查中的團隊條件。
- [x] V1：刪除團隊、主管、Worker、團隊派工與團隊稽核資料表。
- [x] Manager：刪除 `team_worker*.go`、`team_probe.go` 與協定中的團隊訊框（`team.worker_*`）。
- [x] Skill 與工具：刪除主管 Skill 與團隊 MCP 工具，更新工具註冊表。
- [x] Web：刪除 `AiSupervisor*`、`aiSupervisorMock`、`aiSupervisorTypes`、`AiTeam*`、`aiTeamTypes`、`TeamRunFacts`、`teamRuns`，以及 Run 詳情中的團隊欄位。
- [x] Worker 未發現團隊訊息分支。依總指揮最新分工，agent-bridge 本卡只內聯測試使用的 Responses fixture。

**Owner：** Server 收斂 Agent。**可寫入：** 同 03，另含 `services/manager/`、`skills/`、`contracts/tools/`、`runtimes/agent-bridge/`。

**驗證：** Server、Manager、Worker、agent-bridge 測試全綠；Web 建置通過；`grep -rni "team_worker\|supervisor\|teamDispatch"` 零命中（與 Corgi Group 無關的同名字串須逐一確認）。

## 未決事項

- agent-bridge 的 `--team-worker` 仍呼叫已移除的團隊 MCP 工具；驗收關鍵字命中 `src/registration.ts` 與 `src/client.test.ts`。請總指揮安排清理該入口、狀態、測試及 README。
- 根目錄 README 的主管說明，以及 deploy/.env.example、deploy/compose.runner.yml、deploy/local-mcp-service.py 的團隊設定超出本卡寫入範圍，交由總指揮清理。

## 交接

已移除 Server、Manager、V1 schema、Web、MCP 與 Skill 的團隊功能，保留受管節點授權與共用容量；stc_w5 的 Server 整合測試（含 race）、Manager 測試、Worker 2 項、agent-bridge 建置與 19 項測試、Web 型別檢查與正式建置皆通過。
