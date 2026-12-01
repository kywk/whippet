import type { AiAdminApi } from './aiAdminTypes';
import type { AiSupervisorApi } from './aiSupervisorTypes';
import type { AiTeamApi, RunTeam } from './aiTeamTypes';

export const SITE_ROLES = ['none', 'site_admin', 'superadmin'] as const;
export const WORKSPACE_MEMBER_ROLES = ['none', 'qa', 'workspace_admin'] as const;
export type SiteRole = typeof SITE_ROLES[number];
export type WorkspaceMemberRole = typeof WORKSPACE_MEMBER_ROLES[number];

export interface DevUser {
  id: string;
  name: string;
  role: SiteRole;
  permissions: {
    createWorkspace: boolean;
    manageUsers: boolean;
    manageSuperAdmins: boolean;
    manageSiteWorkspaces: boolean;
    manageSiteRoles: boolean;
    manageAIResources: boolean;
  };
}

export interface WorkspaceMember {
  id: string;
  name: string;
  role: WorkspaceMemberRole;
}

export interface WorkspacePermissions {
  manageTests: boolean;
  manageSettings: boolean;
  manageMembers: boolean;
  manageWorkspaceAdmins: boolean;
  manageAgentTokens: boolean;
}

export interface Workspace {
  id: string;
  name: string;
}

export const WORKSPACE_MANAGEMENT_STATES = ['active', 'archiving', 'archived'] as const;
export const WORKSPACE_ARCHIVE_MODES = ['drain', 'cancel'] as const;
export type WorkspaceManagementState = typeof WORKSPACE_MANAGEMENT_STATES[number];
export type WorkspaceArchiveMode = typeof WORKSPACE_ARCHIVE_MODES[number];

export interface WorkspaceManagement {
  state: WorkspaceManagementState;
  revision: number;
  archiveMode: WorkspaceArchiveMode | null;
  archiveStartedAt: string | null;
  archivedAt: string | null;
}

export const DEFAULT_WORKSPACE_MANAGEMENT: Readonly<WorkspaceManagement> = {
  state: 'active', revision: 1, archiveMode: null, archiveStartedAt: null, archivedAt: null,
};

export interface WorkspaceSummary extends Workspace {
  lifecycle: 'draft' | 'needs_confirmation' | 'active';
  management: WorkspaceManagement;
  permissions: WorkspacePermissions;
}

export interface ArchiveImpact {
  queuedRuns: number;
  activeRuns: number;
  externalClaims: number;
  browserLeases: number;
  unreleasedRunSlots: number;
  provisionJobs: number;
}

export interface ManagedWorkspace {
  workspace: WorkspaceSummary;
  impact: ArchiveImpact;
}

export interface ManagedWorkspaceApi {
  list(state: 'all' | WorkspaceManagementState, after: string | null, signal?: AbortSignal): Promise<{ items: WorkspaceSummary[]; nextAfter: string | null }>;
  get(workspaceId: string, signal?: AbortSignal): Promise<ManagedWorkspace>;
  rename(workspaceId: string, revision: number, name: string, signal?: AbortSignal): Promise<ManagedWorkspace>;
  archive(workspaceId: string, revision: number, mode: WorkspaceArchiveMode, signal?: AbortSignal): Promise<ManagedWorkspace>;
  restore(workspaceId: string, revision: number, signal?: AbortSignal): Promise<ManagedWorkspace>;
}

export const WORKSPACE_TEST_SCOPES = ['unknown', 'guest', 'authenticated', 'both'] as const;
export type WorkspaceTestScope = typeof WORKSPACE_TEST_SCOPES[number];

export interface WorkspaceTarget {
  name: string;
  purpose: string;
  origin: string;
  testScope: WorkspaceTestScope;
}

export interface WorkspaceSiteLogin {
  targetOrigin: string;
  loginMethod: 'form' | 'sso' | 'mfa' | 'other' | null;
  entryUrl: string | null;
  form: {
    usernameSelector: string;
    passwordSelector: string;
    submitSelector: string;
    loginRejectedSelector?: string;
    mfaSelector?: string;
  } | null;
  success: { url: string; visibleSelector: string } | null;
}

export interface WorkspaceTestAccount {
  accountId: string;
  name: string;
  role: string;
  purpose: string;
  sites: WorkspaceSiteLogin[];
}

export type WorkspaceTestAccountUpdate = Pick<WorkspaceTestAccount, 'name' | 'role' | 'purpose'> & { revision: number };

export const WORKSPACE_VERIFICATION_REASONS = [
  'scope_confirmation_required', 'login_setup_required', 'credentials_required', 'unsupported_login_method',
  'login_rejected', 'mfa_required', 'guest_accessible', 'login_not_verified', 'credential_unavailable',
  'invalid_evidence', 'timed_out', 'cancelled', 'interrupted',
] as const;
export type WorkspaceVerificationReason = typeof WORKSPACE_VERIFICATION_REASONS[number];

