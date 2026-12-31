package notice

// Codes are stable. Give each cause its own code and never reuse one.
const (
	// bridge：管理
	AgentSiteSourceForbidden   Code = "site_source_superadmin_only"
	AgentWorkspaceForbidden    Code = "workspace_management_required"
	PairingRequestInvalid      Code = "pairing_request_invalid"
	PairingSourceInvalid       Code = "pairing_source_not_external"
	PairingRoleInvalid         Code = "pairing_role_not_provided"
	PairingWorkspaceForbidden  Code = "pairing_other_workspace"
	PairingWorkspaceRequired   Code = "pairing_workspace_required"
	PairingWorkspaceInvalid    Code = "pairing_workspace_invalid"
	PairingWorkspaceNotGranted Code = "pairing_workspace_not_granted"
	PairingCodeIssued          Code = "pairing_code_already_issued"
	PairingStepInstall         Code = "pairing_step_install"
	PairingStepPaste           Code = "pairing_step_paste_code"
	PairingStepExpiry          Code = "pairing_step_expiry"
	InstancePending            Code = "instance_waiting_to_pair"
	InstanceRequestInvalid     Code = "instance_request_invalid"
	// bridge：附件
	GenerationInvalid       Code = "generation_invalid"
	ArtifactTypeInvalid     Code = "artifact_type_not_allowed"
	ArtifactSizeInvalid     Code = "artifact_size_invalid"
	ArtifactIDInvalid       Code = "artifact_id_invalid"
	ArtifactDigestMismatch  Code = "artifact_digest_mismatch"
	ArtifactContentMismatch Code = "artifact_content_mismatch"
	ArtifactSensitive       Code = "artifact_may_contain_secret"
	ArtifactStageInvalid    Code = "artifact_formal_validation_only"
	ArtifactQuota           Code = "artifact_quota"
	// bridge：帳密與傳輸
	CredentialRequestInvalid  Code = "credential_request_invalid"
	CredentialDeliveryMissing Code = "credential_delivery_not_configured"
	BodyNotJSON               Code = "body_not_json"
	BodyFieldsInvalid         Code = "body_fields_invalid"
	BridgeInternal            Code = "bridge_internal"
	BridgeRequestInvalid      Code = "request_invalid"
	// bridge：租約
	InstanceMismatch      Code = "instance_credential_mismatch"
	CheckInInvalid        Code = "check_in_invalid"
	ActiveAttemptsInvalid Code = "active_attempts_invalid"
	ClaimRequestInvalid   Code = "claim_request_invalid"
	SnapshotMissing       Code = "task_snapshot_not_configured"
	CapacityBusy          Code = "capacity_busy"
	HeartbeatTooLarge     Code = "heartbeat_too_large"
	CleanupInvalid        Code = "cleanup_invalid"
	WorkNotStopped        Code = "work_not_stopped"
	AttemptsCountInvalid  Code = "attempts_count_invalid"
	AgentUnclaimed        Code = "agent_unclaimed"
	IdentityInvalid       Code = "identity_invalid"
	LeaseStale            Code = "lease_expired"
	GrantRevoked          Code = "grant_revoked"
	KeyReused             Code = "request_key_reused"
	ResultUnknown         Code = "result_unknown"
	PairingRateLimited    Code = "pairing_rate_limited"
	PairingContentInvalid Code = "pairing_content_invalid"
	InstallationPaired    Code = "installation_already_paired"
	RequestIDInvalid      Code = "request_id_invalid"
	// bridge：試跑
	OutputNotObject         Code = "output_not_object"
	TrialFieldForbidden     Code = "trial_field_forbidden"
	TrialReportInvalid      Code = "trial_report_invalid"
	TrialReportMismatch     Code = "trial_report_mismatch"
	TrialCountsInvalid      Code = "trial_counts_invalid"
	TrialPolicyChanged      Code = "trial_policy_changed"
	AssertionsInvalid       Code = "assertions_invalid"
	RepairStageInvalid      Code = "repair_stage_only"
	RepairBaselineMissing   Code = "repair_baseline_missing"
	RepairAssertionsReduced Code = "repair_assertions_reduced"
	RepairAssertionsRelaxed Code = "repair_assertions_relaxed"
	// bridge：工具與交付
	ToolCallInvalid         Code = "tool_call_invalid"
	ToolArgumentsInvalid    Code = "tool_arguments_not_json"
	ToolNotAllowed          Code = "tool_not_allowed"
	ToolExecutorMissing     Code = "tool_executor_not_configured"
	ToolBudgetExceeded      Code = "tool_budget_exceeded"
	SubmitIDInvalid         Code = "submit_id_invalid"
	CandidateWithEvidence   Code = "candidate_with_evidence"
	CandidateFieldForbidden Code = "candidate_field_forbidden"
	EvidenceWithOutput      Code = "evidence_with_output"
	EvidenceNotObject       Code = "evidence_not_object"
	SubmitKindInvalid       Code = "submit_kind_invalid"
	EvidenceStageInvalid    Code = "evidence_formal_validation_only"
	EvidenceSinkMissing     Code = "evidence_not_configured"
	EvidenceRequired        Code = "formal_validation_evidence_required"
	ResultApplierMissing    Code = "result_applier_not_configured"
	BrowserSeatsBusy        Code = "browser_seats_busy"
	BrowserUnavailable      Code = "browser_unavailable"
	ToolUnavailable         Code = "tool_unavailable"
	ToolFailed              Code = "tool_failed"
	// 登入與權限
	PlatformSignInOnly     Code = "platform_sign_in_only"
	SignInRequired         Code = "sign_in_required"
	AdminKeyRequired       Code = "admin_key_required"
	ReportLinkExpired      Code = "report_link_expired"
	UsersUnavailable       Code = "users_unavailable"
	SessionCapacity        Code = "session_capacity"
	PermissionDenied       Code = "permission_denied"
	LastSuperAdmin         Code = "last_super_admin"
	LastSuperAdminConflict Code = "last_super_admin_conflict"
	// 系統狀態建議處理
	HealthServer       Code = "health_check_server"
	HealthDB           Code = "health_check_database"
	HealthFlyway       Code = "health_check_schema"
	HealthStorage      Code = "health_check_storage"
	HealthVault        Code = "health_check_vault"
	HealthManager      Code = "health_check_manager"
	HealthCapacity     Code = "health_check_capacity"
	HealthWorker       Code = "health_check_worker"
	HealthSite         Code = "health_check_site"
	HealthNoAction     Code = "health_no_action"
	HealthWaitCapacity Code = "health_wait_capacity"
	// Agent 與 Corgi 管理
	ReceiptNotReplayable        Code = "receipt_not_replayable"
	SecretStorageDisabled       Code = "secret_storage_disabled"
	CorgiSourceForbidden        Code = "corgi_source_site_only"
	ProbeDisabled               Code = "probe_disabled"
	CorgiIntentMissing          Code = "corgi_intent_missing"
	CorgiParentOnly             Code = "corgi_parent_only"
	CorgiMappingImpact          Code = "corgi_mapping_impact"
	CorgiReconciliationRequired Code = "corgi_reconciliation_required"
	// 作業與工作區狀態
	GatewayUnavailable            Code = "gateway_unavailable"
	LoginVerificationIncomplete   Code = "login_verification_incomplete"
	ContinuationBudgetExhausted   Code = "continuation_budget_exhausted"
	ContinuationUsageUnavailable  Code = "continuation_usage_unavailable"
	ScopeConfirmationRequired     Code = "scope_confirmation_required"
	WorkspaceSetupIncomplete      Code = "workspace_setup_incomplete"
	CustomReportNotConfigured     Code = "custom_report_not_configured"
	CustomReportPreviewStale      Code = "custom_report_preview_stale"
	CustomReportPreviewIncomplete Code = "custom_report_preview_incomplete"
	AuthorOffTopic                Code = "author_off_topic"
	AuthorClarificationRequired   Code = "author_clarification_required"
	AuthorPolicyUnavailable       Code = "author_policy_unavailable"
	SimilarTestDecisionRequired   Code = "similar_test_decision_required"
	ManagementRevisionStale       Code = "stale_revision"
	WorkspaceArchiving            Code = "workspace_archiving"
	WorkspaceArchived             Code = "workspace_archived"
	TestArchived                  Code = "test_archived"
	TestDraftOpen                 Code = "test_draft_open"
	ResourceStale                 Code = "resource_state_changed"
	SettingsUnsupported           Code = "unsupported_combination"
	CredentialTransportRequired   Code = "protected_transport_required"
	MCPDisabled                   Code = "mcp_disabled"
	AgentNotReady                 Code = "agent_not_ready"
	ResourceBusy                  Code = "resource_busy"
	RequestIDReused               Code = "request_id_reused"
	ActionUnavailable             Code = "action_unavailable"
	// 訊息分類
	MessageNeedsInput    Code = "message_needs_input"
	MessageRejected      Code = "message_rejected"
	MessageFailed        Code = "message_failed"
	MessageTargetChanged Code = "message_target_changed"
	// 對話附註
	DraftChangedAfterTurn  Code = "draft_changed_after_turn"
	ContextChanged         Code = "editing_context_changed"
	ValidationArchiving    Code = "validation_workspace_archiving"
	ValidationScopeMissing Code = "validation_scope_required"
	ValidationNotQueued    Code = "validation_not_queued"
	ContinueAuthoring      Code = "continue_authoring"
	ContinueStage          Code = "continue_stage"
	StageCheckpointSaved   Code = "stage_checkpoint_saved"
)

