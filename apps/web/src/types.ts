import { t } from './i18n';
import type { ServerNotice } from './notices';
import type { AgentAdminApi } from './agentTypes';
import type { ManagerApi } from './managerTypes';
import type { DelegatedEvidenceApi } from './delegatedEvidenceTypes';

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
    manageExecutionNodes: boolean;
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

export interface WorkspaceSummary extends Workspace {
  lifecycle: 'draft' | 'active';
  management: WorkspaceManagement;
  permissions: WorkspacePermissions;
}

export interface ArchiveImpact {
  queuedRuns: number;
  activeRuns: number;
  externalClaims: number;
  browserLeases: number;
  unreleasedRunSlots: number;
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

export type ScriptOrigin = 'ai' | 'manual';
export type AuthorEngine = 'builtin' | 'external';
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
  accountCredentials: WorkspaceAccountCredentials[];
  scopeHash: string;
  scopeConfirmed: boolean;
  invalidationReason: string | null;
  appliedRevision: number | null;
  createdAt: string;
}

export interface WorkspaceDetail extends WorkspaceSummary, WorkspaceSettingsSnapshot {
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
  tags: string[];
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
  notices?: ServerNotice[];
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
  workflow?: {
    revision: number; contextRevision: number; completedStages: number; lastProgressAt: string; attemptId?: string;
    phase: string; sequence: number; reasonCode?: string; actions: string[]; delayed: boolean;
    runId?: string; stageId?: string; taskId?: string; candidateVersionId?: string; bundleHash?: string;
  };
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
  errorCode?: string;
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

const stopLabels: Record<string, string> = {
  get corgi_cancel_requested() { return t('common.cancellationRequestedWaitingForAResponse'); },
  get corgi_cancel_unknown() { return t('common.cancellationResultUnknownCheckingTheOriginal'); },
  get corgi_stop_pending() { return t('common.cancelingProcessStopNotConfirmed'); },
  get corgi_release_pending() { return t('common.processStoppedSlotReleaseNotConfirmed'); },
  get corgi_stop_confirmed() { return t('common.stoppedAndSlotReleasedAskAn'); },
  get corgi_stop_missing() { return t('common.evidenceOfTheStopIsMissing'); },
  get corgi_stop_unbound() { return t('common.aTrustedRunRecordIsMissing'); },
  get corgi_stop_mismatch() { return t('common.theRunIdDoesNotMatch'); },
  get corgi_stop_invalid() { return t('common.theStopTimeIsInvalidAsk'); },
  get corgi_stop_query_failed() { return t('common.couldNotCheckTheStopStatus'); },
  get corgi_stop_conflict() { return t('common.theCancellationConflictsWithTheRun'); },
};

export function corgiStopLabel(run?: RunActivity) {
  return run?.status === 'cancelling' && run.error && Object.hasOwn(stopLabels, run.error)
    ? stopLabels[run.error] : undefined;
}

export interface RunActivity {
  error?: string;
  errorCode?: string;
  id: string;
  testId: string | null;
  status: RunStatus;
  createdAt: string;
  startedAt?: string;
  finishedAt?: string;
  reportUrl?: string;
  customReportEnabled?: boolean;
  kind: 'run' | 'validation' | 'author' | 'workspace_login_verification';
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
  feedbackReportUrl?: string;
  customReportUrl?: string;
  customReportStatus?: string;
  workspaceId?: string;
  versionId?: string;
  workspaceSettings?: WorkspaceSettingsSnapshot;
  scriptOrigin: ScriptOrigin;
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
  if (scope.scope === 'formal') return run.kind === 'run';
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
  scriptOrigin: ScriptOrigin;
}

export interface Version {
  id: string;
  testId: string;
  revision: number;
  script: string;
  createdAt: string;
  /** Null for versions loaded as seed data, which have no validation, summary or editing session. */
  validationRunId: string | null;
  workspaceSettings?: WorkspaceSettingsSnapshot;
  description: string;
  backgroundSummary: string;
  suggestedTags?: string[];
  summaryRunId: string | null;
  editingSessionId: string | null;
  scriptOrigin: ScriptOrigin;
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
  workflowSequence?: number;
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
  notices?: ServerNotice[];
  createdAt: string;
  runId?: string;
  baseRevision?: number;
  appliedRevision?: number;
  baseScript?: string;
  proposedScript?: string;
  validationRunId?: string;
  newTestNeeded?: boolean;
}

export type VersionConversationMessage = Pick<Message, 'id' | 'role' | 'content' | 'notices' | 'createdAt'>;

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
  get queued() { return t('common.queued'); },
  get dispatched() { return t('common.dispatched'); },
  get running() { return t('common.running'); },
  get collecting() { return t('common.preparingReport'); },
  get succeeded() { return t('common.passed'); },
  get failed() { return t('common.failed2'); },
  get cancelling() { return t('common.canceling'); },
  get cancelled() { return t('common.canceled'); },
  get timed_out() { return t('common.timedOut2'); },
  get interrupted() { return t('common.runInterrupted'); },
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

export type ExternalAction = 'confirm' | 'cancel' | 'background' | 'approve_validation';
export type ReviewTarget = { reviewId: string; choice?: 'reuse' | 'continue' } | { editingSessionId: string } | {
  reviewId: string;
  execution: {
    action: ExternalAction;
    planId: string;
    planRevision: number;
    revision: number;
    contextRevision: number;
    candidateId?: string;
  };
};
export interface ExternalApproval {
  approvalId: string;
  approvalExpiresAt: string;
}
export interface RunTarget {
  profileId: string;
  testId: string;
  versionId: string;
}
export interface InteractiveReview extends Partial<ExternalApproval> {
  externalActions?: string[];
  externalStatus?: string;
  stageId?: string;
  candidateId?: string;
  validationRunId?: string;
  expiresAt?: string;
  reviewId: string;
  workspaceId: string;
  profileId: string;
  userId: string;
  status: string;
  name: string;
  description: string;
  similarTestId?: string;
  similarName?: string;
  testId?: string;
  editingSessionId?: string;
  revision?: number;
  contextRevision?: number;
  planRevision?: number;
  planId?: string;
  sources: { role: string; sourceId: string; kind: string; name: string }[];
  effects: string[];
  missing: string[];
}

export interface WhippetApi {
  interactiveApprovals(workspaceId: string, signal: AbortSignal): Promise<{
    runProfiles: string[];
    items: (ExternalApproval & { profileId: string; tool: string; testId: string; versionId?: string; candidateId?: string })[];
  }>;
  approveRun(workspaceId: string, target: RunTarget, signal: AbortSignal): Promise<ExternalApproval>;
  interactiveReview(workspaceId: string, userId: string, target: ReviewTarget, signal: AbortSignal): Promise<InteractiveReview>;
  setAdminToken: (token: string) => void;
  logout: (signal?: AbortSignal) => Promise<void>;
  listAgentTokens: (workspaceId: string, signal?: AbortSignal) => Promise<AgentToken[]>;
  listBrowserSessions: (workspaceId: string, signal?: AbortSignal) => Promise<BrowserSession[]>;
  createAgentToken: (workspaceId: string, name: string, signal?: AbortSignal) => Promise<{ token: string; agentToken: AgentToken }>;
  revokeAgentToken: (workspaceId: string, tokenId: string, signal?: AbortSignal) => Promise<void>;
  listAgentToolAudit: (workspaceId: string, before?: string, signal?: AbortSignal) => Promise<{ items: AgentToolAudit[]; nextCursor: string | null }>;
  getPlan: (testId: string, editingSessionId: string, signal?: AbortSignal) => Promise<Plan | null>;
  savePlan: (testId: string, input: { editingSessionId: string; revision: number; planRevision: number; stages: PlanStageInput[] }, signal?: AbortSignal) => Promise<Plan>;
  getStageRetry: (planId: string, stageId: string, signal?: AbortSignal) => Promise<StageRetry>;
  continuePlanStage: (planId: string, stageId: string, input: {planRevision: number; sourceRunId: string; moduleRevision: number; confirmed: true}, signal?: AbortSignal) => Promise<Plan>;
  retryStage: (planId: string, stageId: string, input: StageRetryInput, signal?: AbortSignal) => Promise<Plan>;
  splitPlanStage: (planId: string, stageId: string, input: { planRevision: number; confirmed: true; stages: PlanStageInput[] }, signal?: AbortSignal) => Promise<Plan>;
  confirmPlan: (planId: string, planRevision: number, signal?: AbortSignal, throughStageId?: string) => Promise<Plan>;
  cancelPlan: (planId: string, planRevision: number, signal?: AbortSignal) => Promise<Plan>;
  getPlanSummary: (planId: string, signal?: AbortSignal) => Promise<PlanSummary | null>;
  requestPlanSummary: (planId: string, planRevision: number, validationRunId: string, signal?: AbortSignal) => Promise<Run>;
  publishPlan: (planId: string, planRevision: number, summaryRunId: string, signal?: AbortSignal) => Promise<{ usecaseVersion: Version; moduleVersions: Version[] }>;