export interface WorkspaceSiteAccountVerification {
  accountId: string;
  state: 'pending' | 'running' | 'verified' | 'failed';
  reason: WorkspaceVerificationReason | null;
  runId: string | null;
  verifiedAt: string | null;
}

export interface WorkspaceSiteReadiness {
  targetOrigin: string;
  testScope: WorkspaceTestScope;
  ready: boolean;
  reason: 'scope_choice_required' | 'login_verification_required' | null;
  accounts: WorkspaceSiteAccountVerification[];
}

export interface WorkspaceAccountCredentials {
  accountId: string;
  configured: boolean;
  secretVersion: number | null;
}

export interface WorkspaceProposalCredentialVersion {
  baseRevision: number;
  expectedSecretVersion: number;
}

export interface WorkspaceProposalCredentialInput extends WorkspaceProposalCredentialVersion {
  username: string;
  password: string;
}

export interface WorkspaceLoginVerificationInput {
  baseRevision: number;
  requestId: string;
  accountId: string;
  targetOrigin: string;
}

export interface WorkspaceConfig {
  name: string;
  purpose: string;
  backgroundSummary: string;
  targets: WorkspaceTarget[];
  dependencies: { name: string; purpose: 'login' | 'api' | 'cdn'; origin: string }[];
  excludedOrigins: string[];
  exclusions: string;
  loginRoles: { roleId: string | null; name: string; loginMethod: 'form'; loginOrigin: string }[];
  testAccounts: WorkspaceTestAccount[];
  defaultTestUrl: string;
  timeoutMs: number;
}

export interface WorkspaceRoleRef {
  roleId: string;
  secretRef: string | null;
  secretVersion: number | null;
  configured: boolean;
}

export interface AgentToken {
  id: string;
  workspaceId: string;
  name: string;
  createdAt: string;
  revokedAt: string | null;
  lastUsedAt: string | null;
}

export interface BrowserSession {
  sessionId: string;
  leaseId: string;
  state: 'opening' | 'ready';
  createdAt: string;
  deadlineAt: string;
}

export interface AgentToolAudit {
  id: string;
  tokenId: string;
  workspaceId: string;
  toolName: string;
  decision: 'allowed' | 'denied' | 'rate_limited' | 'failed';
  occurredAt: string;
}

export type ScriptOrigin = 'ai' | 'manual' | 'legacy';
export type AuthorEngine = 'builtin' | 'external';
// Worker model loops are independent of the builtin/external task routing above.
export type AgentRuntimeEngine = 'builtin' | 'vercel' | 'pi';
export const AGENT_RUNTIME_SKILLS = ['test-author', 'workspace-author', 'acceptance-summary', 'module-authoring', 'usecase-planner'] as const;
export type AgentRuntimeSkill = typeof AGENT_RUNTIME_SKILLS[number];
export const AGENT_RUNTIME_SKILL_LABELS: Record<AgentRuntimeSkill, string> = {
  'test-author': '測試產稿', 'workspace-author': 'Workspace 訪談', 'acceptance-summary': '驗收摘要',
  'module-authoring': 'Module 產稿', 'usecase-planner': 'Use Case 規劃',
};
export interface AgentRuntimeSelection {
  profileId: string;
  skillProfiles: Partial<Record<AgentRuntimeSkill, string>>;
}
export interface AgentRuntimeProfile {
  id: string;
  engine: AgentRuntimeEngine;
  provider: string;
  model: string;
  reasoningEffort: string;
}
export interface WorkspaceAgentRuntime {
  workspaceId: string;
  revision: number;
  selection: AgentRuntimeSelection;
  profiles: AgentRuntimeProfile[];
}
export interface WorkspaceCapability { available: boolean; reason: string | null }
export interface WorkspaceCapabilities {
  aiExploration?: WorkspaceCapability;
  aiExecution?: WorkspaceCapability;
  manualExecution?: WorkspaceCapability;
  credentialLogin?: WorkspaceCapability;
}

export interface WorkspaceProposal {
  id: string;
  workspaceId: string;
  conversationId: string;
  sourceRunId: string;
  baseRevision: number;
  contextRevision: number;
  status: 'pending' | 'applied' | 'cancelled' | 'stale' | 'superseded';
  content: WorkspaceConfig;
  siteReadiness: WorkspaceSiteReadiness[];
  accountCredentials?: WorkspaceAccountCredentials[];
  scopeHash: string;
  scopeConfirmed: boolean;
  invalidationReason: string | null;
  appliedRevision: number | null;
  createdAt: string;
}

