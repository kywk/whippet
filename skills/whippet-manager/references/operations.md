# 查詢、派工與回收

用 `team_status {}` 確認 `workspace.connection=online`、`workspace.allowedOperations` 和 `workspace.capacity`。容量為 `null` 表示尚未確認，為 `0` 時查看狀態及原因。新派工若為 `author`，先確認目前登錄及模型配置的 `workspace.readiness=ready`。有操作能力時，在報到的 `operations` 宣告實際可執行的動作，心跳依實際可用量回報容量。

| 目的 | 工具與參數 | 核對 |
| --- | --- | --- |
| 查直屬 Worker | `team_list_workers {registrationId,limit?,after?}` | 讀取 `id`、`assignmentVersion`、`origin`、`accepting`、`process`、`capacity` 和 `allowedActions`。 |
| 查排隊任務 | `team_list_tasks {registrationId,limit?,after?}` | 依 `runId`、`kind`、`skillId` 和 `mode` 選取符合 Worker 能力的既有 Run。 |
| 啟動受管 Worker | `team_launch {registrationId,requestId,nodeId,name,engine}` | 用管理員確認可用於此 Workspace 的專用節點與引擎。保留 Worker ID 和 `origin.launchId`，等待 `process.state=ready`、`connection=online` 及可用容量。 |
| 派工 | `team_dispatch {registrationId,requestId,runId,workerId,expectedAssignmentVersion}` | 使用已列出的 Run 和目前可用且接單的 Worker。保留 `team.dispatchId`。受管模式回 `team.attempt`。外部模式先有 `team.offerExpiresAt`，由該 Worker 接單後才有 `team.attempt`。 |
| 停用或恢復接單 | `team_set_accepting {registrationId,workerId,expectedAssignmentVersion,accepting}` | 暫停用 `false`，恢復用 `true`。以回覆 `worker.accepting` 確認。暫停會撤回尚未接單的 offer，已開始的 attempt 繼續。恢復須符合目前權限及就緒條件。 |
| 取消指定工作 | `team_cancel {registrationId,workerId,expectedAssignmentVersion,requestId,runId,attemptId}` | 從派工收據或具權限的 Run 詳情取得原 `runId` 與 `team.attempt.attemptId`，使用 Worker 的**目前**指派版本。`cancelling`／`requested` 表示等待確認。 |
| 停止受管程序 | `team_stop {registrationId,workerId,expectedAssignmentVersion,requestId}` | 選擇 `origin.kind=managed` 且允許 `stop` 的 Worker。有在途 attempt 或待回收子程序時會回 `resource_busy`。等到 `process.reclaimed=true` 才確認名額已回收。外部 Worker 透過接單設定及指定取消管理。 |

清單從 `after:null` 開始，以 `nextAfter` 續頁。作用於既有 Worker 的操作使用清單回覆的 `assignmentVersion` 作為 `expectedAssignmentVersion`。若工作已改派，現任主管可以取消仍在自己 Worker 上的原 attempt。原 attempt 的識別和指派快照保持原值。

從具權限的 Run 詳情確認終態及 `team.reclaimed`。外部 Worker 確認停止後，瀏覽器仍可能待回收。結果遺失可能顯示 `interrupted` 和 `outcome_unknown`，由管理員判斷是否建立新 Run。

## 重連與待確認命令

1. 用原 Workspace 的主管身分重新 `team_register`，以新的 UUID 當 `requestId`。使用新回覆的 `registrationId`，從 `sequence:1` 發心跳。核對 `team_status` 與兩份清單，再依當前配置完成需要的模型探測。
2. 啟動、派工、取消或停止的回覆遺失時，確認目標仍在主管管轄，再以新的 `registrationId` 和原 `requestId`、目標、指派版本及其他參數查回原收據。以收據指向的 Worker 或 Run 對帳。派工收據的 `offerExpiresAt:null` 可能表示 offer 已撤回，可再查原 Run 的目前狀態。
3. 收到 `stale_assignment` 或 `not_found` 時先重讀清單及目標狀態。只有確認目前仍需執行一筆新操作，才重新選擇目標、版本及新的 `requestId`。處理中的取消與停止繼續查原 attempt 或 Worker。