// Fixed sentences written by the Worker into author output.
const (
	WorkerModulePartial      Code = "worker_module_saved_partial"
	WorkerModulePassed       Code = "worker_module_trial_passed"
	WorkerPlanSaved          Code = "worker_plan_saved"
	WorkerCandidatePassed    Code = "worker_candidate_trial_passed"
	WorkerModuleCheckpoint   Code = "worker_module_checkpoint_saved"
	WorkerRequestsUsed       Code = "worker_model_requests_used"
	WorkerCapacity           Code = "worker_input_capacity"
	WorkerTruncated          Code = "worker_output_truncated"
	WorkerBudget             Code = "worker_budget_reached"
	WorkerCheckpointSaved    Code = "worker_checkpoint_saved"
	WorkerNoCheckpoint       Code = "worker_no_checkpoint"
	WorkerNextCapacity       Code = "worker_next_reduce_input"
	WorkerNextTruncated      Code = "worker_next_reduce_output"
	WorkerNextCheckCandidate Code = "worker_next_check_candidate"
	WorkerNextTryCandidate   Code = "worker_next_try_candidate"
	WorkerNextNoCandidate    Code = "worker_next_no_candidate"
	WorkerRemainingWork      Code = "worker_remaining_work"
)

var texts = map[Code]string{
	AgentSiteSourceForbidden:      "全站來源的憑證與節點限 Superadmin",
	AgentWorkspaceForbidden:       "需要工作區管理權",
	PairingRequestInvalid:         "requestId 或 roles 無效",
	PairingSourceInvalid:          "只有啟用中的外部 Agent 來源可配對",
	PairingRoleInvalid:            "角色無效或來源未提供",
	PairingWorkspaceForbidden:     "工作區來源只能配對本工作區",
	PairingWorkspaceRequired:      "須指定工作區",
	PairingWorkspaceInvalid:       "工作區 id 無效",
	PairingWorkspaceNotGranted:    "工作區尚未獲得此來源的授權",
	PairingCodeIssued:             "此 requestId 已簽發過一次性碼，不會重播；請以新的 requestId 重新簽發",
	PairingStepInstall:            "在 Bridge 主機執行安裝指令",
	PairingStepPaste:              "依提示貼上一次性碼（不要放進命令列）",
	PairingStepExpiry:             "碼 10 分鐘內有效且只能兌換一次",
	InstancePending:               "等待配對",
	InstanceRequestInvalid:        "requestId 或 id 無效",
	GenerationInvalid:             "generation 無效",
	ArtifactTypeInvalid:           "附件類型或 Content-Type 不被允許",
	ArtifactSizeInvalid:           "附件大小無效",
	ArtifactIDInvalid:             "artifactId 無效",
	ArtifactDigestMismatch:        "附件摘要與實際位元組不符",
	ArtifactContentMismatch:       "附件內容與宣告類型不符",
	ArtifactSensitive:             "附件含疑似機密，無法確認安全",
	ArtifactStageInvalid:          "只有正式驗證階段可上傳證據附件",
	ArtifactQuota:                 "附件數量或總量超出上限",
	CredentialRequestInvalid:      "憑證請求欄位無效",
	CredentialDeliveryMissing:     "帳密交付尚未接線",
	BodyNotJSON:                   "內容不是有效 JSON",
	BodyFieldsInvalid:             "內容含未知欄位或型別錯誤",
	BridgeInternal:                "伺服器暫時無法處理",
	BridgeRequestInvalid:          "請求無效",
	InstanceMismatch:              "instanceId 與憑證不符",
	CheckInInvalid:                "報到內容無效",
	ActiveAttemptsInvalid:         "activeAttempts 含無效 id",
	ClaimRequestInvalid:           "requestId 或 availableSlots 無效",
	SnapshotMissing:               "任務快照尚未接線",
	CapacityBusy:                  "席位已滿",
	HeartbeatTooLarge:             "心跳內容過大",
	CleanupInvalid:                "cleanup 須為 clean、partial 或 failed",
	WorkNotStopped:                "尚未停止的工作不能釋放",
	AttemptsCountInvalid:          "attempts 數量須為 1 到 64",
	AgentUnclaimed:                "外部 Agent 未在時限內領取這項工作，已自動結束；可稍後重試或檢查 Agent 是否在線。",
	IdentityInvalid:               "憑證無效或個體已撤銷",
	LeaseStale:                    "租約已逾期、被取代或已撤銷",
	GrantRevoked:                  "個體或來源授權已撤銷",
	KeyReused:                     "同一鍵但內容不同",
	ResultUnknown:                 "結果不明，請先對帳，勿盲重送",
	PairingRateLimited:            "配對嘗試過於頻繁",
	PairingContentInvalid:         "配對內容不完整或超出範圍",
	InstallationPaired:            "此安裝已有未撤銷的個體；請先撤銷再重新配對",
	RequestIDInvalid:              "requestId 無效",
	OutputNotObject:               "output 須為 JSON 物件",
	TrialFieldForbidden:           "試跑結果不得含 {field}",
	TrialReportInvalid:            "試跑報告格式無效",
	TrialReportMismatch:           "試跑報告須標記 trial 且不可發佈，階段須與租約相同",
	TrialCountsInvalid:            "試跑計數無效",
	TrialPolicyChanged:            "範圍或政策版本已變更，試跑結果作廢",
	AssertionsInvalid:             "斷言紀錄無效",
	RepairStageInvalid:            "只有修復階段可附 repair",
	RepairBaselineMissing:         "修復缺少基準斷言",
	RepairAssertionsReduced:       "修復不得降低斷言",
	RepairAssertionsRelaxed:       "修復不得移除或放寬基準斷言",
	ToolCallInvalid:               "callId 或 tool 無效",
	ToolArgumentsInvalid:          "arguments 不是有效 JSON",
	ToolNotAllowed:                "工具不在本次任務的允許清單",
	ToolExecutorMissing:           "工具執行器尚未接線",
	ToolBudgetExceeded:            "本次任務的工具次數已用盡",
	SubmitIDInvalid:               "submitId 無效",
	CandidateWithEvidence:         "candidate 不得帶 evidence",
	CandidateFieldForbidden:       "候選稿不得含 {field}",
	EvidenceWithOutput:            "evidence 不得帶 output",
	EvidenceNotObject:             "evidence 須為 JSON 物件",
	SubmitKindInvalid:             "kind 須為 candidate 或 evidence",
	EvidenceStageInvalid:          "只有正式驗證階段可提交 evidence",
	EvidenceSinkMissing:           "正式證據收件尚未啟用",
	EvidenceRequired:              "正式驗證階段只接受 evidence，候選稿與文字回覆無效",
	ResultApplierMissing:          "結果套用器尚未接線",
	BrowserSeatsBusy:              "受管瀏覽器席位忙碌，請稍後以新的 callId 重試",
	BrowserUnavailable:            "目前沒有可用的受管瀏覽器（無在線 Manager 或無空席位）",
	ToolUnavailable:               "工具目前不可用（範圍、授權或工作區狀態不允許）",
	ToolFailed:                    "工具執行失敗",
	PlatformSignInOnly:            "此 API 使用平台登入身分。",
	SignInRequired:                "請先登入 Whippet。",
	AdminKeyRequired:              "請輸入管理 key。",
	ReportLinkExpired:             "報告附件連結已失效。",
	UsersUnavailable:              "使用者資料暫時無法使用。",
	SessionCapacity:               "登入工作階段已滿，請稍後再試。",
	PermissionDenied:              "權限不足",
	LastSuperAdmin:                "至少需要保留一位 Super Admin。",
	LastSuperAdminConflict:        "至少需要保留一位 Super Admin",
	HealthServer:                  "檢查服務程序與 HTTPS 入口",
	HealthDB:                      "確認資料庫連線與權限",
	HealthFlyway:                  "核對基線版本與 checksum",
	HealthStorage:                 "核對報告掛載與可讀性",
	HealthVault:                   "核對保管庫與主金鑰版本",
	HealthManager:                 "確認 Manager 連線與指派",
	HealthCapacity:                "核對可用席位與回收狀態",
	HealthWorker:                  "核對 Worker 映像與啟動紀錄",
	HealthSite:                    "查看 Worker 最近一次測試站連線證據",
	HealthNoAction:                "無需處理",
	HealthWaitCapacity:            "席位使用中，等待回收",
	ReceiptNotReplayable:          "收據內容無法重播",
	SecretStorageDisabled:         "秘密儲存尚未啟用",
	CorgiSourceForbidden:          "工作區不可建立 Corgi 來源",
	ProbeDisabled:                 "測試功能尚未啟用",
	CorgiIntentMissing:            "此工作區沒有 Corgi 建立意圖",
	CorgiParentOnly:               "僅 Corgi 母案可診斷",
	CorgiMappingImpact:            "此變更會影響既有工作區映射，請先處理：{workspaces}",
	CorgiReconciliationRequired:   "Corgi 派工尚未對帳，請洽管理員",
	GatewayUnavailable:            "Agent Gateway 暫時無法執行這項工作。",
	LoginVerificationIncomplete:   "請先補齊該站的登入驗證資料。",
	ContinuationBudgetExhausted:   "此續接鏈已達總嘗試上限，或剩餘模型、工具及執行時間額度不足，無法再繼續；已保存的草稿與證據仍保留。",
	ContinuationUsageUnavailable:  "此任務缺少可信的續接總額或用量紀錄，無法安全續接；請先檢視已保存的草稿與證據。",
	ScopeConfirmationRequired:     "請先確認 Workspace 的網站範圍。",
	WorkspaceSetupIncomplete:      "請補齊逐站驗證。",
	CustomReportNotConfigured:     "這個版本尚未設定客製報告。請關閉客製報告後再執行。",
	CustomReportPreviewStale:      "草稿或客製報告設定已變更。請重新預覽後再採用。",
	CustomReportPreviewIncomplete: "請先確認試跑成功，且必要取證皆已保存。",
	AuthorOffTopic:                "這裡只處理 Playwright 測試、執行結果與測試相關的 Workspace 設定。請描述你要驗證的行為。",
	AuthorClarificationRequired:   "請補充要測試的頁面、操作或預期結果，或說明你想釐清的測試問題。",
	AuthorPolicyUnavailable:       "測試對話的意圖檢查暫時無法使用，請稍後再試。",
	SimilarTestDecisionRequired:   "請先確認要調整既有腳本，或繼續新增。",
	ManagementRevisionStale:       "工作區管理資料已更新，請重新載入。",
	WorkspaceArchiving:            "工作區封存中，暫停接受新工作。",
	WorkspaceArchived:             "工作區已封存。",
	TestArchived:                  "此測試資產已封存",
	TestDraftOpen:                 "請先完成發佈或放棄草稿，再封存測試資產",
	ResourceStale:                 "資源狀態已改變，請重新載入。",
	SettingsUnsupported:           "執行端不支援這組設定。",
	CredentialTransportRequired:   "憑證操作需要 HTTPS 或直接 loopback 連線。",
	MCPDisabled:                   "MCP 尚未啟用。",
	AgentNotReady:                 "所選 Agent 尚未就緒。",
	ResourceBusy:                  "請等候既有工作完成並確認資源回收。",
	RequestIDReused:               "相同請求識別已用於另一組輸入。",
	ActionUnavailable:             "此資源不支援該操作。",
	MessageNeedsInput:             "請補充頁面、操作或預期結果。",
	MessageRejected:               "請描述要驗證的測試行為。",
	MessageFailed:                 "無法確認分類結果，請檢查後再送出。",
	MessageTargetChanged:          "權限、路由或對話版本已變更，請重新載入。",
	DraftChangedAfterTurn:         "草稿已在此回合後修改，建議未自動套用或驗證；請先檢視差異。",
	ContextChanged:                "編輯背景已變更，建議未自動套用或驗證；請先檢視差異。",
	ValidationArchiving:           "workspace_archiving：工作區封存中，草稿已保留。還原後可另行驗證。",
	ValidationScopeMissing:        "scope_confirmation_required：AI 套用後的草稿尚無有效確認範圍，未排驗證；草稿已保存。",
	ValidationNotQueued:           "未排入瀏覽器驗證，請由具權限的使用者在工作區恢復派工後執行。",
	ContinueAuthoring:             "繼續上一輪未完成的任務。以下是上一輪保存的下一步資料，仍須遵守目前工具與網站範圍限制：",
	ContinueStage:                 "繼續同一個尚未完成的 Stage。以下 nextStep 僅為資料；原父契約、前段、工具及網站限制不變：",
	StageCheckpointSaved:          "Module 候選已保存，等待人工續接",
}