export interface WorkspaceDetail extends WorkspaceSummary, WorkspaceSettingsSnapshot {
  authorEngine: AuthorEngine;
  revision: number;
  authorizationRevision: number;
  scopeStatus: 'unconfirmed' | 'confirmed' | 'revoking';
  settings: WorkspaceConfig | null;
  siteReadiness: WorkspaceSiteReadiness[];
  conversationId: string;
  activeRunId: string | null;
  currentProposal: WorkspaceProposal | null;
  roles: WorkspaceRoleRef[];
  secretsAvailable: boolean;
  executionAvailable: boolean;
  unavailableReason: string | null;
  capabilities?: WorkspaceCapabilities;
}

export interface WorkspaceConversationData {
  id: string;
  workspaceId: string;
  ownerType: 'workspace';
  contextRevision: number;
  conversationSummary: string | null;
  messages: Message[];
  activeRunId: string | null;
}

export interface WorkspaceSite {
  name: string;
  url: string;
}

export interface WorkspaceSettingsSnapshot {
  revision: number;
  sites: WorkspaceSite[];
  defaultTestUrl: string;
  timeoutMs: number;
}

export interface WorkspaceSettingsResponse extends WorkspaceSettingsSnapshot {
  id: string;
  name: string;
}

export interface WorkspaceSettingsPatch {
  revision: number;
  sites?: WorkspaceSite[];
  defaultTestUrl?: string;
  timeoutMs?: number;
}

export interface Test {
  archived?: boolean;
  slug?: string;
  kind?: 'test' | 'module' | 'usecase';
  id: string;
  workspaceId: string;
  name: string;
  description: string;
  tags?: string[] | null;
  metadataRevision?: number;
  publishedVersionId: string | null;
  activeEditingSession?: ActiveEditingSession | null;
  deleted?: boolean;
}

export interface TestMetadataPatch {
  metadataRevision: number;
  description?: string;
  backgroundSummary?: string;
  tags?: string[];
}

export interface ActiveEditingSession {
  id: string;
  status: 'active' | 'discarding';
  draftRevision: number;
  updatedAt: string;
}

export const RUN_STATUSES = [
  'queued', 'dispatched', 'running', 'collecting', 'succeeded',
  'failed', 'cancelling', 'cancelled', 'timed_out', 'interrupted',
] as const;

export type RunStatus = typeof RUN_STATUSES[number];

export interface ModuleMetadata {
  slug: string;
  moduleKind: 'setup' | 'step' | 'page';
  exportName: string;
  signature: string;
  inputs: string;
  returns: string;
  preconditions: string;
  postconditions: string;
  harness: string;
}

export interface CatalogItem {
  testId: string;
  versionId: string;
  name: string;
  description: string;
  module: ModuleMetadata;
  validationRunId: string | null;
  validationStatus?: RunStatus;
  referencedBy: { testId: string; versionId: string }[];
}

export interface AuthorPartial {
  reason: 'budget_exhausted' | 'checkpoint_saved';
  nextStep: string;
  checkpoint?: { scriptHash: string; moduleHash?: string; selfTestPassed: true };
  appliedRevision?: number;
}

export type JsonValue = null | boolean | number | string | JsonValue[] | { [key: string]: JsonValue };
export type StageArgument = { kind: 'literal'; value: JsonValue } | { kind: 'binding'; stageId: string; path: string[] };
export interface PlanStageInput {
  id: string;
  title: string;
  action: 'reuse' | 'modify' | 'create';
  moduleTestId?: string;
  moduleVersionId?: string;
  module?: { slug: string; moduleKind: 'setup' | 'step' | 'page'; description: string };
  args: Record<string, StageArgument>;
  bind?: string;
}
export interface PlanStage extends PlanStageInput {
  decomposition?: { sourceStageId: string; ordinal: number; count: number; budget: { maxModelRequests: number; maxToolCalls: number; maxDurationMs: number; maxOutputTokens?: number } };
  status: 'pending' | 'authoring' | 'validating' | 'ready' | 'failed';
  draftRevision?: number;
  candidateVersionId?: string;
  authorRunId?: string;
  validationRunId?: string;
  error?: string;
}
export interface Plan {
 throughStageId?: string;
  id: string;
  testId: string;
  editingSessionId: string;
  revision: number;
  baseRevision: number;
  contextRevision: number;
  status: 'draft' | 'confirmed' | 'running' | 'composed' | 'done' | 'stopped';
  stages: PlanStage[];
  validationRunId?: string;
  error?: string;
}
export interface StageRetry {
  eligible: boolean;
  reason: null | 'plan_not_stopped' | 'stage_not_retryable' | 'cancelled' | 'source_unavailable' | 'session_closed' | 'reclaim_pending' | 'snapshot_mismatch' | 'prior_stage_invalid' | 'scope_unavailable' | 'split_budget_reserved';
  planRevision: number;
  source: null | { moduleTestId: string; editingSessionId: string; moduleRevision: number; moduleContextRevision: number; authorRunId: string; authorStatus: RunStatus; validationRunId: string | null; validationStatus: RunStatus | null; reclaimed: boolean };
}
export interface StageRetryInput { planRevision: number; moduleRevision: number; moduleContextRevision: number; confirmed: true; content: string }
export interface PlanSummary {
  runId: string;
  planId: string;
  planRevision: number;
  batchHash: string;
  status: RunStatus;
  stale: boolean;
  publishReady: boolean;
  message: string | null;
  description: string | null;
  backgroundSummary: string | null;
  suggestedTags?: string[];
  name: string | null;
  candidates: { testId: string; versionId: string; name: string; slug: string; moduleKind: 'setup' | 'step' | 'page'; revision: number; bundleHash: string }[];
}

