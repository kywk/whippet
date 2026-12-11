# Server 領域拆分對照草案

待使用者確認。基準為 STC-8 的 `a408e72`。套件根目錄建議採 `services/server/internal/`。領域職責、介面及搬移驗證見 [架構設計](design.md#server-模組邊界草案)。

## 跨群呼叫

使用主 checkout 的 CodeGraph 索引（本 worktree 無獨立索引）。查詢 `Claim claimManagedRun RegisterManager` 可追到 Engine 的登錄入口與 Postgres 的 claim 實作。下表從索引取兩端皆位於分析範圍的 calls，核對本分支相同行號含該符號名稱，排除測試、刪除及待定符號後，以來源與目的宣告的位置去重。每格為呼叫者 → 被呼叫者的不同符號配對數。混合檔依下表方法覆寫，其餘採檔案主責。這是靜態索引估算，含介面解析誤差；刪除後的實際呼叫圖須重新計算。

| 呼叫端 | 目的套件與配對數 |
| --- | --- |
| access | server 11、httpapi 8、access/audit 8、testcase 2、workspace 2 |
| access/audit | server 2、workspace 1 |
| author | workspace 49、server 47、testcase 41、mcp 37、corgi 21、plan 11、run 6、httpapi 3、node 3、browser 1、customreport 1、access/audit 1 |
| browser | workspace 31、server 11、mcp 4、author 3、corgi 2、testcase 1、access/audit 1 |
| corgi | server 31、author 16、workspace 15、testcase 10、mcp 5、httpapi 3、node 2、access 2、access/audit 2、browser 1 |
| customreport | server 18、testcase 11、workspace 7、run 5、httpapi 1、author 1 |
| httpapi | server 231、access 30、node 20、plan 12、workspace 12、access/audit 9、author 9、mcp 7、customreport 7、testcase 4、browser 4 |
| mcp | author 24、browser 19、workspace 17、node 15、server 15、testcase 6、corgi 6、access 3、plan 2、run 1、customreport 1 |
| node | server 22、browser 15、workspace 6、run 5、mcp 2、author 2、plan 2、testcase 1、corgi 1 |
| plan | testcase 55、author 30、workspace 29、server 21、run 13、mcp 5、httpapi 4 |
| run | server 42、testcase 14、httpapi 8、workspace 7、access 5、node 4、customreport 1、browser 1 |
| server | workspace 13、testcase 13、run 9、httpapi 6、customreport 6、author 5、access 4、node 3、mcp 2、access/audit 1 |
| testcase | workspace 28、server 21、run 10、author 7、mcp 5、plan 5、httpapi 3、corgi 2、customreport 1 |
| workspace | server 55、testcase 23、author 18、access 15、access/audit 8、httpapi 4、corgi 4、mcp 3、run 1、node 1 |

## 檔案 → 目標套件

以下列出正式 Go 檔的主責，名稱省略 `.go`。混合檔依方法表拆分。HTTP handler 即使與 SQL 同檔也歸 httpapi。行為測試保留對外入口及真實資料庫，跨領域測試留在組裝層。

| 目標套件 | 來源檔案 |
| --- | --- |
| access | `access`, `access_live`, `admin_sessions`, `agent_audit`, `agent_tokens` |
| access/audit | `site_management_audit` |
| author | `author`, `author_budget`, `author_intent`, `author_partial`, `author_snapshot`, `conversation_pages`, `conversations`, `external_author`, `external_author_tool`, `harness_tools`, `history`, `new_test_review`, `platform_author`, `platform_tools`, `skills`, `summaries` |
| browser | `browser_leases`, `browser_session_access` |
| corgi | `gateway_author_snapshot`, `gateway_backoff`, `gateway_browser`, `gateway_callbacks`, `gateway_dispatch`, `gateway_external`, `gateway_routing`, `gateway_session`, `gateway_task_receipts`, `gateway_workspace_config` |
| customreport | `custom_report_adoption`, `custom_report_previews`, `custom_report_render`, `custom_report_sessions`, `custom_report_tools`, `custom_reports` |
| httpapi | `access_http`, `agent_audit_http`, `agent_tokens_http`, `browser_session_http`, `conversations_http`, `custom_report_http`, `drafts_http`, `editing_http`, `plan_continue_http`, `plan_http`, `plan_retry_http`, `plan_split_http`, `platform_http`, `test_history_http`, `workspace_http`, `workspace_login_http`, `workspace_management_http`, `workspaces_http` |
| mcp | `mcp_browser`, `mcp_http`, `mcp_interactive`, `mcp_json`, `mcp_rate`, `mcp_resources`, `mcp_task`, `tool_registry`, `tool_schema` |
| node | `engine`, `engine_browser`, `engine_live` |
| plan | `module_completion`, `module_summary`, `plan`, `plan_batch`, `plan_context`, `plan_continue`, `plan_dispatch`, `plan_operations`, `plan_progress`, `plan_publish`, `plan_retry`, `plan_split`, `plan_summaries`, `planner_completion` |
| run | `artifacts`, `bundle`, `inspection_config`, `inspection_runs`, `live`, `postgres_live`, `report`, `report_access`, `retests`, `run_activity`, `run_activity_feed` |
| server | `http`, `model`, `postgres` |
| testcase | `draft_replacement`, `drafts`, `editing_sessions`, `module_checkpoint`, `module_versions`, `platform`, `test_archive`, `test_history`, `test_metadata` |
| workspace | `credentials_resolve`, `execution_gate`, `secret_vault`, `workspace_archive`, `workspace_config`, `workspace_interviews`, `workspace_list`, `workspace_login_accounts`, `workspace_login_credentials`, `workspace_login_runs`, `workspace_login_state`, `workspace_store`, `workspace_test_accounts`, `workspaces` |
| run | `report-storage.js` 與其 Node 測試依報告儲存行為一併維護 |

## Postgres 方法 → 目標套件

每列是一個來源檔與一個接手套件。名稱是盤點鍵；公開 service 與私有 store 的分工見架構設計。

| 來源 | 目標 | 方法 |
| --- | --- | --- |
| access | access | `platformUser`, `setSiteRole`, `workspaceMembers`, `setWorkspaceMember` |
| access_http | access | `ResourceWorkspace`, `resourceWorkspace` |
| agent_audit | access | `RecordAgentToolAudit`, `AgentToolAudits` |
| agent_tokens | access | `CreateAgentToken`, `AgentTokens`, `RevokeAgentToken`, `AuthorizeAgentToken` |
| artifacts | run | `AuthorArtifactLimit` |
| author | author | `readAuthorOutput`, `completeAuthor`, `completeAuthorWith` |
| author_intent | author | `checkAuthorIntent`, `checkQueuedAuthorIntent` |
| author_partial | author | `ContinueAuthor` |
| browser_leases | browser | `BrowserLeaseByRequest`, `BrowserLeaseOwned`, `BrowserLeaseBySession`, `OpenBrowserLease`, `OpenExternalBrowserLease`, `openBrowserLease`, `lockBrowserWorkspace`, `CloseBrowserLease`, `MarkBrowserLeaseReclaimPending`, `RecoverBrowserLeases`, `ExpireBrowserLeases`, `BrowserLeasesToClose`, `MarkBrowserCloseSent`, `BrowserReady`, `BrowserOpenRejected`, `BrowserClosed`, `ReserveBrowserCall`, `CompleteBrowserCall`, `UnknownBrowserCall` |
| browser_session_access | browser | `BrowserSessions`, `BrowserSessionLiveTarget`, `lockBrowserCredentialLease`, `ResolveBrowserSessionCredentials`, `resolveBrowserSessionAccountCredentials` |
| conversation_pages | author | `conversationPage`, `conversationScript` |
| conversations | author | `Conversation`, `VersionConversation`, `CreateAuthor`, `createAuthorInTx` |
| credentials_resolve | workspace | `openAccountSecret`, `resolveRunAccountCredentials`, `ResolveWorkspaceCredentials` |
| custom_report_adoption | customreport | `adoptCustomReport`, `checkCustomReportEvidence`, `customReportForPublication` |
| custom_report_previews | customreport | `createCustomReportPreview` |
| custom_report_sessions | customreport | `decideCustomReport`, `checkCustomReportValidation` |
| custom_report_tools | customreport | `applyCustomReportTool` |
| draft_replacement | testcase | `ReplaceDraftWithNewTest` |
| drafts | run | `reportReady` |
| drafts | testcase | `CreateTest`, `Draft`, `SaveDraft`, `ValidateDraft`, `enqueueValidation`, `enqueueValidationSnapshot`, `Versions`, `Publish` |
| editing_sessions | testcase | `EditingSession`, `StartEditingSession`, `DiscardEditingSession`, `FinalizeDiscardingSessions` |
| execution_gate | author | `prepareAuthor` |
| execution_gate | workspace | `assignmentAllowed`, `CanDispatch` |
| external_author | author | `externalTask`, `ClaimExternalAuthor`, `replayExternalAuthorClaim`, `claimExternalRunInTx`, `lockExternalClaim`, `externalLive`, `HeartbeatExternalAuthor`, `validateExternalAuthorSubmission`, `SubmitExternalAuthor`, `completeExternalAuthor` |
| external_author_tool | author | `ReserveExternalToolCall`, `CompleteExternalToolCall`, `ExternalBrowser`, `ExternalConversationHistory`, `ExpireExternalClaims`, `RecoverExternalClaims`, `RevokeExternalClaims` |
| gateway_backoff | corgi | `recordGatewayConsumerHealth`, `gatewayConsumerSucceeded`, `deferGatewayDispatch`, `deferGatewayBrowser` |
| gateway_browser | corgi | `saveGatewayBrowser`, `runGatewayBrowsers`, `reconcileGatewayBrowsers`, `reconcileGatewayBrowser`, `settleGatewayBrowser`, `stopGatewayBrowser`, `renewGatewayBrowser`, `gatewayBrowserAction` |
| gateway_callbacks | corgi | `gatewayActiveRun`, `gatewayCallback`, `authorizeGatewayTool`, `gatewayCredentialAllowed` |
| gateway_dispatch | corgi | `recordGatewayCapabilityMismatch`, `reconcileGatewayCapabilityMismatch`, `stageGatewayWorkerResult`, `settleGatewayDispatch` |
| gateway_external | corgi | `reserveExternalGateway`, `claimExternalGatewayAuthor`, `claimExternalGateway`, `bindExternalGatewayAssignment`, `bindExternalGatewayRun`, `externalGatewayAuthority`, `renewExternalGateway`, `stageExternalGateway`, `reconcileExternalGateway`, `finishExternalGatewayRun`, `finishExternalGatewayInTx` |
| gateway_routing | corgi | `ConfigureAgentGateway`, `changeGatewayRoute`, `gatewayAuthorAdmission`, `saveGatewayAuthor`, `saveGatewayDispatch`, `RunAgentGateway`, `gatewayValidationAdmission` |
| gateway_task_receipts | corgi | `lookupGatewayTask`, `cancelGatewayTask`, `observeGatewayTask` |
| gateway_workspace_config | corgi | `GatewayWorkspaceConfig`, `SaveGatewayWorkspaceConfig`, `saveGatewayWorkspaceConfig`, `RecordGatewayWorkspaceHealth` |
| harness_tools | author | `HarnessHistory` |
| history | author | `ConversationHistory`, `conversationHistory` |
| inspection_runs | run | `inspectionEvidence`, `verifiedRunStats`, `inspectionPage`, `inspectionRun`, `addInspectionLink` |
| mcp_browser | mcp | `browserLeaseResult` |
| mcp_interactive | mcp | `InteractiveDraftCreate`, `InteractiveAuthorStart`, `finishInteractiveAuthorStart`, `replayInteractiveAuthorStart`, `InteractiveDraftGet`, `InteractiveValidationRequest`, `InteractiveValidationReport` |
| module_completion | plan | `completeModule`, `scheduleModuleValidation` |
| new_test_review | author | `checkNewTestRequest`, `DecideSimilarTest` |
| plan | plan | `Plan`, `SavePlan` |
| plan_batch | plan | `batchEvidence`, `buildPlanBatch` |
| plan_context | plan | `planAuthorContext` |
| plan_continue | plan | `ContinuePlanStage` |
| plan_dispatch | plan | `dispatchPlanModule`, `enqueuePlanModuleAuthor` |
| plan_operations | plan | `ConfirmPlan`, `ConfirmPlanThrough`, `CancelPlan`, `composePlan` |
| plan_progress | plan | `advancePlanInTx`, `planWorkForRuns`, `progressPlanWork`, `progressPlan`, `recoverPlanWork` |
| plan_publish | plan | `PublishPlan` |
| plan_retry | plan | `inspectStageRetry`, `retryPriorStage`, `StageRetry`, `RetryPlanStage` |
| plan_split | plan | `SplitPlanStage` |
| plan_summaries | plan | `CreatePlanSummary`, `completePlanSummary`, `PlanSummary` |
| planner_completion | plan | `completePlanner` |
| platform | testcase | `CreatePlatformTest`, `SavePlatformDraft` |
| platform_http | testcase | `Catalog` |
| platform_tools | author | `HarnessPlatform`, `HarnessPlatformExternal`, `harnessPlatform` |
| postgres | node | `RegisterManager`, `AssignmentStates`, `DispatchAssignment`, `Assignments`, `prepareAssignmentReplay`, `revalidateAssignment`, `Claim`, `claimManagedRun`, `ReleaseSlots`, `releaseSlots` |
| postgres | run | `CreateRun`, `createRun`, `CreateRunWithOptions`, `createPublishedRun`, `Runs`, `Run`, `Cancel`, `Acknowledge`, `AddEvent`, `Complete`, `completeGatewayValidation`, `UploadAllowed`, `SaveArtifact`, `Artifact`, `ListArtifacts` |
| postgres | server | `CheckSchemaVersion`, `Ping` |
| postgres | testcase | `Tests`, `ArchivedTests`, `listTests`, `Test` |
| postgres_live | run | `LiveTarget` |
| retests | run | `deploymentRetest`, `retestEvidence` |
| run_activity | run | `workspaceRunActivity` |
| run_activity_feed | run | `beginRunActivityRead`, `workspaceRunActivitySnapshot`, `workspaceRunActivityChanges`, `workspaceFormalRuns` |
| summaries | author | `enqueueAuthor`, `enqueueAuthorSnapshot`, `validationProof`, `readValidationProof`, `CreateSummary` |
| summaries | run | `readArtifactBytes` |
| test_archive | testcase | `ArchiveTest` |
| test_history | testcase | `requireHistoryTest`, `historyPosition`, `RunSummaries`, `VersionSummaries`, `Version` |
| test_metadata | testcase | `PatchTestMetadata` |
| workspace_archive | workspace | `managedWorkspaceList`, `renameManagedWorkspace`, `archiveWorkspace`, `restoreWorkspace`, `finalizeWorkspaceArchives` |
| workspace_interviews | workspace | `WorkspaceConversation`, `CreateWorkspaceAuthor`, `completeWorkspaceAuthor`, `completeWorkspaceAuthorWith`, `ActWorkspaceProposal` |
| workspace_list | workspace | `Workspaces`, `memberWorkspaces`, `listWorkspaces` |
| workspace_login_accounts | workspace | `patchTestAccount` |
| workspace_login_credentials | workspace | `sealAccountSecret`, `changeProposalCredentials` |
| workspace_login_runs | workspace | `readyForWorkspaceLogin`, `queueWorkspaceLogin`, `completeWorkspaceLogin` |
| workspace_store | workspace | `CreateWorkspace`, `WorkspaceProposal`, `SaveWorkspaceCredentials`, `RevokeWorkspaceCredentials` |
| workspaces | workspace | `Workspace`, `PatchWorkspace` |

## 第 3 階段後補充（2026-12-11）

STC-3～5、11 合併後重新比對：草案中的檔案均仍存在，以下 8 個新檔或漏列檔補上建議歸屬。

| 檔案 | 建議套件 | 理由 |
| --- | --- | --- |
| `node_registry`、`node_capacity`、`node_access`、`node_management` | node | STC-4 抽出的執行節點模組 |
| `node_management_http` | httpapi | 管理 API handler |
| `agent_runtime` | author | 撰稿 runtime 選擇與快照（`AuthorRuntime`、`RuntimeSelection`） |
| `manager_intent` | author | 意圖與新測試審查 gate；透過 node 的 session 介面送往 Manager，不直接持有 Session |
| `management_store` | workspace | Workspace 管理狀態與 Super Admin 鎖；其中 `validManagementEngine/Provider/Model/Key` 若已無呼叫者，在 STC-9 第 1 步刪除 |