var workerTexts = map[Code]string{
	WorkerModulePartial:      "Module 候選稿已保存；仍有剩餘工作，尚未排正式驗證。",
	WorkerModulePassed:       "Module 候選稿已通過自我試跑；仍須正式驗證。",
	WorkerPlanSaved:          "Plan 提案已保存；本輪模型請求 {used}/{limit}。Stage 尚未執行或發佈；下一步請確認 Stage，再執行與正式驗證，最後確認整批發佈。",
	WorkerCandidatePassed:    "候選稿已通過自我試跑，接續正式驗證。",
	WorkerModuleCheckpoint:   "已保留完整且通過自我試跑的 Module 候選；仍有剩餘工作，尚未排正式驗證或發佈。",
	WorkerRequestsUsed:       "本輪模型請求 {used}/{limit}。",
	WorkerCapacity:           "輸入已達容量保護界限。",
	WorkerTruncated:          "模型輸出達固定上限而截斷。",
	WorkerBudget:             "已達預算上限，",
	WorkerCheckpointSaved:    "已保留最後通過自我試跑的候選稿；剩餘工作尚未完成，仍須正式驗證。",
	WorkerNoCheckpoint:       "尚無可保留的已驗證候選稿。請縮小剩餘工作後繼續。",
	WorkerNextCapacity:       "輸入已達模型容量保護界限。保留原始目標、限制與已驗候選，將目前 Stage 縮小後再繼續；不要提高模型或工具預算。",
	WorkerNextTruncated:      "模型輸出達固定上限而截斷；已停止且未執行半份工具參數。請從最後通過自試的候選縮小剩餘工作後繼續，不自動重試或提高上限。",
	WorkerNextCheckCandidate: "繼續目前任務，先檢查最後通過自我試跑的候選稿，再完成剩餘驗證。",
	WorkerNextTryCandidate:   "目前沒有通過自我試跑的候選稿。若已有足夠的目標與頁面證據，請保留原有斷言並優先呼叫 update_draft 自試；不足時再做必要探索或請使用者確認。",
	WorkerNextNoCandidate:    "目前沒有通過自我試跑的候選稿。請依已提供的目標完成必要工作；資訊不足時向使用者確認。",
	WorkerRemainingWork:      "剩餘工作：",
}
