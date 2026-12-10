# 05: 整組刪除 AI 主管與 Worker 團隊（第 3 階段 C）

**What to build:** 刪除主管與 Worker 的報到、名冊、改派、團隊派工、團隊 MCP、主管 Skill、團隊稽核與容量，以及 Manager 的團隊 Worker 啟停與前端團隊頁面。派工入口只剩 Corgi Assignment 與外部 MCP 接單。規格依據見 [spec.md](../spec.md) 的決策 6。

**Blocked by:** 04

**Status:** todo

- [ ] Server：刪除 `team_*.go`（約 5,900 行）與對應測試；刪除 Agent Token 上的 `team_worker_id` 等團隊欄位，以及 Gateway、MCP、存取檢查中的團隊條件。
- [ ] V1：刪除團隊、主管、Worker、團隊派工與團隊稽核資料表。
- [ ] Manager：刪除 `team_worker*.go`、`team_probe.go` 與協定中的團隊訊框（`team.worker_*`）。
- [ ] Skill 與工具：刪除主管 Skill 與團隊 MCP 工具，更新工具註冊表。
- [ ] Web：刪除 `AiSupervisor*`、`aiSupervisorMock`、`aiSupervisorTypes`、`AiTeam*`、`aiTeamTypes`、`TeamRunFacts`、`teamRuns`，以及 Run 詳情中的團隊欄位。
- [ ] Worker 與 agent-bridge：刪除團隊相關的訊息類型與分支（如有）。

**Owner：** Server 收斂 Agent。**可寫入：** 同 03，另含 `services/manager/`、`skills/`、`contracts/tools/`、`runtimes/agent-bridge/`。

**驗證：** Server、Manager、Worker、agent-bridge 測試全綠；Web 建置通過；`grep -rni "team_worker\|supervisor\|teamDispatch"` 零命中（與 Corgi Group 無關的同名字串須逐一確認）。