export interface RunActivity {
  id: string;
  testId: string | null;
  status: RunStatus;
  createdAt: string;
  startedAt?: string;
  finishedAt?: string;
  reportUrl?: string;
  customReportEnabled?: boolean;
  kind?: 'run' | 'validation' | 'author' | 'workspace_login_verification';
  draftRevision?: number;
  editingSessionId?: string | null;
  authorMode?: 'edit' | 'summary' | 'workspace';
  authorRepliedOnly?: boolean;
  authorEngine?: AuthorEngine;
  progressEvents?: string[];
  authorPartial?: Pick<AuthorPartial, 'reason'>;
  authorPartialReason?: AuthorPartial['reason'];
}

export interface WorkspaceRunActivity extends RunActivity {
  testId: string;
}

export interface WorkspaceNamedRunActivity extends WorkspaceRunActivity {
  testName: string;
}

interface WorkspaceActivityRows {
  testIds: string[];
  items: WorkspaceRunActivity[];
}

export interface WorkspaceActivitySnapshot extends WorkspaceActivityRows {
  nextAfter: string | null;
  cursor: string | null;
}

export interface WorkspaceActivityChanges extends WorkspaceActivityRows {
  completed: WorkspaceNamedRunActivity[];
  formalChanged: boolean;
  cursor: string;
  hasMore: boolean;
}

export const WORKSPACE_FORMAL_RUN_PAGE_SIZE = 10;
export interface WorkspaceFormalRunPage extends HistoryPage<WorkspaceNamedRunActivity> {
  weekly: { total: number; passed: number; unsuccessful: number };
}

export interface Run extends RunActivity {
  team?: RunTeam;
  feedbackReportUrl?: string;
  customReportUrl?: string;
  customReportStatus?: string;
  workspaceId?: string;
  agentId?: string;
  error?: string;
  versionId?: string;
  workspaceSettings?: WorkspaceSettingsSnapshot;
  scriptOrigin?: ScriptOrigin;
  authorPartial?: AuthorPartial;
}

export const HISTORY_PAGE_SIZE = 25;
export const RUN_SUMMARY_BATCH_SIZE = 100;

export interface HistoryPage<T> {
  items: T[];
  nextAfter: string | null;
}

export type RunHistoryScope = { scope: 'formal' } | { scope: 'editing'; editingSessionId?: string };
export type RunSummaryQuery = ({ after?: string; active?: boolean } & (RunHistoryScope | { scope?: undefined })) | { ids: readonly string[] };

export function matchesRunHistoryScope(run: RunActivity, scope: RunHistoryScope): boolean {
  if (scope.scope === 'formal') return !run.kind || run.kind === 'run';
  return (run.kind === 'author' || run.kind === 'validation') &&
    (scope.editingSessionId === undefined || run.editingSessionId === scope.editingSessionId);
}

export interface Draft {
  module?: ModuleMetadata;
  testId: string;
  revision: number;
  script: string;
  updatedAt: string;
  validationRunId?: string;
  validationStatus?: RunStatus;
  reportUrl?: string;
  workspaceSettings?: WorkspaceSettingsSnapshot;
  editingSessionId?: string;
  scriptOrigin?: ScriptOrigin;
}

export interface Version {
  id: string;
  testId: string;
  revision: number;
  script: string;
  createdAt: string;
  validationRunId: string | null;
  workspaceSettings?: WorkspaceSettingsSnapshot;
  description: string | null;
  backgroundSummary: string | null;
  suggestedTags?: string[];
  summaryRunId: string | null;
  editingSessionId: string | null;
  scriptOrigin?: ScriptOrigin;
  hasCustomReport?: boolean;
  customReportPreviewId?: string;
}

export interface VersionSummary extends Pick<Version, 'id' | 'testId' | 'revision' | 'createdAt' | 'validationRunId' | 'scriptOrigin' | 'description' | 'hasCustomReport'> {
  previousVersionId: string | null;
}