  listCatalog: (workspaceId: string, signal?: AbortSignal) => Promise<CatalogItem[]>;
  continueAuthor: (runId: string, editingSessionId: string, revision: number, signal?: AbortSignal) => Promise<{ run: Run; conversationId: string }>;
  login(userId: string, signal?: AbortSignal): Promise<DevUser>;
  getMe(signal?: AbortSignal): Promise<DevUser>;
  listUsers(signal?: AbortSignal): Promise<DevUser[]>;
  updateUserRole(userId: string, role: SiteRole, signal?: AbortSignal): Promise<DevUser>;
  listMembers(workspaceId: string, signal?: AbortSignal): Promise<WorkspaceMember[]>;
  updateMember(workspaceId: string, userId: string, role: WorkspaceMemberRole, signal?: AbortSignal): Promise<WorkspaceMember>;
  listWorkspaces(signal?: AbortSignal): Promise<WorkspaceDetail[]>;
  adminWorkspaces: ManagedWorkspaceApi;
  managers?: ManagerApi;
  agents?: AgentAdminApi;
  draftCustomReport: DraftCustomReportApi;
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
  getRunEvidence?: DelegatedEvidenceApi['getRunEvidence']; // AA-11

  startEditingSession(testId: string, signal?: AbortSignal): Promise<EditingSession>;
  getActiveEditingSession(testId: string, signal?: AbortSignal): Promise<EditingSession | null>;
  editingEvent?(testId: string, sessionId: string, after: number, signal: AbortSignal): Promise<number | undefined>;
  getEditingSession(testId: string, sessionId: string, signal?: AbortSignal): Promise<EditingSession>;
  discardEditingSession(testId: string, sessionId: string, revision: number, signal?: AbortSignal): Promise<EditingSession>;
  replaceDraftWithNewTest(testId: string, sessionId: string, revision: number, replyId: string, signal?: AbortSignal): Promise<{ sourceTest: Test; test: Test }>;
  requestSummary(testId: string, editingSessionId: string, revision: number, validationRunId: string, signal?: AbortSignal): Promise<Run>;
  getWorkspace(workspaceId: string, signal?: AbortSignal): Promise<WorkspaceDetail>;
  updateWorkspaceTestAccount(workspaceId: string, accountId: string, input: WorkspaceTestAccountUpdate, signal?: AbortSignal): Promise<WorkspaceDetail>;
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