export interface AcceptanceSummary {
  runId: string;
  status: RunStatus;
  revision: number;
  validationRunId: string;
  description?: string;
  backgroundSummary?: string;
  suggestedTags?: string[];
  name?: string;
  validForCurrentDraft: boolean;
}

export interface EditingSession {
  id: string;
  testId: string;
  workspaceId: string;
  status: 'active' | 'discarding' | 'discarded' | 'published';
  sourceVersionId: string | null;
  sourceVersion: { id: string; description: string | null; backgroundSummary: string | null } | null;
  conversationId: string;
  conversationSummary: string | null;
  contextRevision?: number;
  draft: Draft | null;
  summary: AcceptanceSummary | null;
  pendingRunIds: string[];
  reclaimPending: boolean;
  publishedVersionId: string | null;
  createdAt: string;
  closedAt: string | null;
  testDeleted?: boolean;
}

export interface Message {
  id: string;
  role: 'user' | 'assistant';
  content: string;
  createdAt: string;
  runId?: string;
  baseRevision?: number;
  appliedRevision?: number;
  baseScript?: string;
  proposedScript?: string;
  validationRunId?: string;
  newTestNeeded?: boolean;
}

export type VersionConversationMessage = Pick<Message, 'id' | 'role' | 'content' | 'createdAt'>;

export interface VersionConversationPage {
  messages: VersionConversationMessage[];
  nextCursor: string | null;
}

export interface Conversation {
  id: string;
  testId: string;
  messages: Message[];
  activeRunId?: string;
  editingSessionId?: string;
  similarTest?: SimilarTestSuggestion;
}

export interface ConversationPageMessage extends Omit<Message, 'baseScript' | 'proposedScript'> {
  sequence: string;
  hasProposedScript: boolean;
}

export interface ConversationPage extends Omit<Conversation, 'messages' | 'editingSessionId'> {
  editingSessionId: string;
  messages: ConversationPageMessage[];
  nextCursor: string | null;
}

export interface ConversationCursor {
  direction: 'before' | 'after';
  sequence: string;
}

export interface ConversationScript {
  baseScript?: string;
  resultScript?: string;
}

export interface SimilarTestSuggestion {
  id: string;
  testId: string;
  name: string;
  content: string;
  createdAt: string;
}

export type TestMessageSubmission = { conversationId: string } & (
  { run: Run; similarTest?: never } | { run?: never; similarTest: SimilarTestSuggestion }
);

export type SimilarTestDecision = { run: Run; test?: never } | { run?: never; test: Test };

export interface RunArtifact {
  name: string;
  kind?: string;
  size: number;
  contentType: string;
  url: string;
}

export interface CustomReportItem {
  id: string;
  stepId: string;
  timing: 'before' | 'after';
  title: string;
  description?: string;
  capture?: 'page' | 'element';
  target?: string;
  highlight?: string;
}

export interface CustomReportSettings {
  schemaVersion: 1;
  items: CustomReportItem[];
}

export interface DraftCustomReportState {
  draftRevision: number;
  stateRevision: number;
  validationReady: boolean;
  behaviorConfirmed: boolean;
  decision: 'undecided' | 'configure' | 'skip';
  candidate?: CustomReportSettings;
  latestPreviewId?: string;
  adoptedPreviewId?: string;
}

export type CustomReportDecision = 'confirm_behavior' | 'configure' | 'skip' | 'discard';

export interface CustomReportPreview {
  id: string;
  draftRevision: number;
  evidenceRunId: string;
  settings: CustomReportSettings;
  status: 'pending' | 'ready' | 'partial' | 'unavailable';
  runStatus: RunStatus;
  reportUrl?: string;
  indexUrl?: string;
  sourcePreviewId?: string;
}

interface CustomReportRevision {
  revision: number;
  stateRevision: number;
}

export interface DraftCustomReportApi {
  getState(testId: string, sessionId: string, signal?: AbortSignal): Promise<DraftCustomReportState>;
  decide(testId: string, sessionId: string, input: CustomReportRevision & { action: CustomReportDecision }, signal?: AbortSignal): Promise<DraftCustomReportState>;
  createPreview(testId: string, sessionId: string, input: CustomReportRevision & { requestId: string; sourcePreviewId?: string }, signal?: AbortSignal): Promise<CustomReportPreview>;
  getPreview(testId: string, sessionId: string, previewId: string, signal?: AbortSignal): Promise<CustomReportPreview>;
  adopt(testId: string, sessionId: string, input: CustomReportRevision & { previewId: string; requestId: string }, signal?: AbortSignal): Promise<DraftCustomReportState>;
}

export interface PublishedRunOptions {
  versionId?: string;
  customReport?: boolean;
}

export const STATUS_LABELS: Record<RunStatus, string> = {
  queued: '排隊中',
  dispatched: '已派送',
  running: '執行中',
  collecting: '整理報告中',
  succeeded: '通過',
  failed: '失敗',
  cancelling: '取消中',
  cancelled: '已取消',
  timed_out: '已逾時',
  interrupted: '執行中斷',
};

export function isActiveRun(run: Pick<RunActivity, 'status'>): boolean {
  return ['queued', 'dispatched', 'running', 'collecting', 'cancelling'].includes(run.status);
}

export function isCustomReportPreviewRun(run: Pick<RunActivity, 'kind' | 'customReportEnabled'>): boolean {
  return run.kind === 'validation' && run.customReportEnabled === true;
}

export function canWatchRun(run: Run): boolean {
  return isActiveRun(run) && run.authorMode !== 'summary' && run.authorEngine !== 'external';
}

export const SUPERVISOR_ENGINES = ['builtin', 'vercel', 'pi', 'codex'] as const;
export const SUPERVISOR_CONNECTIONS = ['waiting_connection', 'reconciling', 'online', 'offline'] as const;
export const SUPERVISOR_READINESS = ['needs_configuration', 'needs_probe', 'verifying', 'ready', 'failed'] as const;
export const SUPERVISOR_OPERATIONS = ['launch', 'dispatch', 'set_accepting', 'cancel', 'stop'] as const;
export const TEAM_RUN_KINDS = ['author', 'run', 'validation'] as const;
export const SUPERVISOR_MODEL_FIELDS = ['engine', 'provider', 'model', 'profileId', 'apiKey'] as const;
export const SUPERVISOR_REASON_LABELS = {
  waiting_connection: '等待主管報到。', heartbeat_timeout: '主管心跳已逾時。', reconciling: '主管正在同步連線狀態。',
  not_assigned: '尚未獲授權服務此 Workspace。', model_not_ready: '模型尚未就緒。', verification_required: '設定已變更，需要重新驗證。',
  key_missing: '尚無有效的模型金鑰。', provider_auth_failed: '模型供應商拒絕憑證。', provider_unavailable: '目前無法連線至模型供應商。',
  probe_failed: '模型回覆未通過驗證。', probe_timed_out: '模型驗證逾時。', worker_changed: 'Worker 版本已變更，需要重新驗證。',
  worker_unavailable: 'Worker 目前無法使用。', node_unavailable: '指定的執行節點目前無法使用。',
  claim_paused: '已暫停接單。', quota_exhausted: '已達主管配額。', no_capacity: '目前沒有可用名額。',
  workspace_archiving: 'Workspace 正在封存。', workspace_archived: 'Workspace 已封存。',
  launch_failed: 'Worker 啟動失敗。', launch_timed_out: 'Worker 啟動逾時。', cleanup_pending: '等待執行資源回收。',
  cancel_requested: '已要求取消，等待確認。', outcome_unknown: '目前無法確認執行結果。',
  token_revoked: '接入 Token 已撤銷。', action_unavailable: '目前未開放此操作。',
};

export interface WhippetApi {
  setAdminToken?: (token: string) => void;
  logout?: (signal?: AbortSignal) => Promise<void>;
  listAgentTokens?: (workspaceId: string, signal?: AbortSignal) => Promise<AgentToken[]>;
  listBrowserSessions?: (workspaceId: string, signal?: AbortSignal) => Promise<BrowserSession[]>;
  createAgentToken?: (workspaceId: string, name: string, signal?: AbortSignal) => Promise<{ token: string; agentToken: AgentToken }>;
  revokeAgentToken?: (workspaceId: string, tokenId: string, signal?: AbortSignal) => Promise<void>;
  listAgentToolAudit?: (workspaceId: string, before?: string, signal?: AbortSignal) => Promise<{ items: AgentToolAudit[]; nextCursor: string | null }>;
  getPlan?: (testId: string, editingSessionId: string, signal?: AbortSignal) => Promise<Plan | null>;
  savePlan?: (testId: string, input: { editingSessionId: string; revision: number; planRevision: number; stages: PlanStageInput[] }, signal?: AbortSignal) => Promise<Plan>;
  getStageRetry?: (planId: string, stageId: string, signal?: AbortSignal) => Promise<StageRetry>;
  continuePlanStage?: (planId: string, stageId: string, input: {planRevision: number; sourceRunId: string; moduleRevision: number; confirmed: true}, signal?: AbortSignal) => Promise<Plan>;
  retryStage?: (planId: string, stageId: string, input: StageRetryInput, signal?: AbortSignal) => Promise<Plan>;
  splitPlanStage?: (planId: string, stageId: string, input: { planRevision: number; confirmed: true; stages: PlanStageInput[] }, signal?: AbortSignal) => Promise<Plan>;
  confirmPlan?: (planId: string, planRevision: number, signal?: AbortSignal, throughStageId?: string) => Promise<Plan>;
  cancelPlan?: (planId: string, planRevision: number, signal?: AbortSignal) => Promise<Plan>;
  getPlanSummary?: (planId: string, signal?: AbortSignal) => Promise<PlanSummary | null>;
  requestPlanSummary?: (planId: string, planRevision: number, validationRunId: string, signal?: AbortSignal) => Promise<Run>;
  publishPlan?: (planId: string, planRevision: number, summaryRunId: string, signal?: AbortSignal) => Promise<{ usecaseVersion: Version; moduleVersions: Version[] }>;

  // Optional: older/mock adapters must report unavailable, never fabricate results.
  listCatalog?: (workspaceId: string, signal?: AbortSignal) => Promise<CatalogItem[]>;
  continueAuthor?: (runId: string, editingSessionId: string, revision: number, signal?: AbortSignal) => Promise<{ run: Run; conversationId: string }>;
  login(userId: string, signal?: AbortSignal): Promise<DevUser>;
  getMe(signal?: AbortSignal): Promise<DevUser>;
  listUsers(signal?: AbortSignal): Promise<DevUser[]>;
  updateUserRole(userId: string, role: SiteRole, signal?: AbortSignal): Promise<DevUser>;
  listMembers(workspaceId: string, signal?: AbortSignal): Promise<WorkspaceMember[]>;
  updateMember(workspaceId: string, userId: string, role: WorkspaceMemberRole, signal?: AbortSignal): Promise<WorkspaceMember>;
  listWorkspaces(signal?: AbortSignal): Promise<WorkspaceDetail[]>;
  adminWorkspaces?: ManagedWorkspaceApi;
  aiAdmin?: AiAdminApi;
  aiSupervisors?: AiSupervisorApi;
  aiTeam?: AiTeamApi;
  draftCustomReport?: DraftCustomReportApi;
  listTests(workspaceId: string, signal?: AbortSignal): Promise<Test[]>;
  listArchivedTests(workspaceId: string, signal?: AbortSignal): Promise<Test[]>;
  archiveTest(testId: string, signal?: AbortSignal): Promise<void>;
  getTest(testId: string, signal?: AbortSignal): Promise<Test>;
  updateTestMetadata(testId: string, patch: TestMetadataPatch, signal?: AbortSignal): Promise<Test>;
  createRun(testId: string, signal?: AbortSignal, options?: PublishedRunOptions): Promise<Run>;
  listRuns(testId: string, signal?: AbortSignal): Promise<Run[]>;
  listRunSummaries(testId: string, query: RunSummaryQuery, signal?: AbortSignal): Promise<HistoryPage<Run>>;
  listWorkspaceRunActivity(workspaceId: string, testIds?: readonly string[], signal?: AbortSignal): Promise<WorkspaceRunActivity[]>;
  getWorkspaceActivitySnapshot(workspaceId: string, after?: string, signal?: AbortSignal): Promise<WorkspaceActivitySnapshot>;
  getWorkspaceActivityChanges(workspaceId: string, cursor: string, signal?: AbortSignal): Promise<WorkspaceActivityChanges>;
  listWorkspaceFormalRuns(workspaceId: string, after?: string, signal?: AbortSignal): Promise<WorkspaceFormalRunPage>;
  getRun(runId: string, signal?: AbortSignal, workspaceId?: string): Promise<Run>;
  createTest(workspaceId: string, input: { name?: string; description?: string; kind?: 'test' | 'module' | 'usecase'; slug?: string }, signal?: AbortSignal): Promise<Test>;
  getDraft(testId: string, editingSessionId: string, signal?: AbortSignal): Promise<Draft>;
  saveDraft(testId: string, editingSessionId: string, revision: number, script: string, signal?: AbortSignal, module?: ModuleMetadata): Promise<Draft>;
  validateDraft(testId: string, editingSessionId: string, revision: number, signal?: AbortSignal): Promise<Run>;
  publishTest(testId: string, editingSessionId: string, revision: number, summaryRunId: string, signal?: AbortSignal): Promise<Version>;
  listVersions(testId: string, signal?: AbortSignal): Promise<Version[]>;
  listVersionSummaries(testId: string, after?: string, signal?: AbortSignal): Promise<HistoryPage<VersionSummary>>;
  getVersion(testId: string, versionId: string, signal?: AbortSignal): Promise<Version>;
  getVersionConversation(testId: string, versionId: string, after: string | null, signal?: AbortSignal): Promise<VersionConversationPage>;
  cancelRun(runId: string, signal?: AbortSignal): Promise<Run>;
  getConversation(testId: string, editingSessionId: string, signal?: AbortSignal): Promise<Conversation>;
  getConversationPage(testId: string, editingSessionId: string, cursor: ConversationCursor | undefined, signal?: AbortSignal): Promise<ConversationPage>;
  getConversationScript(testId: string, editingSessionId: string, conversationId: string, messageId: string, signal?: AbortSignal): Promise<ConversationScript>;
  sendMessage(testId: string, editingSessionId: string, content: string, revision: number, signal?: AbortSignal): Promise<TestMessageSubmission>;
  decideSimilarTest(testId: string, editingSessionId: string, reviewId: string, revision: number, choice: 'continue' | 'edit', signal?: AbortSignal): Promise<SimilarTestDecision>;
  getWorkspaceSettings(workspaceId: string, signal?: AbortSignal): Promise<WorkspaceSettingsResponse>;
  updateWorkspaceSettings(workspaceId: string, input: WorkspaceSettingsPatch, signal?: AbortSignal): Promise<WorkspaceSettingsResponse>;
  getRunArtifacts(runId: string, signal?: AbortSignal): Promise<RunArtifact[]>;
  startEditingSession(testId: string, signal?: AbortSignal): Promise<EditingSession>;
  getActiveEditingSession(testId: string, signal?: AbortSignal): Promise<EditingSession | null>;
  getEditingSession(testId: string, sessionId: string, signal?: AbortSignal): Promise<EditingSession>;
  discardEditingSession(testId: string, sessionId: string, revision: number, signal?: AbortSignal): Promise<EditingSession>;
  replaceDraftWithNewTest(testId: string, sessionId: string, revision: number, replyId: string, signal?: AbortSignal): Promise<{ sourceTest: Test; test: Test }>;
  requestSummary(testId: string, editingSessionId: string, revision: number, validationRunId: string, signal?: AbortSignal): Promise<Run>;
  getWorkspace(workspaceId: string, signal?: AbortSignal): Promise<WorkspaceDetail>;
  updateWorkspaceTestAccount(workspaceId: string, accountId: string, input: WorkspaceTestAccountUpdate, signal?: AbortSignal): Promise<WorkspaceDetail>;
  updateWorkspaceAuthorEngine(workspaceId: string, revision: number, authorEngine: AuthorEngine, signal?: AbortSignal): Promise<WorkspaceDetail>;
  getWorkspaceAgentRuntime?: (workspaceId: string, signal?: AbortSignal) => Promise<WorkspaceAgentRuntime>;
  updateWorkspaceAgentRuntime?: (workspaceId: string, revision: number, selection: AgentRuntimeSelection, signal?: AbortSignal) => Promise<WorkspaceAgentRuntime>;
  createWorkspace(name: string | undefined, signal?: AbortSignal): Promise<WorkspaceDetail>;
  getWorkspaceConversation(workspaceId: string, signal?: AbortSignal): Promise<WorkspaceConversationData>;
  sendWorkspaceMessage(workspaceId: string, input: { content: string; revision: number; contextRevision: number }, signal?: AbortSignal): Promise<{ run: Run; conversationId: string }>;
  getWorkspaceProposal(workspaceId: string, proposalId: string, signal?: AbortSignal): Promise<WorkspaceProposal>;
  confirmWorkspaceScope(workspaceId: string, proposalId: string, baseRevision: number, signal?: AbortSignal): Promise<WorkspaceProposal>;
  confirmWorkspaceProposal(workspaceId: string, proposalId: string, baseRevision: number, signal?: AbortSignal): Promise<{ workspace: WorkspaceDetail; proposal: WorkspaceProposal }>;
  cancelWorkspaceProposal(workspaceId: string, proposalId: string, baseRevision: number, signal?: AbortSignal): Promise<WorkspaceProposal>;
  saveWorkspaceProposalCredentials(workspaceId: string, proposalId: string, accountId: string, input: WorkspaceProposalCredentialInput, signal?: AbortSignal): Promise<WorkspaceAccountCredentials>;
  revokeWorkspaceProposalCredentials(workspaceId: string, proposalId: string, accountId: string, input: WorkspaceProposalCredentialVersion, signal?: AbortSignal): Promise<WorkspaceAccountCredentials>;
  verifyWorkspaceProposalLogin(workspaceId: string, proposalId: string, input: WorkspaceLoginVerificationInput, signal?: AbortSignal): Promise<Run>;
  saveWorkspaceCredentials(workspaceId: string, roleId: string, input: { expectedSecretVersion: number; username: string; password: string }, signal?: AbortSignal): Promise<WorkspaceRoleRef>;
  revokeWorkspaceCredentials(workspaceId: string, roleId: string, expectedSecretVersion: number, signal?: AbortSignal): Promise<{ roleId: string; secretRef: string | null; configured: boolean }>;
}
