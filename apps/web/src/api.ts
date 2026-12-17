import { validRepairContent, editableStage } from './plan';
import { AGENT_RUNTIME_SKILLS, HISTORY_PAGE_SIZE, matchesRunHistoryScope, RUN_STATUSES, RUN_SUMMARY_BATCH_SIZE, SITE_ROLES, WORKSPACE_ARCHIVE_MODES, WORKSPACE_FORMAL_RUN_PAGE_SIZE, WORKSPACE_MANAGEMENT_STATES, WORKSPACE_MEMBER_ROLES, WORKSPACE_TEST_SCOPES, WORKSPACE_VERIFICATION_REASONS } from './types';
import type { ManagedWorkspace, WorkspaceManagement, WorkspacePermissions, WorkspaceSiteLogin, WorkspaceSiteReadiness, WorkspaceSummary } from './types';
import type { ManagerStatus } from './managerTypes';
import { AGENT_ROLES } from './agentTypes';
import type { AgentInstance, AgentInstanceWork, AgentPairing } from './agentBridgeTypes';
import { EXEC_STAGES } from './agentExecutionTypes';
import type { ExecEligibility, ExecPolicy, ExecProbe } from './agentExecutionTypes';
import type { AgentAssignments, AgentKind, CorgiLink, CorgiParentReport, AgentPolicyView, AgentProbeResult, AgentRole, AgentSource, AgentSourceDraft } from './agentTypes';
import type { HistoryPage, RunActivity, SimilarTestSuggestion, VersionConversationMessage, VersionSummary, WorkspaceAgentRuntime, WorkspaceMember, WorkspaceNamedRunActivity, WorkspaceRunActivity } from './types';
import type { ConversationCursor, ConversationPage, ConversationPageMessage } from './types';
import type { WorkspaceAccountCredentials, WorkspaceProposalCredentialInput, WorkspaceProposalCredentialVersion } from './types';
import type { CustomReportPreview, CustomReportSettings, DraftCustomReportState } from './types';
import type { AgentToken, AgentToolAudit, AuthorEngine, BrowserSession, StageRetry, ModuleMetadata, Plan, PlanStage, PlanSummary, StageArgument, JsonValue, AuthorPartial, CatalogItem, AcceptanceSummary, ActiveEditingSession, Conversation, DevUser, Draft, EditingSession, Message, Run, RunArtifact, RunStatus, Test, Version, WhippetApi, WorkspaceCapabilities, WorkspaceCapability, WorkspaceConfig, WorkspaceConversationData, WorkspaceDetail, WorkspaceProposal, WorkspaceRoleRef, WorkspaceSettingsResponse, WorkspaceSettingsSnapshot } from './types';

export class ApiError extends Error {
  readonly code: string;
  readonly status: number;
  retryAfter = 0;

  constructor(message: string, code = 'NETWORK_ERROR', status = 0) {
    super(message);
    this.name = 'ApiError';
    this.code = code;
    this.status = status;
  }
}

export function errorMessage(error: unknown): string {
  if (error instanceof ApiError) return `${error.message}（${error.code}）`;
  return error instanceof Error ? error.message : '發生未知錯誤，請稍後重試。';
}

function record(value: unknown): Record<string, unknown> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) {
    throw new ApiError('API 回應格式不符，請確認 Server 與前端使用相同契約。', 'INVALID_RESPONSE');
  }
  return value as Record<string, unknown>;
}

function string(value: unknown): string {
  if (typeof value !== 'string') throw new ApiError('API 缺少必要欄位。', 'INVALID_RESPONSE');
  return value;
}

function optionalString(value: unknown): string | undefined {
  return value == null ? undefined : string(value);
}

function revision(value: unknown): number {
  if (typeof value !== 'number' || !Number.isSafeInteger(value) || value < 0) {
    throw new ApiError('API revision 格式不符。', 'INVALID_RESPONSE');
  }
  return value;
}

function parseStatus(value: unknown): RunStatus {
  const status = string(value);
  if (!RUN_STATUSES.some((item) => item === status)) {
    throw new ApiError(`無法辨識執行狀態：${status}`, 'INVALID_RESPONSE');
  }
  return status as RunStatus;
}

function parseAuthorEngine(value: unknown): AuthorEngine {
  return choice(value, ['builtin', 'external'] as const);
}

function parseWorkspaceAgentRuntime(value: unknown, workspaceId: string): WorkspaceAgentRuntime {
  const data = record(value);
  const selection = record(data.selection);
  const result: WorkspaceAgentRuntime = {
    workspaceId: string(data.workspaceId), revision: revision(data.revision),
    selection: {
      profileId: string(selection.profileId),
      skillProfiles: Object.fromEntries(Object.entries(record(selection.skillProfiles)).map(([skill, profile]) => [choice(skill, AGENT_RUNTIME_SKILLS), string(profile)])),
    },
    profiles: array(data.profiles, (value) => {
      const profile = record(value);
      return { id: string(profile.id), engine: choice(profile.engine, ['builtin', 'vercel', 'pi'] as const), provider: string(profile.provider), model: string(profile.model), reasoningEffort: string(profile.reasoningEffort) };
    }),
  };
  if (result.workspaceId !== workspaceId || result.revision < 1 || new Set(result.profiles.map((profile) => profile.id)).size !== result.profiles.length) {
    throw new ApiError('Runtime 設定所屬 Workspace、revision 或 profile 清單不符。', 'INVALID_RESPONSE');
  }
  // A removed profile is still a real saved selection. Let the UI show it as
  // unavailable instead of silently substituting builtin or rejecting the read.
  return result;
}

function parseWorkspaceSnapshot(value: unknown): WorkspaceSettingsSnapshot {
  const data = record(value);
  const settingsRevision = revision(data.revision);
  if (settingsRevision < 1 || !Array.isArray(data.sites) || typeof data.timeoutMs !== 'number' || !Number.isSafeInteger(data.timeoutMs) || data.timeoutMs < 1 || data.timeoutMs > 3_600_000) {
    throw new ApiError('Workspace 設定格式不符。', 'INVALID_RESPONSE');
  }
  return {
    revision: settingsRevision,
    sites: data.sites.map((value: unknown) => { const site = record(value); return { name: string(site.name), url: string(site.url) }; }),
    defaultTestUrl: string(data.defaultTestUrl), timeoutMs: data.timeoutMs,
  };
}

function parseWorkspaceSettings(value: unknown): WorkspaceSettingsResponse {
  const data = record(value);
  return { id: string(data.id), name: string(data.name), ...parseWorkspaceSnapshot(data) };
}

function bool(value: unknown): boolean {
  if (typeof value !== 'boolean') throw new ApiError('API 布林欄位格式不符。', 'INVALID_RESPONSE');
  return value;
}

function nullableString(value: unknown): string | null { return value === null ? null : string(value); }
function array<T>(value: unknown, parse: (item: unknown) => T): T[] {
  if (!Array.isArray(value)) throw new ApiError('API 清單欄位格式不符。', 'INVALID_RESPONSE');
  return value.map(parse);
}
function choice<T extends string>(value: unknown, choices: readonly T[]): T {
  if (typeof value !== 'string' || !choices.includes(value as T)) throw new ApiError('API 狀態欄位格式不符。', 'INVALID_RESPONSE');
  return value as T;
}

function parseAgentRole(value: unknown): AgentRole { return choice(value, AGENT_ROLES); }
function parseAgentSource(value: unknown): AgentSource {
  const data = record(value);
  const config = record(data.config);
  const protocol = optionalString(config.protocol);
  return {
    id: string(data.id), scope: choice(data.scope, ['site', 'workspace'] as const), ownerWorkspaceId: optionalString(data.ownerWorkspaceId),
    kind: choice(data.kind, ['direct', 'external', 'corgi'] as const) as AgentKind, name: string(data.name), enabled: bool(data.enabled),
    roles: array(data.roles, parseAgentRole), revision: revision(data.revision), version: revision(data.version), updatedAt: string(data.updatedAt),
    config: {
      baseURL: optionalString(config.baseURL), model: optionalString(config.model), engine: optionalString(config.engine),
      protocol: protocol === undefined ? undefined : choice(protocol, ['responses', 'chat_completions'] as const),
      project: optionalString(record(config.config ?? {}).project), accessClient: optionalString(record(config.config ?? {}).accessClient),
      credentialConfigured: bool(config.credentialConfigured),
    },
    configured: bool(data.configured), health: choice(data.health, ['unchecked', 'ok', 'failed'] as const),
    reason: optionalString(data.reason), checkedAt: optionalString(data.checkedAt),
  };
}
function parseAgentPolicy(value: unknown): AgentPolicyView {
  const data = record(value);
  const policy = record(data.policy);
  const defaults = record(data.defaults);
  return {
    policy: {
      allowedOrigins: array(policy.allowedOrigins ?? [], string), allowWorkspaceDirect: bool(policy.allowWorkspaceDirect),
      allowWorkspaceExternal: bool(policy.allowWorkspaceExternal), revision: revision(policy.revision),
    },
    defaults: { 'workspace-setup': nullableString(defaults['workspace-setup'] ?? null), 'qa-author': nullableString(defaults['qa-author'] ?? null) },
    grants: array(data.grants ?? [], (item) => {
      const g = record(item);
      return { sourceId: string(g.sourceId), workspaces: array(g.workspaces ?? [], (w) => { const x = record(w); return { workspaceId: string(x.workspaceId), roles: array(x.roles, parseAgentRole) }; }) };
    }),
  };
}
function parseAgentAssignments(value: unknown): AgentAssignments {
  const data = record(value);
  return {
    revision: revision(data.revision),
    assignments: array(data.assignments, (item) => {
      const a = record(item);
      return {
        role: parseAgentRole(a.role), state: choice(a.state, ['assigned', 'pending_setup', 'unassigned'] as const), sourceId: optionalString(a.sourceId),
        sourceVersion: typeof a.sourceVersion === 'number' ? a.sourceVersion : undefined, sourceName: optionalString(a.sourceName),
        sourceKind: a.sourceKind === undefined ? undefined : choice(a.sourceKind, ['direct', 'external', 'corgi'] as const),
        usable: bool(a.usable), reason: optionalString(a.reason),
      };
    }),
  };
}
const CORGI_STATUSES = ['creating', 'pending_setup', 'partial', 'available', 'unavailable', 'paused', 'archived', 'no_access'] as const;
function parseCorgiLink(value: unknown): CorgiLink {
  const d = record(value);
  return {
    linkId: string(d.linkId), workspaceId: string(d.workspaceId), sourceId: string(d.sourceId), externalProjectId: string(d.externalProjectId),
    projectId: optionalString(d.projectId), status: choice(d.status, CORGI_STATUSES), revision: revision(d.revision),
    lastCheckedAt: optionalString(d.lastCheckedAt), reason: optionalString(d.reason), traceId: optionalString(d.traceId), retryAt: optionalString(d.retryAt),
    configured: optionalNumber(d.configured) ?? 0, available: optionalNumber(d.available) ?? 0, total: optionalNumber(d.total) ?? 0,
    requirements: array(d.requirements ?? [], (item) => {
      const r = record(item);
      return { name: string(r.name), available: bool(r.available), reason: optionalString(r.reason), pendingApproval: r.pendingApproval === true };
    }),
  };
}
function parseCorgiReport(value: unknown): CorgiParentReport {
  const d = record(value);
  return {
    operation: choice(d.operation, ['validate', 'plan', 'register'] as const), ok: bool(d.ok), manifestHash: optionalString(d.manifestHash),
    traceId: optionalString(d.traceId), checkedAt: string(d.checkedAt), accessClient: optionalString(d.accessClient), projectId: optionalString(d.projectId),
    registrationId: optionalString(d.registrationId),
    checks: array(d.checks ?? [], (item) => {
      const c = record(item);
      return { check: string(c.check), status: choice(c.status, ['ok', 'failed', 'pending', 'skipped'] as const), reason: optionalString(c.reason), detail: optionalString(c.detail) };
    }),
  };
}
function parseAgentProbe(value: unknown): AgentProbeResult {
  const data = record(value);
  return {
    traceId: string(data.traceId), checkedAt: string(data.checkedAt),
    items: array(data.items ?? [], (item) => {
      const i = record(item);
      return { check: string(i.check), status: choice(i.status, ['ok', 'failed', 'unsupported'] as const), reason: optionalString(i.reason), latencyMs: typeof i.latencyMs === 'number' ? i.latencyMs : undefined };
    }),
  };
}
function optionalNumber(value: unknown): number | undefined {
  if (value == null) return undefined;
  if (typeof value !== 'number' || !Number.isFinite(value)) throw new ApiError('API 數字欄位格式不符。', 'INVALID_RESPONSE');
  return value;
}
function parseAgentPairing(value: unknown): AgentPairing {
  const data = record(value);
  return {
    code: string(data.code), expiresAt: string(data.expiresAt), installCommand: string(data.installCommand),
    installSteps: data.installSteps == null ? [] : array(data.installSteps, string),
  };
}
function parseAgentWork(value: unknown): AgentInstanceWork {
  const data = record(value);
  return {
    attemptId: string(data.attemptId), runId: optionalString(data.runId), workspaceId: optionalString(data.workspaceId), stage: optionalString(data.stage),
    phase: choice(data.phase, ['leased', 'running', 'cancelling', 'reconciling', 'collecting', 'closed'] as const),
    leaseExpiresAt: optionalString(data.leaseExpiresAt), reclaimed: data.reclaimed === true,
  };
}
function parseAgentInstance(value: unknown): AgentInstance {
  const data = record(value);
  const caps = data.capabilities == null ? {} : record(data.capabilities);
  return {
    id: string(data.id), name: optionalString(data.name), state: choice(data.state, ['pending', 'connected', 'revoked'] as const),
    version: optionalString(data.version), skills: caps.skills == null ? [] : array(caps.skills, string), playwright: optionalString(caps.playwright),
    browsers: caps.browsers == null ? [] : array(caps.browsers, string), capacity: optionalNumber(data.capacity) ?? 0,
    activeAttempts: optionalNumber(data.activeAttempts) ?? 0, generation: optionalNumber(data.generation), heartbeatSeconds: optionalNumber(data.heartbeatSeconds),
    pairedAt: optionalString(data.pairedAt), lastSeenAt: optionalString(data.lastSeenAt), revokedAt: optionalString(data.revokedAt),
    work: data.work == null ? [] : array(data.work, parseAgentWork),
  };
}
function parseExecPolicy(value: unknown): ExecPolicy {
  const d = record(value);
  const dir = record(d.directory);
  return {
    revision: revision(d.revision), scopeRevision: optionalNumber(d.scopeRevision) ?? 0, accountRevision: optionalNumber(d.accountRevision) ?? 0,
    directory: { mode: choice(dir.mode, ['existing', 'isolated'] as const), rootId: optionalString(dir.rootId), relativePath: optionalString(dir.relativePath), access: choice(dir.access, ['read', 'read_write'] as const) },
    origins: array(d.origins ?? [], string),
    siteChecks: array(d.siteChecks ?? [], (x) => { const c = record(x); return { origin: string(c.origin), path: optionalString(c.path), marker: optionalString(c.marker) }; }),
    stages: array(d.stages ?? [], (x) => choice(x, EXEC_STAGES)),
    accounts: array(d.accounts ?? [], (x) => {
      const a = record(x); const disc = a.disclosure == null ? undefined : record(a.disclosure);
      return { accountId: string(a.accountId), origin: string(a.origin), credentialMode: choice(a.credentialMode, ['managed', 'agent_tool', 'agent_direct'] as const),
        disclosure: disc && { approvedBy: string(disc.approvedBy), environmentHash: string(disc.environmentHash), approvedAt: string(disc.approvedAt) } };
    }),
    requireManagedRecheck: d.requireManagedRecheck === true, environmentHash: optionalString(d.environmentHash), updatedAt: optionalString(d.updatedAt),
  };
}
function parseExecProbe(value: unknown): ExecProbe {
  const d = record(value);
  const result = d.result == null ? {} : record(d.result);
  return {
    probeId: string(d.probeId), status: choice(d.status, ['pending', 'passed', 'failed', 'expired'] as const), expiresAt: string(d.expiresAt), createdAt: optionalString(d.createdAt),
    completedAt: optionalString(d.completedAt), scopeRevision: optionalNumber(d.scopeRevision) ?? 0, environmentHash: optionalString(d.environmentHash),
    items: result.items == null ? [] : array(result.items, (x) => { const i = record(x); return { check: string(i.check), target: optionalString(i.target), status: choice(i.status, ['ok', 'failed'] as const), reason: optionalString(i.reason) }; }),
    browser: optionalString(result.browser),
  };
}
function parseExecEligibility(value: unknown): ExecEligibility {
  const d = record(value); const m = record(d.managedAlternative);
  return { stage: choice(d.stage, EXEC_STAGES), eligible: d.eligible === true, reasons: array(d.reasons ?? [], string), requireManagedRecheck: d.requireManagedRecheck === true,
    managedAlternative: { available: m.available === true, requiresExplicitChoice: m.requiresExplicitChoice !== false, note: optionalString(m.note) ?? '' } };
}
function agentSourceBase(workspaceId: string | undefined): string {
  return workspaceId ? `/workspaces/${encodeURIComponent(workspaceId)}/agent-sources` : '/admin/agent-sources';
}
function agentRequestId(): string { return crypto.randomUUID(); }
function agentConfigBody(config: Partial<AgentSourceDraft['config']>) {
  const { baseURL, protocol, model, engine, secret, rotateSecret, project, accessClient } = config;
  const secrets = { ...(secret ? { secret } : {}), ...(rotateSecret ? { rotateSecret } : {}) };
  // Corgi 母案：位址是 Gateway URL，專案與 Access Client 放 config；不送模型欄位。
  if (project !== undefined) return { baseURL, config: { project, ...(accessClient ? { accessClient } : {}) }, ...secrets };
  return { baseURL, protocol, model, engine, ...secrets };
}

function parseUser(value: unknown): DevUser {
  const data = record(value);
  const permissions = record(data.permissions);
  return {
    id: string(data.id), name: string(data.name), role: choice(data.role, SITE_ROLES),
    permissions: {
      createWorkspace: bool(permissions.createWorkspace),
      manageUsers: bool(permissions.manageUsers),
      manageSuperAdmins: bool(permissions.manageSuperAdmins),
      manageSiteWorkspaces: permissions.manageSiteWorkspaces === undefined ? false : bool(permissions.manageSiteWorkspaces),
      manageSiteRoles: permissions.manageSiteRoles === undefined ? false : bool(permissions.manageSiteRoles),
      manageExecutionNodes: permissions.manageExecutionNodes === undefined ? false : bool(permissions.manageExecutionNodes),
    },
  };
}

function parseMember(value: unknown): WorkspaceMember {
  const data = record(value);
  return { id: string(data.id), name: string(data.name), role: choice(data.role, WORKSPACE_MEMBER_ROLES) };
}

function parseWorkspaceSiteLogin(value: unknown): WorkspaceSiteLogin {
  const data = record(value);
  const form = data.form === null ? null : record(data.form);
  const success = data.success === null ? null : record(data.success);
  return {
    targetOrigin: string(data.targetOrigin), entryUrl: nullableString(data.entryUrl),
    loginMethod: data.loginMethod === null ? null : choice(data.loginMethod, ['form', 'sso', 'mfa', 'other'] as const),
    form: form && {
      usernameSelector: string(form.usernameSelector), passwordSelector: string(form.passwordSelector),
      submitSelector: string(form.submitSelector),
      loginRejectedSelector: form.loginRejectedSelector === undefined ? undefined : string(form.loginRejectedSelector),
      mfaSelector: form.mfaSelector === undefined ? undefined : string(form.mfaSelector),
    },
    success: success && { url: string(success.url), visibleSelector: string(success.visibleSelector) },
  };
}

function parseWorkspaceSiteReadiness(value: unknown): WorkspaceSiteReadiness[] {
  return array(value, (entry) => {
    const site = record(entry);
    return {
      targetOrigin: string(site.targetOrigin), testScope: choice(site.testScope, WORKSPACE_TEST_SCOPES), ready: bool(site.ready),
      reason: site.reason === null ? null : choice(site.reason, ['scope_choice_required', 'login_verification_required'] as const),
      accounts: array(site.accounts, (value) => {
        const account = record(value);
        return {
          accountId: string(account.accountId), state: choice(account.state, ['pending', 'running', 'verified', 'failed'] as const),
          reason: account.reason === null ? null : choice(account.reason, WORKSPACE_VERIFICATION_REASONS),
          runId: nullableString(account.runId), verifiedAt: nullableString(account.verifiedAt),
        };
      }),
    };
  });
}

function parseWorkspaceConfig(value: unknown): WorkspaceConfig {
  const data = record(value);
  const timeoutMs = revision(data.timeoutMs);
  if (timeoutMs < 1 || timeoutMs > 3_600_000) throw new ApiError('Workspace 逾時格式不符。', 'INVALID_RESPONSE');
  return {
    name: string(data.name), purpose: string(data.purpose), backgroundSummary: string(data.backgroundSummary),
    targets: array(data.targets, (value) => {
      const item = record(value);
      return {
        name: string(item.name), purpose: string(item.purpose), origin: string(item.origin),
        testScope: choice(item.testScope, WORKSPACE_TEST_SCOPES),
      };
    }),
    dependencies: array(data.dependencies, (value) => { const item = record(value); return { name: string(item.name), purpose: choice(item.purpose, ['login', 'api', 'cdn'] as const), origin: string(item.origin) }; }),
    excludedOrigins: array(data.excludedOrigins, string), exclusions: string(data.exclusions),
    loginRoles: array(data.loginRoles, (value) => { const item = record(value); return { roleId: nullableString(item.roleId), name: string(item.name), loginMethod: choice(item.loginMethod, ['form'] as const), loginOrigin: string(item.loginOrigin) }; }),
    testAccounts: array(data.testAccounts, (value) => {
      const account = record(value);
      return { accountId: string(account.accountId), name: string(account.name), role: string(account.role), purpose: string(account.purpose), sites: array(account.sites, parseWorkspaceSiteLogin) };
    }),
    defaultTestUrl: string(data.defaultTestUrl), timeoutMs,
  };
}

function parseWorkspaceRole(value: unknown): WorkspaceRoleRef {
  const data = record(value);
  const role = { roleId: string(data.roleId), secretRef: nullableString(data.secretRef), secretVersion: data.secretVersion === null ? null : revision(data.secretVersion), configured: bool(data.configured) };
  if (role.configured && (!role.secretRef || !role.secretVersion)) throw new ApiError('已設定角色缺少有效機密參照。', 'INVALID_RESPONSE');
  return role;
}

function parseWorkspaceAccountCredentials(value: unknown): WorkspaceAccountCredentials {
  const data = record(value);
  const secretVersion = data.secretVersion === null ? null : positiveRevision(data.secretVersion);
  const configured = bool(data.configured);
  if (configured && secretVersion === null) throw new ApiError('已設定的帳號缺少憑證版本。', 'INVALID_RESPONSE');
  return { accountId: string(data.accountId), configured, secretVersion };
}

function parseWorkspaceProposal(value: unknown): WorkspaceProposal {
  const data = record(value);
  return {
    id: string(data.id), workspaceId: string(data.workspaceId), conversationId: string(data.conversationId), sourceRunId: string(data.sourceRunId),
    baseRevision: revision(data.baseRevision), contextRevision: revision(data.contextRevision),
    status: choice(data.status, ['pending', 'applied', 'cancelled', 'stale', 'superseded'] as const), content: parseWorkspaceConfig(data.content),
    siteReadiness: parseWorkspaceSiteReadiness(data.siteReadiness),
    accountCredentials: array(data.accountCredentials, parseWorkspaceAccountCredentials),
    scopeHash: string(data.scopeHash), scopeConfirmed: bool(data.scopeConfirmed), invalidationReason: nullableString(data.invalidationReason),
    appliedRevision: data.appliedRevision === null ? null : revision(data.appliedRevision), createdAt: string(data.createdAt),
  };
}

function parseWorkspacePermissions(value: unknown): WorkspacePermissions {
  const permissions = record(value);
  return {
    manageTests: bool(permissions.manageTests), manageSettings: bool(permissions.manageSettings),
    manageMembers: bool(permissions.manageMembers), manageWorkspaceAdmins: bool(permissions.manageWorkspaceAdmins),
    manageAgentTokens: bool(permissions.manageAgentTokens),
  };
}

function parseWorkspaceManagement(value: unknown): WorkspaceManagement {
  const data = record(value);
  const managementRevision = revision(data.revision);
  if (managementRevision < 1) throw new ApiError('Workspace 管理版本格式不符。', 'INVALID_RESPONSE');
  return {
    state: choice(data.state, WORKSPACE_MANAGEMENT_STATES), revision: managementRevision,
    archiveMode: data.archiveMode === null ? null : choice(data.archiveMode, WORKSPACE_ARCHIVE_MODES),
    archiveStartedAt: nullableString(data.archiveStartedAt), archivedAt: nullableString(data.archivedAt),
  };
}

function parseWorkspaceSummary(value: unknown): WorkspaceSummary {
  const data = record(value);
  return {
    id: string(data.id), name: string(data.name), lifecycle: choice(data.lifecycle, ['draft', 'active'] as const),
    management: parseWorkspaceManagement(data.management), permissions: parseWorkspacePermissions(data.permissions),
  };
}

function parseManagedWorkspace(value: unknown, workspaceId: string): ManagedWorkspace {
  const data = record(value);
  const workspace = parseWorkspaceSummary(data.workspace);
  if (workspace.id !== workspaceId) throw new ApiError('Workspace 回應不符。', 'WORKSPACE_CONFLICT');
  const impact = record(data.impact);
  return { workspace, impact: {
    queuedRuns: revision(impact.queuedRuns), activeRuns: revision(impact.activeRuns), externalClaims: revision(impact.externalClaims),
    browserLeases: revision(impact.browserLeases), unreleasedRunSlots: revision(impact.unreleasedRunSlots),
  } };
}

const aiErrors: Record<string, string> = {
  invalid_request: '請檢查輸入欄位。', protected_transport_required: 'Server 尚未確認此連線的傳輸保護。',
  unauthorized: '登入已失效，請重新登入。', forbidden: '目前身分無法執行此操作。', not_found: '找不到此資源。',
  stale_revision: '資料版本已變更，請確認重新載入的狀態後再操作。', conflict: '資源目前的狀態無法執行這項操作。',
  workspace_archiving: 'Workspace 正在封存。', workspace_archived: 'Workspace 已封存。',
  action_unavailable: '此資源目前未開放這項操作。', resource_busy: '仍有工作或資源待結案，請等候回收。',
  agent_not_ready: 'Agent 尚未就緒。', credential_unavailable: '憑證已失效、撤銷，或版本已變更。',
  idempotency_conflict: '此請求編號已有不同內容，請確認原操作的結果。', unsupported_combination: '目前未提供這個執行設定組合。',
  disabled: 'Server 尚未啟用此功能。', secrets_unavailable: 'Server 的機密儲存服務目前無法使用。', rate_limited: '請求過於頻繁，請稍候再試。',
  HTTP_401: '登入已失效，請重新登入。', HTTP_403: '目前身分無法執行此操作。', HTTP_404: '找不到此 AI 管理介面或資源。',
};

function positiveRevision(value: unknown): number {
  const result = revision(value);
  if (result < 1) throw new ApiError('AI 管理版本格式不符。', 'INVALID_RESPONSE');
  return result;
}

const nullableCount = (value: unknown) => value === null ? null : revision(value);

function parseManager(value: unknown): ManagerStatus {
  const data = record(value);
  const capacity = record(data.capacity);
  return {
    id: string(data.id), name: string(data.name), revision: positiveRevision(data.revision),
    workspaceIds: data.workspaceIds === null ? null : array(data.workspaceIds, string),
    connection: choice(data.connection, ['online', 'offline', 'waiting_connection'] as const),
    control: choice(data.control, ['enabled', 'paused', 'draining', 'removed'] as const),
    lastActivityAt: nullableString(data.lastActivityAt),
    capacity: { total: nullableCount(capacity.total), occupied: revision(capacity.occupied), available: nullableCount(capacity.available) },
    allowedActions: array(data.allowedActions, action => choice(action, ['assign', 'pause_dispatch', 'resume_dispatch', 'drain_remove'] as const)),
  };
}

function parseAiPage<T>(value: unknown, parse: (item: unknown) => T): { items: T[]; nextAfter: string | null } {
  const data = record(value);
  return { items: array(data.items, parse), nextAfter: nullableString(data.nextAfter) };
}

function parseWorkspaceDetail(value: unknown): WorkspaceDetail {
  const data = record(value);
  const result: WorkspaceDetail = {
    ...parseWorkspaceSettings(data), lifecycle: choice(data.lifecycle, ['draft', 'active'] as const),
    management: parseWorkspaceManagement(data.management),
    authorizationRevision: revision(data.authorizationRevision), scopeStatus: choice(data.scopeStatus, ['unconfirmed', 'confirmed', 'revoking'] as const),
    settings: data.settings === null ? null : parseWorkspaceConfig(data.settings), conversationId: string(data.conversationId), activeRunId: nullableString(data.activeRunId),
    siteReadiness: parseWorkspaceSiteReadiness(data.siteReadiness),
    currentProposal: data.currentProposal === null ? null : parseWorkspaceProposal(data.currentProposal), roles: array(data.roles, parseWorkspaceRole),
    secretsAvailable: bool(data.secretsAvailable),
    capabilities: parseCapabilities(data.capabilities),
    permissions: parseWorkspacePermissions(data.permissions),
  };
  if (result.currentProposal && result.currentProposal.workspaceId !== result.id) throw new ApiError('提案所屬 Workspace 不符。', 'WORKSPACE_CONFLICT');
  return result;
}

function parseCapabilities(value: unknown): WorkspaceCapabilities | undefined {
  if (value == null) return undefined;
  const data = record(value);
  function capability(value: unknown): WorkspaceCapability | undefined {
    if (value == null) return undefined;
    const item = record(value);
    if (item.available == null || item.reason === undefined) return undefined;
    return { available: bool(item.available), reason: nullableString(item.reason) };
  }
  return { aiExploration: capability(data.aiExploration), aiExecution: capability(data.aiExecution), manualExecution: capability(data.manualExecution), credentialLogin: capability(data.credentialLogin) };
}

function parseWorkspaceConversation(value: unknown): WorkspaceConversationData {
  const data = record(value);
  return {
    id: string(data.id), workspaceId: string(data.workspaceId), ownerType: choice(data.ownerType, ['workspace'] as const),
    contextRevision: revision(data.contextRevision), conversationSummary: nullableString(data.conversationSummary),
    messages: array(data.messages, parseMessage), activeRunId: nullableString(data.activeRunId),
  };
}

function parseTest(value: unknown): Test {
  const data = record(value);
  return {
    id: string(data.id), workspaceId: string(data.workspaceId), name: string(data.name),
    slug: data.kind === 'module' ? string(data.slug) : optionalString(data.slug),
    kind: data.kind == null ? 'test' : choice(data.kind, ['test', 'module', 'usecase'] as const),
    description: optionalString(data.description) ?? '',
    tags: array(data.tags, string),
    metadataRevision: data.metadataRevision == null ? undefined : revision(data.metadataRevision),
    publishedVersionId: optionalString(data.publishedVersionId) || null,
    activeEditingSession: data.activeEditingSession === undefined ? undefined : data.activeEditingSession === null ? null : parseActiveSession(data.activeEditingSession),
    deleted: data.deleted === true,
    archived: data.archived === true,
  };
}

function parsePlanStage(value: unknown): PlanStage {
  const data = record(value);
  const split = data.decomposition == null ? undefined : record(data.decomposition);
  const budget = split ? record(split.budget) : undefined;
  const decomposition = split && budget ? { sourceStageId: string(split.sourceStageId), ordinal: revision(split.ordinal), count: revision(split.count), budget: {
    maxModelRequests: revision(budget.maxModelRequests), maxToolCalls: revision(budget.maxToolCalls), maxDurationMs: revision(budget.maxDurationMs),
    ...(budget.maxOutputTokens == null ? {} : { maxOutputTokens: revision(budget.maxOutputTokens) }) } } : undefined;
  if (decomposition && (decomposition.count !== 2 || decomposition.ordinal < 1 || decomposition.ordinal > decomposition.count || decomposition.budget.maxModelRequests < 1 || decomposition.budget.maxDurationMs < 1)) throw new ApiError('Stage 拆分額度格式不符。', 'INVALID_RESPONSE');
  const module = data.module == null ? undefined : record(data.module);
  const args = Object.fromEntries(Object.entries(record(data.args)).map(([key, value]) => {
    const arg = record(value);
    const kind = choice(arg.kind, ['literal', 'binding'] as const);
    if (kind === 'literal' && !Object.hasOwn(arg, 'value')) throw new ApiError('Stage literal 缺少 value。', 'INVALID_RESPONSE');
    const parsed: StageArgument = kind === 'literal' ? { kind, value: arg.value as JsonValue } : { kind, stageId: string(arg.stageId), path: array(arg.path, string) };
    return [key, parsed];
  }));
  return { id: string(data.id), title: string(data.title), decomposition, action: choice(data.action, ['reuse', 'modify', 'create'] as const),
    status: choice(data.status, ['pending', 'authoring', 'validating', 'ready', 'failed'] as const),
    moduleTestId: optionalString(data.moduleTestId), moduleVersionId: optionalString(data.moduleVersionId),
    module: module ? { slug: string(module.slug), moduleKind: choice(module.moduleKind, ['setup', 'step', 'page'] as const), description: string(module.description) } : undefined,
    args, bind: optionalString(data.bind), draftRevision: data.draftRevision == null ? undefined : revision(data.draftRevision),
    candidateVersionId: optionalString(data.candidateVersionId), authorRunId: optionalString(data.authorRunId), validationRunId: optionalString(data.validationRunId), error: optionalString(data.error) };
}
function parseStageRetry(value: unknown): StageRetry {
  const data = record(value);
  const eligible = bool(data.eligible);
  const reason = data.reason === null ? null : choice(data.reason, ['plan_not_stopped', 'stage_not_retryable', 'cancelled', 'source_unavailable', 'session_closed', 'reclaim_pending', 'snapshot_mismatch', 'prior_stage_invalid', 'scope_unavailable', 'split_budget_reserved'] as const);
  const planRevision = revision(data.planRevision);
  const raw = data.source === null ? null : record(data.source);
  const source = raw && { moduleTestId: string(raw.moduleTestId), editingSessionId: string(raw.editingSessionId), moduleRevision: revision(raw.moduleRevision), moduleContextRevision: revision(raw.moduleContextRevision), authorRunId: string(raw.authorRunId), authorStatus: parseStatus(raw.authorStatus), validationRunId: nullableString(raw.validationRunId), validationStatus: raw.validationStatus === null ? null : parseStatus(raw.validationStatus), reclaimed: bool(raw.reclaimed) };
  const failed = (status: string | null) => status === 'failed' || status === 'timed_out';
  if (planRevision < 1 || (source && (source.moduleRevision < 1 || !source.moduleTestId || !source.editingSessionId || !source.authorRunId || ((source.validationRunId === null) !== (source.validationStatus === null)))) || (eligible ? reason !== null || !source || !source.reclaimed || !(failed(source.authorStatus) || (source.authorStatus === 'succeeded' && failed(source.validationStatus))) : reason === null)) throw new ApiError('Stage 重試資格回應不符。', 'INVALID_RESPONSE');
  return { eligible, reason, planRevision, source };
}
function parsePlan(value: unknown): Plan {
  const data = record(value);
  const stages = array(data.stages, parsePlanStage);
  const w = data.workflow == null ? undefined : record(data.workflow);
  if (w && (w.planId !== data.id || w.editingSessionId !== data.editingSessionId || w.testId !== data.testId || w.planRevision !== data.revision)) throw new ApiError('計畫進度不符，請重新載入。', 'INVALID_RESPONSE');
  const workflow = w && {
    phase: choice(w.phase, ['preparing','running','awaiting_input','awaiting_confirmation','reconciling','blocked','ready_to_publish','published'] as const),
    revision: revision(w.revision), contextRevision: revision(w.contextRevision), completedStages: revision(w.completedStages),
    lastProgressAt: string(w.lastProgressAt), attemptId: optionalString(w.attemptId),
    sequence: revision(w.sequence), actions: array(w.actions, string), reasonCode: optionalString(w.reasonCode), delayed: bool(w.delayed),
    runId: optionalString(w.runId), taskId: optionalString(w.taskId), stageId: optionalString(w.stageId),
    candidateVersionId: optionalString(w.candidateVersionId), bundleHash: w.bundleHash == null ? undefined : hash(w.bundleHash),
  };
  if (!stages.length || stages.length > 32 || new Set(stages.map((stage) => stage.id)).size !== stages.length) throw new ApiError('Plan Stage 清單格式不符。', 'INVALID_RESPONSE');
  return { workflow, id: string(data.id), testId: string(data.testId), editingSessionId: string(data.editingSessionId),
    revision: revision(data.revision), baseRevision: revision(data.baseRevision), contextRevision: revision(data.contextRevision),
    status: choice(data.status, ['draft', 'confirmed', 'running', 'composed', 'done', 'stopped'] as const), stages, throughStageId: optionalString(data.throughStageId),
    validationRunId: optionalString(data.validationRunId), error: optionalString(data.error) };
}
function hash(value: unknown): string {
  const result = string(value);
  if (!/^[a-f0-9]{64}$/.test(result)) throw new ApiError('批次摘要 hash 格式不符。', 'INVALID_RESPONSE');
  return result;
}
function parsePlanSummary(value: unknown): PlanSummary {
  const data = record(value);
  const candidates = array(data.candidates, (value) => {
    const item = record(value);
    return { testId: string(item.testId), versionId: string(item.versionId), name: string(item.name), slug: string(item.slug),
      moduleKind: choice(item.moduleKind, ['setup', 'step', 'page'] as const), revision: revision(item.revision), bundleHash: hash(item.bundleHash) };
  });
  if (candidates.length > 32) throw new ApiError('批次候選清單超過上限。', 'INVALID_RESPONSE');
  return { runId: string(data.runId), planId: string(data.planId), planRevision: revision(data.planRevision), batchHash: hash(data.batchHash),
    status: parseStatus(data.status), stale: bool(data.stale), publishReady: bool(data.publishReady),
    message: nullableString(data.message), description: nullableString(data.description), backgroundSummary: nullableString(data.backgroundSummary), name: nullableString(data.name),
    suggestedTags: data.suggestedTags == null ? undefined : array(data.suggestedTags, string), candidates };
}

function parseAuthorPartial(value: unknown): AuthorPartial {
  const data = record(value);
  const nextStep = string(data.nextStep);
  if (!nextStep.trim() || new TextEncoder().encode(nextStep).length > 8192) throw new ApiError('partial 下一步格式不符。', 'INVALID_RESPONSE');
  let checkpoint: AuthorPartial['checkpoint'];
  if (data.checkpoint != null) {
    const item = record(data.checkpoint);
    const scriptHash = string(item.scriptHash);
    if (!/^[a-f0-9]{64}$/.test(scriptHash) || item.selfTestPassed !== true) throw new ApiError('partial checkpoint 格式不符。', 'INVALID_RESPONSE');
    const moduleHash = Object.hasOwn(item, 'moduleHash') ? string(item.moduleHash) : undefined;
    if (moduleHash !== undefined && !/^[a-f0-9]{64}$/.test(moduleHash)) throw new ApiError('Module checkpoint 格式不符。', 'INVALID_RESPONSE');
    checkpoint = { scriptHash, ...(moduleHash ? { moduleHash } : {}), selfTestPassed: true };
  }
  const reason = choice(data.reason, ['budget_exhausted', 'checkpoint_saved'] as const);
  if (reason === 'checkpoint_saved' && !checkpoint?.moduleHash) throw new ApiError('Module checkpoint 缺少完整候選引用。', 'INVALID_RESPONSE');
  return { reason, nextStep, checkpoint,
    appliedRevision: data.appliedRevision == null ? undefined : revision(data.appliedRevision) };
}

function parseCatalogItem(value: unknown): CatalogItem {
  const data = record(value);
  const module = record(data.module);
  return {
    testId: string(data.testId), versionId: string(data.versionId), name: string(data.name), description: string(data.description),
    module: parseModule(module),
    validationRunId: nullableString(data.validationRunId), validationStatus: data.validationStatus === '' || data.validationStatus == null ? undefined : parseStatus(data.validationStatus),
    referencedBy: array(data.referencedBy, (value) => { const item = record(value); return { testId: string(item.testId), versionId: string(item.versionId) }; }),
  };
}

function parseRunActivityFields(data: Record<string, unknown>): Omit<RunActivity, 'testId' | 'authorPartial'> {
  if (data.kind !== 'run' && data.kind !== 'validation' && data.kind !== 'author' && data.kind !== 'workspace_login_verification') {
    throw new ApiError('API Run kind 格式不符。', 'INVALID_RESPONSE');
  }
  if (data.authorMode != null && data.authorMode !== 'edit' && data.authorMode !== 'summary' && data.authorMode !== 'workspace') throw new ApiError('authorMode 格式不符。', 'INVALID_RESPONSE');
  return {
    id: string(data.id), status: parseStatus(data.status),
    createdAt: string(data.createdAt), startedAt: optionalString(data.startedAt),
    finishedAt: optionalString(data.finishedAt),
    reportUrl: optionalString(data.reportUrl),
    customReportEnabled: data.customReportEnabled == null ? undefined : bool(data.customReportEnabled),
    kind: data.kind as RunActivity['kind'],
    draftRevision: data.draftRevision == null ? undefined : revision(data.draftRevision),
    editingSessionId: optionalString(data.editingSessionId) ?? null,
    authorMode: data.authorMode as RunActivity['authorMode'],
    authorRepliedOnly: data.authorRepliedOnly === true,
    authorEngine: parseAuthorEngine(data.authorEngine),
    progressEvents: data.progressEvents == null ? undefined : array(data.progressEvents, string),
  };
}

function parseWorkspaceRunActivity(value: unknown): WorkspaceRunActivity {
  const data = record(value);
  const partial = data.authorPartial == null ? undefined : record(data.authorPartial);
  return {
    ...parseRunActivityFields(data),
    testId: string(data.testId),
    authorPartial: partial && { reason: choice(partial.reason, ['budget_exhausted', 'checkpoint_saved'] as const) },
  };
}

function parseWorkspaceNamedRunActivity(value: unknown): WorkspaceNamedRunActivity {
  return { ...parseWorkspaceRunActivity(value), testName: string(record(value).testName) };
}

function activityRows(data: Record<string, unknown>) {
  const testIds = array(data.testIds, string);
  const ids = new Set(testIds);
  const items = array(data.items, parseWorkspaceRunActivity);
  if (ids.size !== testIds.length || items.some((run) => !ids.has(run.testId))) {
    throw new ApiError('Workspace 活動回應的測試識別不符。', 'INVALID_RESPONSE');
  }
  return { testIds, items };
}

function parseRun(value: unknown): Run {
  const data = record(value);
  return {
    ...parseRunActivityFields(data),
    testId: nullableString(data.testId), workspaceId: string(data.workspaceId), error: optionalString(data.error),
    versionId: optionalString(data.versionId), feedbackReportUrl: optionalString(data.feedbackReportUrl),
    customReportUrl: optionalString(data.customReportUrl),
    customReportStatus: optionalString(data.customReportStatus),
    workspaceSettings: data.workspaceSettings == null ? undefined : parseWorkspaceSnapshot(data.workspaceSettings),
    scriptOrigin: choice(data.scriptOrigin, ['ai', 'manual'] as const),
    authorPartial: data.authorPartial == null ? undefined : parseAuthorPartial(data.authorPartial),
    authorPartialReason: data.authorPartialReason == null ? undefined : choice(data.authorPartialReason, ['budget_exhausted', 'checkpoint_saved'] as const),
  };
}

function parseModule(value: unknown): ModuleMetadata {
  const data = record(value);
  return { slug: string(data.slug), moduleKind: choice(data.moduleKind, ['setup', 'step', 'page'] as const),
    exportName: string(data.exportName), signature: string(data.signature), inputs: string(data.inputs), returns: string(data.returns),
    preconditions: string(data.preconditions), postconditions: string(data.postconditions), harness: string(data.harness) };
}

function parseDraft(value: unknown): Draft {
  const data = record(value);
  return {
    testId: string(data.testId), revision: revision(data.revision), script: string(data.script),
    module: data.module == null ? undefined : parseModule(data.module),
    updatedAt: string(data.updatedAt), validationRunId: optionalString(data.validationRunId),
    validationStatus: data.validationStatus == null ? undefined : parseStatus(data.validationStatus),
    reportUrl: optionalString(data.reportUrl),
    workspaceSettings: data.workspaceSettings == null ? undefined : parseWorkspaceSnapshot(data.workspaceSettings),
    editingSessionId: optionalString(data.editingSessionId),
    scriptOrigin: choice(data.scriptOrigin, ['ai', 'manual'] as const),
  };
}

function parseVersion(value: unknown): Version {
  const data = record(value);
  return {
    id: string(data.id), testId: string(data.testId), revision: revision(data.revision),
    script: string(data.script), createdAt: string(data.createdAt),
    validationRunId: string(data.validationRunId),
    workspaceSettings: data.workspaceSettings == null ? undefined : parseWorkspaceSnapshot(data.workspaceSettings),
    description: string(data.description), backgroundSummary: string(data.backgroundSummary),
    suggestedTags: data.suggestedTags == null ? undefined : array(data.suggestedTags, string),
    summaryRunId: string(data.summaryRunId), editingSessionId: string(data.editingSessionId),
    scriptOrigin: choice(data.scriptOrigin, ['ai', 'manual'] as const),
    hasCustomReport: data.hasCustomReport == null ? undefined : bool(data.hasCustomReport),
    customReportPreviewId: optionalString(data.customReportPreviewId),
  };
}

function parseVersionSummary(value: unknown): VersionSummary {
  const data = record(value);
  return {
    id: string(data.id), testId: string(data.testId), revision: revision(data.revision),
    createdAt: string(data.createdAt), validationRunId: string(data.validationRunId),
    description: string(data.description),
    scriptOrigin: choice(data.scriptOrigin, ['ai', 'manual'] as const),
    previousVersionId: nullableString(data.previousVersionId),
    hasCustomReport: data.hasCustomReport == null ? undefined : bool(data.hasCustomReport),
  };
}

function parseMessageText(data: Record<string, unknown>): VersionConversationMessage {
  if (data.role !== 'user' && data.role !== 'assistant') throw new ApiError('對話角色格式不符。', 'INVALID_RESPONSE');
  return { id: string(data.id), role: data.role, content: string(data.content), createdAt: string(data.createdAt) };
}

function parseMessageMetadata(data: Record<string, unknown>): Omit<Message, 'baseScript' | 'proposedScript'> {
  return {
    ...parseMessageText(data),
    runId: optionalString(data.runId), baseRevision: data.baseRevision == null ? undefined : revision(data.baseRevision),
    appliedRevision: data.appliedRevision == null ? undefined : revision(data.appliedRevision),
    validationRunId: optionalString(data.validationRunId),
    newTestNeeded: data.newTestNeeded === true,
  };
}

function parseMessage(value: unknown): Message {
  const data = record(value);
  return { ...parseMessageMetadata(data), baseScript: optionalString(data.baseScript), proposedScript: optionalString(data.proposedScript) };
}

function parseSimilarTest(value: unknown, testId: string): SimilarTestSuggestion {
  const data = record(value);
  const matchedTestId = string(data.testId);
  if (matchedTestId === testId) throw new ApiError('相似案例與目前測試相同。', 'INVALID_RESPONSE');
  return { id: string(data.id), testId: matchedTestId, name: string(data.name), content: string(data.content), createdAt: string(data.createdAt) };
}

function parseConversation(value: unknown): Conversation {
  const data = record(value);
  if (!Array.isArray(data.messages)) throw new ApiError('對話訊息格式不符。', 'INVALID_RESPONSE');
  const testId = string(data.testId);
  return {
    id: string(data.id), testId, messages: data.messages.map(parseMessage),
    activeRunId: optionalString(data.activeRunId),
    editingSessionId: optionalString(data.editingSessionId),
    similarTest: data.similarTest == null ? undefined : parseSimilarTest(data.similarTest, testId),
  };
}

function parseConversationPage(value: unknown, testId: string, editingSessionId: string, cursor?: ConversationCursor): ConversationPage {
  const data = record(value);
  const invalidPage = () => new ApiError('對話週期或分頁資訊不符，請重新載入。', 'INVALID_RESPONSE');
  if (data.testId !== testId || data.editingSessionId !== editingSessionId) throw invalidPage();
  const nextCursor = nullableString(data.nextCursor);
  const messages = array(data.messages, (value): ConversationPageMessage => {
    const item = record(value);
    return {
      ...parseMessageMetadata(item),
      sequence: string(item.sequence),
      hasProposedScript: bool(item.hasProposedScript),
    };
  });
  const forward = cursor?.direction === 'after';
  let previous = forward ? BigInt(cursor.sequence) : 0n;
  const upperBound = cursor?.direction === 'before' ? BigInt(cursor.sequence) : 2n ** 63n;
  for (const message of messages) {
    if (!/^[1-9]\d{0,18}$/.test(message.sequence)) throw invalidPage();
    const sequence = BigInt(message.sequence);
    if (sequence <= previous || sequence >= upperBound) throw invalidPage();
    previous = sequence;
  }
  const cursorMessage = forward ? messages.at(-1) : messages[0];
  if (nextCursor !== null && nextCursor !== cursorMessage?.sequence) throw invalidPage();
  return {
    id: string(data.id), testId, editingSessionId, messages, nextCursor,
    activeRunId: optionalString(data.activeRunId),
    similarTest: data.similarTest == null ? undefined : parseSimilarTest(data.similarTest, testId),
  };
}

function parseActiveSession(value: unknown): ActiveEditingSession {
  const data = record(value);
  if (data.status !== 'active' && data.status !== 'discarding') throw new ApiError('編輯週期狀態不符。', 'INVALID_RESPONSE');
  return { id: string(data.id), status: data.status, draftRevision: revision(data.draftRevision), updatedAt: string(data.updatedAt) };
}

function parseSummary(value: unknown): AcceptanceSummary {
  const data = record(value);
  if (typeof data.validForCurrentDraft !== 'boolean') throw new ApiError('摘要資格格式不符。', 'INVALID_RESPONSE');
  return {
    runId: string(data.runId), status: parseStatus(data.status), revision: revision(data.revision), validationRunId: string(data.validationRunId),
    description: optionalString(data.description), backgroundSummary: optionalString(data.backgroundSummary), name: optionalString(data.name), validForCurrentDraft: data.validForCurrentDraft,
    suggestedTags: data.suggestedTags == null ? undefined : array(data.suggestedTags, string),
  };
}

function parseSession(value: unknown): EditingSession {
  const data = record(value);
  if (!['active', 'discarding', 'discarded', 'published'].includes(string(data.status)) || typeof data.reclaimPending !== 'boolean' || !Array.isArray(data.pendingRunIds)) throw new ApiError('編輯週期回應格式不符。', 'INVALID_RESPONSE');
  const source = data.sourceVersion == null ? null : record(data.sourceVersion);
  return {
    id: string(data.id), testId: string(data.testId), workspaceId: string(data.workspaceId), status: data.status as EditingSession['status'],
    sourceVersionId: optionalString(data.sourceVersionId) ?? null,
    sourceVersion: source ? { id: string(source.id), description: optionalString(source.description) ?? null, backgroundSummary: optionalString(source.backgroundSummary) ?? null } : null,
    conversationId: string(data.conversationId), conversationSummary: optionalString(data.conversationSummary) ?? null,
    contextRevision: data.contextRevision == null ? undefined : revision(data.contextRevision),
    draft: data.draft == null ? null : parseDraft(data.draft), summary: data.summary == null ? null : parseSummary(data.summary),
    pendingRunIds: data.pendingRunIds.map(string), reclaimPending: data.reclaimPending,
    publishedVersionId: optionalString(data.publishedVersionId) ?? null, createdAt: string(data.createdAt), closedAt: optionalString(data.closedAt) ?? null,
    testDeleted: data.testDeleted === true,
  };
}

function parseRunArtifact(value: unknown): RunArtifact {
  const data = record(value);
  if (typeof data.size !== 'number' || !Number.isSafeInteger(data.size) || data.size < 0) {
    throw new ApiError('附件大小格式不符。', 'INVALID_RESPONSE');
  }
  return { name: string(data.name), kind: optionalString(data.kind), size: data.size, contentType: string(data.contentType), url: string(data.url) };
}

function parseCustomReportSettings(value: unknown): CustomReportSettings {
  const data = record(value);
  if (data.schemaVersion !== 1) throw new ApiError('客製報告設定版本不符。', 'INVALID_RESPONSE');
  const entries = array(data.items, (value) => {
    const item = record(value);
    return {
      id: string(item.id), stepId: string(item.stepId), title: string(item.title), description: optionalString(item.description),
      timing: choice(item.timing, ['before', 'after'] as const),
      capture: item.capture == null ? undefined : choice(item.capture, ['page', 'element'] as const),
      target: optionalString(item.target), highlight: optionalString(item.highlight),
    };
  });
  if (new Set(entries.map(({ id }) => id)).size !== entries.length) throw new ApiError('客製報告取證項目重複。', 'INVALID_RESPONSE');
  return { schemaVersion: 1, items: entries };
}

function parseDraftCustomReport(value: unknown): DraftCustomReportState {
  const data = record(value);
  return {
    draftRevision: revision(data.draftRevision), stateRevision: revision(data.stateRevision),
    validationReady: bool(data.validationReady), behaviorConfirmed: bool(data.behaviorConfirmed),
    decision: choice(data.decision, ['undecided', 'configure', 'skip'] as const),
    candidate: data.candidate == null ? undefined : parseCustomReportSettings(data.candidate),
    latestPreviewId: optionalString(data.latestPreviewId),
    adoptedPreviewId: optionalString(data.adoptedPreviewId),
  };
}

function parseCustomReportPreview(value: unknown): CustomReportPreview {
  const data = record(value);
  return {
    id: string(data.id), draftRevision: revision(data.draftRevision), evidenceRunId: string(data.evidenceRunId),
    settings: parseCustomReportSettings(data.settings),
    status: choice(data.status, ['pending', 'ready', 'partial', 'unavailable'] as const),
    runStatus: parseStatus(data.runStatus), reportUrl: optionalString(data.reportUrl),
    indexUrl: optionalString(data.indexUrl), sourcePreviewId: optionalString(data.sourcePreviewId),
  };
}

function items<T>(value: unknown, parse: (item: unknown) => T): T[] {
  const data = record(value);
  if (!Array.isArray(data.items)) throw new ApiError('API 列表格式不符。', 'INVALID_RESPONSE');
  return data.items.map(parse);
}

function historyPage<T extends { testId: string | null }>(value: unknown, parse: (item: unknown) => T, testId: string, after?: string): HistoryPage<T> {
  const data = record(value);
  const nextAfter = nullableString(data.nextAfter);
  const entries = array(data.items, parse);
  if (nextAfter === '' || nextAfter === after || entries.some((entry) => entry.testId !== testId)) {
    throw new ApiError('歷史紀錄所屬測試或分頁資訊不符。', 'INVALID_RESPONSE');
  }
  return { items: entries, nextAfter };
}

function parseAgentToken(value: unknown, workspaceId: string): AgentToken {
  const data = record(value);
  if (Object.hasOwn(data, 'token') || Object.hasOwn(data, 'digest') || Object.hasOwn(data, 'hash') || Object.hasOwn(data, 'prefix')) throw new ApiError('Agent Token 清單含不應回傳的機密欄位。', 'INVALID_RESPONSE');
  const result = { id: string(data.id), workspaceId: string(data.workspaceId), name: string(data.name), createdAt: string(data.createdAt), revokedAt: nullableString(data.revokedAt), lastUsedAt: nullableString(data.lastUsedAt) };
  if (result.workspaceId !== workspaceId) throw new ApiError('Agent Token 所屬 Workspace 不符。', 'WORKSPACE_CONFLICT');
  return result;
}

function parseAgentToolAudit(value: unknown, workspaceId: string): AgentToolAudit {
  const data = record(value);
  const result = { id: string(data.id), tokenId: string(data.tokenId), workspaceId: string(data.workspaceId), toolName: string(data.toolName), decision: choice(data.decision, ['allowed', 'denied', 'rate_limited', 'failed'] as const), occurredAt: string(data.occurredAt) };
  if (result.workspaceId !== workspaceId) throw new ApiError('稽核紀錄所屬 Workspace 不符。', 'WORKSPACE_CONFLICT');
  return result;
}

const browserSessionId = /^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i;
function parseBrowserSession(value: unknown): BrowserSession {
  const data = record(value);
  const sessionId = string(data.sessionId);
  const leaseId = string(data.leaseId);
  if (!browserSessionId.test(sessionId) || !browserSessionId.test(leaseId)) throw new ApiError('瀏覽器 session 識別格式不符。', 'INVALID_RESPONSE');
  return {
    sessionId, leaseId, state: choice(data.state, ['opening', 'ready'] as const),
    createdAt: string(data.createdAt), deadlineAt: string(data.deadlineAt),
  };
}

export interface MessageProgress {
  text: string;
  cancel?: () => Promise<void>;
  refresh?: boolean;
}

declare module './types' {
  interface WhippetApi {
    watchMessage?(target: string, listener: (progress?: MessageProgress) => void): () => void;
  }
}

function waitForPoll(ms: number, signal?: AbortSignal, minimum = 0) {
  return new Promise<void>((resolve, reject) => {
    const until = Date.now() + minimum;
    let timer: ReturnType<typeof setTimeout>;
    function done() {
      clearTimeout(timer);
      if (typeof document !== 'undefined') document.removeEventListener('visibilitychange', visible);
      signal?.removeEventListener('abort', done);
      if (signal?.aborted) reject(new DOMException('已停止查詢', 'AbortError'));
      else resolve();
    }
    function visible() {
      clearTimeout(timer);
      if (typeof document !== 'undefined' && document.hidden) return;
      if (Date.now() < until) timer = setTimeout(visible, until - Date.now());
      else done();
    }
    timer = setTimeout(visible, Math.max(ms, minimum));
    if (typeof document !== 'undefined') document.addEventListener('visibilitychange', visible);
    signal?.addEventListener('abort', done, { once: true });
    if (signal?.aborted) done();
  });
}

export function createHttpApi(apiBase = '/api'): WhippetApi {
  const base = apiBase.replace(/\/+$/, '');
  let adminToken = '';

  async function request(path: string, method = 'GET', signal?: AbortSignal, body?: unknown, sensitive: boolean | 'ai' = false,
    expectedStatus?: number | number[], reportStatus?: (status: number) => void, priority?: RequestPriority, key?: string): Promise<unknown> {
    const controller = new AbortController();
    const abort = () => controller.abort();
    signal?.addEventListener('abort', abort, { once: true });
    if (signal?.aborted) abort();
    let timedOut = false;
    // The proposal provider has its own 15-second deadline. Allow its error response to reach the form.
    const timer = setTimeout(() => { timedOut = true; controller.abort(); }, 12_000);

    try {
      if (adminToken && !isProtectedCredentialTransport(base, window.location.href)) throw new ApiError('管理 key 只能透過 HTTPS 或 loopback 本機連線傳送。', 'INSECURE_TRANSPORT');
      const headers: Record<string, string> = { Accept: 'application/json' };
      if (key) headers['Idempotency-Key'] = key;
      if (body !== undefined) headers['Content-Type'] = 'application/json';
      if (adminToken) headers['X-Whippet-Admin-Token'] = adminToken;
      const response = await fetch(`${base}${path}`, {
        method, credentials: 'include',
        cache: sensitive || adminToken ? 'no-store' : 'default', redirect: sensitive || adminToken ? 'error' : 'follow',
        headers,
        body: body === undefined ? undefined : JSON.stringify(body),
        signal: controller.signal,
        priority,
      });
      const data: unknown = await response.json().catch((error: unknown) => {
        if (controller.signal.aborted) throw error;
        return null;
      });
      if (!response.ok) {
        const body = data && typeof data === 'object' ? (data as Record<string, unknown>).error : null;
        const details = body && typeof body === 'object' ? body as Record<string, unknown> : {};
        if (sensitive === 'ai') {
          const code = typeof details.code === 'string' && Object.hasOwn(aiErrors, details.code) ? details.code : `HTTP_${response.status}`;
          throw new ApiError(aiErrors[code] ?? 'AI 管理請求失敗，請確認目前狀態後再試。', code, response.status);
        }
        if (sensitive) {
          if (details.code === 'protected_transport_required') throw new ApiError('Server 尚未確認此連線的傳輸保護，無法保存或撤銷登入資料。', 'PROTECTED_TRANSPORT_REQUIRED', response.status);
          throw new ApiError(response.status === 409 ? '登入資料版本已變更，請重新載入角色狀態後再試。' : response.status === 503 ? '機密保存服務目前不可用。' : '登入資料操作失敗，請重新載入角色狀態確認結果。', 'CREDENTIALS_ERROR', response.status);
        }
        const failure = new ApiError(
          typeof details.message === 'string' ? details.message : `API 請求失敗（HTTP ${response.status}）。`,
          typeof details.code === 'string' ? details.code : `HTTP_${response.status}`,
          response.status,
        );
        const retry = response.headers.get('Retry-After');
        if (retry) failure.retryAfter = Math.max(0, /^\d+$/.test(retry) ? Number(retry) * 1000 : Date.parse(retry) - Date.now()) || 0;
        throw failure;
      }
      if (expectedStatus !== undefined && !(Array.isArray(expectedStatus) ? expectedStatus : [expectedStatus]).includes(response.status)) throw new ApiError('API 未依契約接受請求，請重新載入確認。', 'INVALID_RESPONSE', response.status);
      if (data === null && response.status !== 204) throw new ApiError('API 未回傳 JSON，請確認 /api 代理設定。', 'INVALID_RESPONSE');
      reportStatus?.(response.status);
      return data;
    } catch (error) {
      if (signal?.aborted) throw new DOMException('請求已取消', 'AbortError');
      if (error instanceof ApiError) throw error;
      if (timedOut) throw new ApiError('API 回應逾時，請確認 Server 連線後重試。', 'REQUEST_TIMEOUT');
      throw new ApiError('無法連線到 API，請確認 Server 與代理設定後重試。');
    } finally {
      clearTimeout(timer);
      signal?.removeEventListener('abort', abort);
    }
  }

  const id = encodeURIComponent;
  const draftReportPath = (testId: string, sessionId: string) => `/tests/${id(testId)}/editing-sessions/${id(sessionId)}/custom-report`;
  const adminWorkspacePath = (workspaceId: string) => `/admin/workspaces/${id(workspaceId)}`;
  const proposalPath = (workspaceId: string, proposalId: string) => `/workspaces/${id(workspaceId)}/proposals/${id(proposalId)}`;
  async function mutateProposalCredentials(workspaceId: string, proposalId: string, accountId: string, method: 'PUT' | 'DELETE',
    input: WorkspaceProposalCredentialInput | (WorkspaceProposalCredentialVersion & { confirmed: true }), signal?: AbortSignal) {
    if (!isProtectedCredentialTransport(base, window.location.href)) throw new ApiError('需 HTTPS 或明確的 loopback 本機連線才能管理登入資料。', 'INSECURE_TRANSPORT');
    if (!Number.isSafeInteger(input.expectedSecretVersion) || input.expectedSecretVersion < 0) throw new ApiError('需提供有效的登入資料版本。', 'INVALID_CREDENTIAL_VERSION');
    const data = await request(`${proposalPath(workspaceId, proposalId)}/test-accounts/${id(accountId)}/credentials`, method, signal, input, true, 200);
    const result = parseWorkspaceAccountCredentials(data);
    if (result.accountId !== accountId || result.configured !== (method === 'PUT')) throw new ApiError('帳號憑證回應不符。', 'INVALID_RESPONSE');
    return result;
  }
  function ownedProposal(value: unknown, workspaceId: string, proposalId: string) {
    const proposal = parseWorkspaceProposal(value);
    if (proposal.workspaceId !== workspaceId || proposal.id !== proposalId) throw new ApiError('提案識別碼或所屬 Workspace 不符。', 'WORKSPACE_CONFLICT');
    return proposal;
  }
  const listeners = new Map<string, { notify: (progress?: MessageProgress) => void; controller: AbortController }>();
  const following = new Set<string>();
  const workspaces = new Map<string, string>();
  const storageKey = (target: string) => `whippet.message.${target}`;
  function saved(target: string) {
    try { return sessionStorage.getItem(storageKey(target)); } catch { return null; }
  }
  function remember(target: string, key?: string) {
    try {
      if (key) sessionStorage.setItem(storageKey(target), key);
      else sessionStorage.removeItem(storageKey(target));
    } catch { /* Server 仍可從對話還原。 */ }
  }

  async function follow(target: string, workspace: string, key: string, signal?: AbortSignal,
    submission?: { path: string; body: unknown }, initial?: Record<string, unknown>) {
    const path = `/workspaces/${id(workspace)}/message-requests/${id(key)}`;
    const notify = (value?: MessageProgress) => {
      if (!signal?.aborted) listeners.get(target)?.notify(value);
    };
    const post = () => request(submission!.path, 'POST', signal, submission!.body, false, [200, 202], undefined, undefined, key);
    const read = () => request(path, 'GET', signal);
    let sequence = 0, delay = 0, minimum = 0, replay = false;
    let current: Record<string, unknown> | undefined;
    const merge = (value: unknown) => {
      const data = record(value);
      if (data.requestId !== key || !Number.isSafeInteger(data.sequence) || Number(data.sequence) < 1) throw new ApiError('訊息收據不符。', 'INVALID_RESPONSE');
      if (Number(data.sequence) > sequence) { sequence = Number(data.sequence); current = data; }
    };
    const cancel = async () => {
      try { merge(await request(path + '/cancel', 'POST', signal)); }
      catch (error) { notify({ text: errorMessage(error), cancel }); }
    };
    if (initial) merge(initial);
    following.add(target);
    remember(target, key);
    try {
      if (submission) {
        try { merge(await post()); }
        catch (error) {
          if (signal?.aborted) throw error;
          if (error instanceof ApiError && error.status && (error.status < 500 || error.code === 'gateway_unavailable')) {
            remember(target);
            throw error;
          }
          minimum = error instanceof ApiError ? error.retryAfter : 0;
          replay = true;
        }
      }
      while (!signal?.aborted) {
        if (current && !['accepted', 'classifying'].includes(string(current.state))) {
          remember(target);
          notify(undefined);
          return current;
        }
        if (current) notify({ text: current.state === 'classifying' ? '正在判斷測試需求…' : '已受理，等待分類…', cancel });
        else notify({ text: '正在查詢訊息是否已受理…' });
        await waitForPoll(current && !initial ? [1000, 2000, 4000, 5000][Math.min(delay++, 3)] : 0, signal, minimum);
        initial = undefined;
        minimum = 0;
        if (current && current.state !== 'accepted' && current.state !== 'classifying') continue;
        try {
          try { merge(await read()); }
          catch (lookup) {
            if (!replay || !(lookup instanceof ApiError) || lookup.status !== 404) throw lookup;
            replay = false;
            merge(await post());
          }
          replay = false;
        } catch (error) {
          if (error instanceof ApiError && error.code === 'gateway_unavailable') {
            remember(target);
            throw error;
          }
          if (!(error instanceof ApiError) || (error.status !== 429 && error.status < 500 && error.code !== 'NETWORK_ERROR' && error.code !== 'REQUEST_TIMEOUT')) throw error;
          minimum = Math.max(1000, error.retryAfter);
        }
      }
      throw new DOMException('已停止查詢', 'AbortError');
    } catch (error) {
      notify(undefined);
      throw error;
    } finally { following.delete(target); }
  }

  function resultError(data: Record<string, unknown>) {
    return new ApiError(`${data.message ?? '訊息已取消。'}（追蹤碼 ${data.requestId}）`, String(data.reasonCode ?? data.state));
  }

  function recover(target: string, workspace: string, raw: unknown) {
    const listener = listeners.get(target);
    if (!listener || following.has(target)) return;
    const receipt = raw == null ? undefined : record(raw);
    const pending = receipt && ['accepted', 'classifying'].includes(string(receipt.state));
    const key = pending ? string(receipt.requestId) : saved(target);
    if (!key) {
      if (receipt?.message) listener.notify({ text: resultError(receipt).message });
      return;
    }
    const { signal } = listener.controller;
    void follow(target, workspace, key, signal, undefined, pending ? receipt : undefined).then(data => {
      if (!signal.aborted) listener.notify({ text: data.message ? resultError(data).message : data.state === 'cancelled' ? '已取消訊息。' : '', refresh: true });
    }).catch(error => {
      if (!signal.aborted) listener.notify({ text: error instanceof ApiError && error.status === 404
        ? '查無收據且未保留原文，請先人工確認對話與執行紀錄再送出。' : errorMessage(error) });
    });
  }

  const api: WhippetApi = {
    watchMessage(target, notify) {
      const controller = new AbortController();
      listeners.set(target, { notify, controller });
      return () => { controller.abort(); listeners.delete(target); };
    },
    agents: {
      async listSources(workspaceId, signal) {
        const base = workspaceId ? `/workspaces/${id(workspaceId)}/agent-sources` : '/admin/agent-sources';
        return items(await request(base, 'GET', signal, undefined, false, 200), parseAgentSource);
      },
      async createSource(workspaceId, draft, signal) {
        const base = workspaceId ? `/workspaces/${id(workspaceId)}/agent-sources` : '/admin/agent-sources';
        const { name, kind, enabled, roles, config } = draft;
        return parseAgentSource(await request(base, 'POST', signal, { requestId: agentRequestId(), name, kind, enabled, roles, config: agentConfigBody(config) }, false, 201));
      },
      async updateSource(workspaceId, sourceId, expectedRevision, patch, signal) {
        const base = workspaceId ? `/workspaces/${id(workspaceId)}/agent-sources` : '/admin/agent-sources';
        const body: Record<string, unknown> = { requestId: agentRequestId(), expectedRevision };
        if (patch.name !== undefined) body.name = patch.name;
        if (patch.enabled !== undefined) body.enabled = patch.enabled;
        if (patch.roles !== undefined) body.roles = patch.roles;
        if (patch.config) body.config = agentConfigBody(patch.config);
        return parseAgentSource(await request(`${base}/${id(sourceId)}`, 'PUT', signal, body, false, 200));
      },
      async probeSource(workspaceId, sourceId, checks, signal) {
        const base = workspaceId ? `/workspaces/${id(workspaceId)}/agent-sources` : '/admin/agent-sources';
        return parseAgentProbe(await request(`${base}/${id(sourceId)}/probe`, 'POST', signal, { requestId: agentRequestId(), checks }, false, 200));
      },
      async listInstances(workspaceId, sourceId, signal) {
        return items(await request(`${agentSourceBase(workspaceId)}/${id(sourceId)}/instances`, 'GET', signal, undefined, false, 200), parseAgentInstance);
      },
      async createPairing(workspaceId, sourceId, input, signal) {
        return parseAgentPairing(await request(`${agentSourceBase(workspaceId)}/${id(sourceId)}/pairings`, 'POST', signal,
          { requestId: agentRequestId(), roles: input.roles, workspaceIds: input.workspaceIds }, false, [200, 201]));
      },
      async revokeInstance(workspaceId, sourceId, instanceId, signal) {
        await request(`${agentSourceBase(workspaceId)}/${id(sourceId)}/instances/${id(instanceId)}/revoke`, 'POST', signal, { requestId: agentRequestId() }, false, [200, 202, 204]);
      },
      async getExecution(workspaceId, instanceId, signal) {
        const d = record(await request(`/workspaces/${id(workspaceId)}/agent-execution/${id(instanceId)}`, 'GET', signal, undefined, false, 200));
        return { configured: d.configured === true, policy: parseExecPolicy(d.policy), eligibility: array(d.eligibility ?? [], parseExecEligibility),
          latestProbe: d.latestProbe == null ? undefined : parseExecProbe(d.latestProbe) };
      },
      async getCredentials(workspaceId, instanceId, signal) {
        const d = record(await request(`/workspaces/${id(workspaceId)}/agent-credentials/${id(instanceId)}`, 'GET', signal, undefined, false, 200));
        return {
          sites: array(d.sites ?? [], (x) => { const o = record(x); return { accountId: string(o.accountId), name: optionalString(o.name) ?? '', role: optionalString(o.role) ?? '', purpose: optionalString(o.purpose) ?? '',
            targetOrigin: string(o.targetOrigin), loginOrigin: optionalString(o.loginOrigin) ?? '', verified: o.verified === true }; }),
          audit: array(d.audit ?? [], (x) => { const o = record(x); return { id: string(o.id), attemptId: optionalString(o.attemptId), accountId: optionalString(o.accountId), origin: optionalString(o.origin),
            mode: optionalString(o.mode), recipient: optionalString(o.recipient), stage: optionalString(o.stage), outcome: choice(o.outcome, ['issued', 'delivered', 'denied'] as const),
            reason: optionalString(o.reason), approvedBy: optionalString(o.approvedBy), createdAt: string(o.createdAt) }; }),
        };
      },
      async putExecution(workspaceId, instanceId, input, signal) {
        return parseExecPolicy(await request(`/workspaces/${id(workspaceId)}/agent-execution/${id(instanceId)}`, 'PUT', signal, { requestId: agentRequestId(), ...input }, false, 200));
      },
      async startProbe(workspaceId, instanceId, signal) {
        const d = record(await request(`/workspaces/${id(workspaceId)}/agent-execution/${id(instanceId)}/probe`, 'POST', signal, { requestId: agentRequestId() }, false, 202));
        return { probeId: string(d.probeId), expiresAt: string(d.expiresAt) };
      },
      async getProbe(workspaceId, instanceId, probeId, signal) {
        return parseExecProbe(await request(`/workspaces/${id(workspaceId)}/agent-execution/${id(instanceId)}/probe/${id(probeId)}`, 'GET', signal, undefined, false, 200));
      },
      async getPolicy(signal) { return parseAgentPolicy(await request('/admin/agent-policy', 'GET', signal, undefined, false, 200)); },
      async putPolicy(input, signal) {
        const { policy, defaults, grants } = input;
        return parseAgentPolicy(await request('/admin/agent-policy', 'PUT', signal, {
          requestId: agentRequestId(), expectedRevision: policy.revision, allowedOrigins: policy.allowedOrigins,
          allowWorkspaceDirect: policy.allowWorkspaceDirect, allowWorkspaceExternal: policy.allowWorkspaceExternal, defaults, grants,
        }, false, 200));
      },
      async getAssignments(workspaceId, signal) {
        return parseAgentAssignments(await request(`/workspaces/${id(workspaceId)}/agent-assignments`, 'GET', signal, undefined, false, 200));
      },
      async putAssignments(workspaceId, expectedRevision, list, signal) {
        const raw = await request(`/workspaces/${id(workspaceId)}/agent-assignments`, 'PUT', signal,
          { requestId: agentRequestId(), expectedRevision, assignments: list }, false, [200, 202]);
        return { ...parseAgentAssignments(raw), linkId: optionalString(record(raw).linkId) };
      },
      async getCorgiLink(workspaceId, signal) {
        const d = record(await request(`/workspaces/${id(workspaceId)}/corgi-link`, 'GET', signal, undefined, false, 200));
        return d.link == null ? null : parseCorgiLink(d.link);
      },
      async reconcileCorgiLink(workspaceId, signal) {
        const d = record(await request(`/workspaces/${id(workspaceId)}/corgi-link/reconcile`, 'POST', signal, { requestId: agentRequestId() }, false, 200));
        return parseCorgiLink(d.link);
      },
      async corgiParent(sourceId, action, signal) {
        return parseCorgiReport(await request(`/admin/agent-sources/${id(sourceId)}/register`, 'POST', signal, { requestId: agentRequestId(), action }, false, 200));
      },
    },
    managers: {
      async listResources(after, signal) {
        const query = new URLSearchParams({ limit: '100' });
        if (after) query.set('after', after);
        return parseAiPage(await request(`/admin/managers?${query}`, 'GET', signal, undefined, 'ai', 200), parseManager);
      },
      async changeResource(managerId, change, signal) {
        const { action, ...body } = change;
        const manager = parseManager(await request(`/admin/managers/${id(managerId)}/actions/${action}`, 'POST', signal, body, 'ai', [200, 202]));
        if (manager.id !== managerId) throw new ApiError('Manager 識別碼不符。', 'INVALID_RESPONSE');
        return manager;
      },
    },
    adminWorkspaces: {
      async list(state, after, signal) {
        const query = new URLSearchParams({ state });
        if (after) query.set('after', after);
        const data = record(await request(`/admin/workspaces?${query}`, 'GET', signal, undefined, false, 200));
        return { items: array(data.items, parseWorkspaceSummary), nextAfter: nullableString(data.nextAfter) };
      },
      async get(workspaceId, signal) {
        return parseManagedWorkspace(await request(adminWorkspacePath(workspaceId), 'GET', signal, undefined, false, 200), workspaceId);
      },
      async rename(workspaceId, revision, name, signal) {
        const updated = parseManagedWorkspace(await request(adminWorkspacePath(workspaceId), 'PATCH', signal, { revision, name }, false, 200), workspaceId);
        if (updated.workspace.name !== name) throw new ApiError('Workspace 更新名稱回應不符。', 'INVALID_RESPONSE');
        return updated;
      },
      async archive(workspaceId, revision, mode, signal) {
        const updated = parseManagedWorkspace(await request(`${adminWorkspacePath(workspaceId)}/archive`, 'POST', signal, { revision, mode }, false, [200, 202]), workspaceId);
        if (updated.workspace.management.state === 'active' || updated.workspace.management.archiveMode !== mode) {
          throw new ApiError('Workspace 封存狀態回應不符。', 'INVALID_RESPONSE');
        }
        return updated;
      },
      async restore(workspaceId, revision, signal) {
        const updated = parseManagedWorkspace(await request(`${adminWorkspacePath(workspaceId)}/restore`, 'POST', signal, { revision }, false, 200), workspaceId);
        if (updated.workspace.management.state !== 'active') throw new ApiError('Workspace 還原狀態回應不符。', 'INVALID_RESPONSE');
        return updated;
      },
    },
    setAdminToken(token) { adminToken = token; },
    async logout(signal) { await request('/dev-logout', 'POST', signal, undefined, false, 204); },
    async listAgentTokens(workspaceId, signal) {
      return items(await request(`/workspaces/${id(workspaceId)}/agent-tokens`, 'GET', signal, undefined, false, 200), (value) => parseAgentToken(value, workspaceId));
    },
    async listBrowserSessions(workspaceId, signal) {
      return items(await request(`/workspaces/${id(workspaceId)}/browser-sessions`, 'GET', signal, undefined, false, 200), parseBrowserSession);
    },
    async createAgentToken(workspaceId, name, signal) {
      const data = record(await request(`/workspaces/${id(workspaceId)}/agent-tokens`, 'POST', signal, { name }, false, 201));
      return { token: string(data.token), agentToken: parseAgentToken(data.agentToken, workspaceId) };
    },
    async revokeAgentToken(workspaceId, tokenId, signal) {
      await request(`/workspaces/${id(workspaceId)}/agent-tokens/${id(tokenId)}`, 'DELETE', signal, undefined, false, 204);
    },
    async listAgentToolAudit(workspaceId, before, signal) {
      const query = new URLSearchParams({ limit: '20' });
      if (before) query.set('before', before);
      const data = record(await request(`/workspaces/${id(workspaceId)}/agent-tool-audit?${query}`, 'GET', signal, undefined, false, 200));
      return { items: array(data.items, (value) => parseAgentToolAudit(value, workspaceId)), nextCursor: nullableString(data.nextCursor) };
    },
    async login(userId, signal) {
      const data = record(await request('/dev-login', 'POST', signal, { userId }, false, 200));
      const user = parseUser(data.user);
      if (user.id !== userId) throw new ApiError('Server 回傳的登入身分與選擇不符。', 'INVALID_RESPONSE');
      return user;
    },
    async getMe(signal) {
      return parseUser(record(await request('/me', 'GET', signal, undefined, false, 200)).user);
    },
    async listUsers(signal) {
      return items(await request('/users', 'GET', signal, undefined, false, 200), parseUser);
    },
    async updateUserRole(userId, role, signal) {
      const user = parseUser(record(await request(`/users/${id(userId)}/role`, 'PATCH', signal, { role }, false, 200)).user);
      if (user.id !== userId || user.role !== role) throw new ApiError('全站角色儲存回應不符。', 'INVALID_RESPONSE');
      return user;
    },
    async listMembers(workspaceId, signal) {
      return items(await request(`/workspaces/${id(workspaceId)}/members`, 'GET', signal, undefined, false, 200), parseMember);
    },
    async updateMember(workspaceId, userId, role, signal) {
      const member = parseMember(record(await request(`/workspaces/${id(workspaceId)}/members/${id(userId)}`, 'PUT', signal, { role }, false, 200)).member);
      if (member.id !== userId || member.role !== role) throw new ApiError('Workspace 成員儲存回應不符。', 'INVALID_RESPONSE');
      return member;
    },
    async getPlan(testId, editingSessionId, signal) {
      const data = record(await request(`/tests/${id(testId)}/plan?editingSessionId=${id(editingSessionId)}`, 'GET', signal, undefined, false, 200));
      if (data.plan === null) return null;
      const plan = parsePlan(data.plan);
      if (plan.testId !== testId || plan.editingSessionId !== editingSessionId) throw new ApiError('Plan 所屬測試或週期不符。', 'INVALID_RESPONSE');
      return plan;
    },
    async savePlan(testId, input, signal) {
      const data = record(await request(`/tests/${id(testId)}/plan`, 'PUT', signal, { editingSessionId: input.editingSessionId, revision: input.revision, planRevision: input.planRevision, stages: input.stages.map(editableStage) }, false, 200));
      const plan = parsePlan(data.plan);
      if (plan.testId !== testId || plan.editingSessionId !== input.editingSessionId) throw new ApiError('Plan 所屬測試或週期不符。', 'INVALID_RESPONSE');
      return plan;
    },
    async getStageRetry(planId, stageId, signal) {
      const data = record(await request(`/plans/${id(planId)}/stages/${id(stageId)}/retry`, 'GET', signal));
      return parseStageRetry(data.retry);
    },
    async splitPlanStage(planId, stageId, input, signal) {
      const data = record(await request(`/plans/${id(planId)}/stages/${id(stageId)}/split`, 'POST', signal, { ...input, stages: input.stages.map(editableStage) }, false, 200));
      const plan = parsePlan(data.plan);
      if (plan.id !== planId) throw new ApiError('拆分回應所屬 Plan 不符。', 'INVALID_RESPONSE');
      return plan;
    },
    async continuePlanStage(planId, stageId, input, signal) {
      if (!Number.isSafeInteger(input.planRevision) || input.planRevision < 1 || !Number.isSafeInteger(input.moduleRevision) || input.moduleRevision < 1 || !input.sourceRunId || input.confirmed !== true) throw new ApiError('Stage 續接 CAS 格式不符。', 'INVALID_REQUEST');
      const data = record(await request(`/plans/${id(planId)}/stages/${id(stageId)}/continue`, 'POST', signal, input, false, 200));
      const plan = parsePlan(data.plan);
      if (plan.id !== planId) throw new ApiError('續接回應所屬 Plan 不符。', 'INVALID_RESPONSE');
      return plan;
    },
    async revalidatePlan(plan, key, signal) {
      const w = plan.workflow;
      if (!w?.actions.includes('revalidate') || !w.runId || !(w.stageId ? w.candidateVersionId : w.bundleHash)) throw new ApiError('請重新確認驗證來源。', 'INVALID_REQUEST');
      const path = `/plans/${id(plan.id)}${w.stageId ? '/stages/' + id(w.stageId) : ''}/revalidate`;
      const body = { planRevision: plan.revision, sourceValidationRunId: w.runId, confirmed: true,
        ...(w.stageId ? { candidateVersionId: w.candidateVersionId } : { bundleHash: w.bundleHash }) };
      const response = record(await request(path, 'POST', signal, body, true, 202, undefined, undefined, key));
      return parseRun(response.run);
    },
    async retryStage(planId, stageId, input, signal) {
      if (!validRepairContent(input.content) || input.confirmed !== true || !Number.isSafeInteger(input.planRevision) || input.planRevision < 1 || !Number.isSafeInteger(input.moduleRevision) || input.moduleRevision < 1 || !Number.isSafeInteger(input.moduleContextRevision) || input.moduleContextRevision < 0) throw new ApiError('修復指示或重試 CAS 格式不符。', 'INVALID_REQUEST');
      const { planRevision, moduleRevision, moduleContextRevision, confirmed, content } = input;
      const data = record(await request(`/plans/${id(planId)}/stages/${id(stageId)}/retry`, 'POST', signal, { planRevision, moduleRevision, moduleContextRevision, confirmed, content }, false, 200));
      const plan = parsePlan(data.plan);
      if (plan.id !== planId) throw new ApiError('重試 Plan 回應不符。', 'INVALID_RESPONSE');
      return plan;
    },
    async confirmPlan(planId, planRevision, signal, throughStageId) {
      const data = record(await request(`/plans/${id(planId)}/confirm`, 'POST', signal, { planRevision, confirmed: true, ...(throughStageId ? { throughStageId } : {}) }, false, 200));
      const plan = parsePlan(data.plan);
      if (plan.id !== planId) throw new ApiError('Plan 回應不符。', 'INVALID_RESPONSE');
      return plan;
    },
    async cancelPlan(planId, planRevision, signal) {
      const data = record(await request(`/plans/${id(planId)}/cancel`, 'POST', signal, { planRevision }, false, 200));
      const plan = parsePlan(data.plan);
      if (plan.id !== planId) throw new ApiError('Plan 回應不符。', 'INVALID_RESPONSE');
      return plan;
    },
    async getPlanSummary(planId, signal) {
      const data = record(await request(`/plans/${id(planId)}/summary`, 'GET', signal, undefined, false, 200));
      if (data.summary === null) return null;
      const summary = parsePlanSummary(data.summary);
      if (summary.planId !== planId) throw new ApiError('批次摘要所屬 Plan 不符。', 'INVALID_RESPONSE');
      return summary;
    },
    async requestPlanSummary(planId, planRevision, validationRunId, signal) {
      const data = record(await request(`/plans/${id(planId)}/summary`, 'POST', signal, { planRevision, validationRunId }, false, [200, 202]));
      return parseRun(data.run);
    },
    async publishPlan(planId, planRevision, summaryRunId, signal) {
      const data = record(await request(`/plans/${id(planId)}/publish`, 'POST', signal, { planRevision, confirmed: true, summaryRunId }, false, 200));
      return { usecaseVersion: parseVersion(data.usecaseVersion), moduleVersions: array(data.moduleVersions, (value) => parseVersion(value)) };
    },
    async listCatalog(workspaceId, signal) {
      return items(await request(`/workspaces/${id(workspaceId)}/catalog`, 'GET', signal), parseCatalogItem);
    },
    async continueAuthor(runId, editingSessionId, revision, signal) {
      const data = record(await request(`/runs/${id(runId)}/continue`, 'POST', signal, { editingSessionId, revision }, false, 202));
      return { run: parseRun(data.run), conversationId: string(data.conversationId) };
    },
    async listWorkspaces(signal) {
      return items(await request('/workspaces', 'GET', signal), parseWorkspaceDetail);
    },
    async listTests(workspaceId, signal) {
      return items(await request(`/workspaces/${id(workspaceId)}/tests`, 'GET', signal), parseTest);
    },
    async listArchivedTests(workspaceId, signal) {
      const tests = items(await request(`/workspaces/${id(workspaceId)}/archived-tests`, 'GET', signal, undefined, false, 200), parseTest);
      if (tests.some((test) => test.workspaceId !== workspaceId || !test.archived)) throw new ApiError('封存測試清單與目前的 Workspace 不符。', 'INVALID_RESPONSE');
      return tests;
    },
    async archiveTest(testId, signal) {
      await request(`/tests/${id(testId)}/archive`, 'POST', signal, { confirmed: true }, false, 204);
    },
    async getTest(testId, signal) {
      const test = parseTest(await request(`/tests/${id(testId)}`, 'GET', signal));
      workspaces.set(test.id, test.workspaceId);
      return test;
    },
    async updateTestMetadata(testId, patch, signal) {
      const test = parseTest(await request(`/tests/${id(testId)}/metadata`, 'PATCH', signal, patch));
      if (test.id !== testId || test.metadataRevision !== patch.metadataRevision + 1) throw new ApiError('測試資訊儲存回應不符。', 'INVALID_RESPONSE');
      return test;
    },
    async createRun(testId, signal, options) {
      return parseRun(await request(`/tests/${id(testId)}/runs`, 'POST', signal, options));
    },
    async listRuns(testId, signal) {
      return items(await request(`/tests/${id(testId)}/runs`, 'GET', signal), parseRun);
    },
    async listRunSummaries(testId, query, signal) {
      const search = new URLSearchParams({ view: 'summary' });
      if ('ids' in query) {
        if (query.ids.length === 0 || query.ids.length > RUN_SUMMARY_BATCH_SIZE) throw new ApiError('Run 批次請求筆數不符。', 'INVALID_REQUEST');
        search.set('ids', query.ids.join(','));
        const page = historyPage(await request(`/tests/${id(testId)}/runs?${search}`, 'GET', signal), parseRun, testId);
        const requested = new Set(query.ids);
        if (page.nextAfter !== null || page.items.some((run) => !requested.has(run.id))) throw new ApiError('Run 批次回應與查詢不符。', 'INVALID_RESPONSE');
        return page;
      }
      search.set('limit', String(HISTORY_PAGE_SIZE));
      if (query.after !== undefined) search.set('after', query.after);
      if (query.active) search.set('active', 'true');
      if (query.scope) search.set('scope', query.scope);
      if (query.scope === 'editing' && query.editingSessionId !== undefined) search.set('editingSessionId', query.editingSessionId);
      const page = historyPage(await request(`/tests/${id(testId)}/runs?${search}`, 'GET', signal), parseRun, testId, query.after);
      const scope = query.scope ? query : undefined;
      if (scope && page.items.some((run) => !matchesRunHistoryScope(run, scope))) {
        throw new ApiError('Run 分頁回應的歷程範圍不符。', 'INVALID_RESPONSE');
      }
      return page;
    },
    async listWorkspaceRunActivity(workspaceId, testIds, signal) {
      if (testIds?.length === 0) return [];
      const query = new URLSearchParams(testIds?.map(testId => ['testId', testId]));
      const suffix = query.size ? `?${query}` : '';
      return items(await request(`/workspaces/${id(workspaceId)}/run-activity${suffix}`, 'GET', signal, undefined, false, 200), parseWorkspaceRunActivity);
    },
    async getWorkspaceActivitySnapshot(workspaceId, after, signal) {
      const search = new URLSearchParams({ view: 'summary', limit: String(HISTORY_PAGE_SIZE) });
      if (after !== undefined) search.set('after', after);
      const data = record(await request(`/workspaces/${id(workspaceId)}/run-activity?${search}`, 'GET', signal));
      const page = activityRows(data);
      const cursor = nullableString(data.cursor);
      const nextAfter = nullableString(data.nextAfter);
      if ((after === undefined ? !cursor : cursor !== null) ||
          (nextAfter !== null && (nextAfter === after || nextAfter !== page.testIds.at(-1)))) {
        throw new ApiError('Workspace 活動分頁資訊不符。', 'INVALID_RESPONSE');
      }
      return { ...page, cursor, nextAfter };
    },
    async getWorkspaceActivityChanges(workspaceId, cursor, signal) {
      const search = new URLSearchParams({ view: 'changes', limit: String(HISTORY_PAGE_SIZE), cursor });
      const data = record(await request(`/workspaces/${id(workspaceId)}/run-activity?${search}`, 'GET', signal, undefined, false, 200, undefined, 'low'));
      const page = activityRows(data);
      const nextCursor = string(data.cursor);
      const completed = array(data.completed, parseWorkspaceNamedRunActivity);
      const ids = new Set(page.testIds);
      if (typeof data.hasMore !== 'boolean' || typeof data.formalChanged !== 'boolean' ||
          !nextCursor || (data.hasMore && nextCursor === cursor) || completed.some((run) => !ids.has(run.testId))) {
        throw new ApiError('Workspace 活動變更回應不符。', 'INVALID_RESPONSE');
      }
      return { ...page, completed, formalChanged: data.formalChanged, cursor: nextCursor, hasMore: data.hasMore };
    },
    async listWorkspaceFormalRuns(workspaceId, after, signal) {
      const search = new URLSearchParams({ view: 'formal', limit: String(WORKSPACE_FORMAL_RUN_PAGE_SIZE) });
      if (after !== undefined) search.set('after', after);
      const data = record(await request(`/workspaces/${id(workspaceId)}/run-activity?${search}`, 'GET', signal));
      const nextAfter = nullableString(data.nextAfter);
      const items = array(data.items, parseWorkspaceNamedRunActivity);
      const metrics = record(data.weekly);
      const weekly = { total: revision(metrics.total), passed: revision(metrics.passed), unsuccessful: revision(metrics.unsuccessful) };
      if (items.some((run) => run.kind !== 'run') || items.length > WORKSPACE_FORMAL_RUN_PAGE_SIZE ||
          (nextAfter !== null && (nextAfter === after || nextAfter !== items.at(-1)?.id)) || weekly.passed + weekly.unsuccessful > weekly.total) {
        throw new ApiError('正式執行分頁或統計資訊不符。', 'INVALID_RESPONSE');
      }
      return { items, nextAfter, weekly };
    },
    async getRun(runId, signal, workspaceId) {
      const suffix = workspaceId === undefined ? '' : `?${new URLSearchParams({ workspaceId })}`;
      return parseRun(await request(`/runs/${id(runId)}${suffix}`, 'GET', signal));
    },
    // AA-11 (independent block): formal evidence of a delegated validation run.
    async getRunEvidence(runId, signal) {
      const d = record(await request(`/runs/${id(runId)}/evidence`, 'GET', signal));
      const ev = d.evidence == null ? undefined : record(d.evidence);
      const test = (x: unknown) => { const o = record(x); return { id: string(o.id), status: string(o.status), assertions: array(o.assertions ?? [], (a) => { const p = record(a); return { id: string(p.id), status: string(p.status) }; }) }; };
      return {
        runId: string(d.runId), delegated: d.delegated === true,
        evidence: ev ? { status: choice(ev.status, ['accepted', 'failed', 'rejected', 'stale', 'requires_recheck'] as const), reason: optionalString(ev.reason) ?? '', reportedStatus: optionalString(ev.reportedStatus) ?? '',
          revision: Number(ev.revision), instanceId: string(ev.instanceId), invalidated: optionalString(ev.invalidated) ?? '', createdAt: string(ev.createdAt), tests: array(ev.tests ?? [], test) } : undefined,
        recheck: d.recheck == null ? undefined : { runId: string(record(d.recheck).runId), status: string(record(d.recheck).status) },
        artifacts: array(d.artifacts ?? [], (x) => { const o = record(x); return { id: string(o.id), kind: string(o.kind), bytes: Number(o.bytes), state: string(o.state) }; }),
        evidenceAllowsPublish: d.evidenceAllowsPublish === true, blockedReason: optionalString(d.blockedReason) ?? '',
      };
    },
    async getRunArtifacts(runId, signal) {
      return items(await request(`/runs/${id(runId)}/artifacts`, 'GET', signal), parseRunArtifact);
    },
    async createTest(workspaceId, input, signal) {
      return parseTest(await request(`/workspaces/${id(workspaceId)}/tests`, 'POST', signal, input));
    },
    async getDraft(testId, editingSessionId, signal) {
      const draft = parseDraft(await request(`/tests/${id(testId)}/draft`, 'GET', signal));
      if (draft.editingSessionId !== editingSessionId) throw new ApiError('草稿已屬於其他編輯週期，請重新載入。', 'SESSION_CONFLICT', 409);
      return draft;
    },
    async saveDraft(testId, editingSessionId, revision, script, signal, module) {
      const saved = parseDraft(await request(`/tests/${id(testId)}/draft`, 'PUT', signal, { editingSessionId, revision, script, ...(module ? { module } : {}) }));
      if (module && !saved.module) throw new ApiError('Module 儲存回應缺少完整 metadata，請重新載入確認。', 'INVALID_RESPONSE');
      return saved;
    },
    async validateDraft(testId, editingSessionId, revision, signal) {
      return parseRun(await request(`/tests/${id(testId)}/draft/validate`, 'POST', signal, { editingSessionId, revision }));
    },
    async publishTest(testId, editingSessionId, revision, summaryRunId, signal) {
      return parseVersion(await request(`/tests/${id(testId)}/publish`, 'POST', signal, { editingSessionId, revision, summaryRunId, confirmed: true }));
    },
    async listVersions(testId, signal) {
      return items(await request(`/tests/${id(testId)}/versions`, 'GET', signal), parseVersion);
    },
    async listVersionSummaries(testId, after, signal) {
      const search = new URLSearchParams({ view: 'summary', limit: String(HISTORY_PAGE_SIZE) });
      if (after !== undefined) search.set('after', after);
      return historyPage(await request(`/tests/${id(testId)}/versions?${search}`, 'GET', signal), parseVersionSummary, testId, after);
    },
    async getVersion(testId, versionId, signal) {
      const version = parseVersion(await request(`/tests/${id(testId)}/versions/${id(versionId)}`, 'GET', signal));
      if (version.testId !== testId || version.id !== versionId) throw new ApiError('版本明細與查詢不符。', 'INVALID_RESPONSE');
      return version;
    },
    async getVersionConversation(testId, versionId, after, signal) {
      const query = after === null ? '' : `?after=${encodeURIComponent(after)}`;
      const data = record(await request(`/tests/${id(testId)}/versions/${id(versionId)}/conversation${query}`, 'GET', signal));
      const nextCursor = nullableString(data.nextCursor);
      if (data.testId !== testId || data.versionId !== versionId || (nextCursor !== null && (!/^[1-9]\d{0,18}$/.test(nextCursor) || nextCursor === after))) {
        throw new ApiError('對話歷程所屬版本或分頁資訊不符。', 'INVALID_RESPONSE');
      }
      return { messages: array(data.messages, (value) => parseMessageText(record(value))), nextCursor };
    },
    async cancelRun(runId, signal) {
      return parseRun(await request(`/runs/${id(runId)}/cancel`, 'POST', signal));
    },
    async getConversation(testId, editingSessionId, signal) {
      const conversation = parseConversation(await request(`/tests/${id(testId)}/conversation?editingSessionId=${id(editingSessionId)}`, 'GET', signal));
      if (conversation.editingSessionId !== editingSessionId) throw new ApiError('對話週期不符，請重新載入。', 'SESSION_CONFLICT', 409);
      return conversation;
    },
    async getConversationPage(testId, editingSessionId, cursor, signal) {
      const query = new URLSearchParams({ editingSessionId, view: 'page' });
      if (cursor) query.set(cursor.direction, cursor.sequence);
      const raw = record(await request(`/tests/${id(testId)}/conversation?${query}`, 'GET', signal));
      const page = parseConversationPage(raw, testId, editingSessionId, cursor);
      if (!signal?.aborted && cursor?.direction !== 'before' && (raw.messageRequest || saved(editingSessionId))) {
        const workspace = workspaces.get(testId) ?? (await api.getTest(testId, signal)).workspaceId;
        recover(editingSessionId, workspace, raw.messageRequest);
      }
      return page;
    },
    async getConversationScript(testId, editingSessionId, conversationId, messageId, signal) {
      const query = new URLSearchParams({ editingSessionId, view: 'script', messageId });
      const data = record(await request(`/tests/${id(testId)}/conversation?${query}`, 'GET', signal));
      if (data.testId !== testId || data.editingSessionId !== editingSessionId || data.conversationId !== conversationId || data.messageId !== messageId) {
        throw new ApiError('腳本差異所屬對話或訊息不符。', 'INVALID_RESPONSE');
      }
      return { baseScript: optionalString(data.baseScript), resultScript: optionalString(data.resultScript) };
    },
    async sendMessage(testId, editingSessionId, content, revision, signal) {
      const workspace = workspaces.get(testId) ?? (await api.getTest(testId, signal)).workspaceId;
      const data = await follow(editingSessionId, workspace, crypto.randomUUID(), signal, {
        path: `/tests/${id(testId)}/messages`, body: { editingSessionId, content, revision },
      });
      if (data.state === 'similar') return { conversationId: string(data.conversationId), similarTest: parseSimilarTest(data.similarTest, testId) };
      if (data.state !== 'dispatched') throw resultError(data);
      const run = await api.getRun(string(data.runId), signal, workspace);
      if (run.id !== data.runId || run.workspaceId !== workspace || run.testId !== testId || run.editingSessionId !== editingSessionId) throw new ApiError('測試任務所屬對話不符。', 'SESSION_CONFLICT');
      return { conversationId: string(data.conversationId), run };
    },
    draftCustomReport: {
      async getState(testId, sessionId, signal) {
        return parseDraftCustomReport(await request(draftReportPath(testId, sessionId), 'GET', signal, undefined, false, 200));
      },
      async decide(testId, sessionId, input, signal) {
        const state = parseDraftCustomReport(await request(`${draftReportPath(testId, sessionId)}/decision`, 'POST', signal, input, false, 200));
        if (state.draftRevision !== input.revision) throw new ApiError('客製報告設定與目前草稿不符。', 'INVALID_RESPONSE');
        return state;
      },
      async createPreview(testId, sessionId, input, signal) {
        const preview = parseCustomReportPreview(await request(`${draftReportPath(testId, sessionId)}/previews`, 'POST', signal, input, false, 202));
        if (preview.draftRevision !== input.revision) throw new ApiError('客製報告預覽與目前草稿不符。', 'INVALID_RESPONSE');
        return preview;
      },
      async getPreview(testId, sessionId, previewId, signal) {
        const preview = parseCustomReportPreview(await request(`${draftReportPath(testId, sessionId)}/previews/${id(previewId)}`, 'GET', signal, undefined, false, 200));
        if (preview.id !== previewId) throw new ApiError('客製報告預覽與查詢不符。', 'INVALID_RESPONSE');
        return preview;
      },
      async adopt(testId, sessionId, input, signal) {
        const state = parseDraftCustomReport(await request(`${draftReportPath(testId, sessionId)}/adopt`, 'POST', signal, input, false, 200));
        if (state.draftRevision !== input.revision || state.adoptedPreviewId !== input.previewId) {
          throw new ApiError('採用結果與指定的草稿或預覽不符。', 'INVALID_RESPONSE');
        }
        return state;
      },
    },
    async decideSimilarTest(testId, editingSessionId, reviewId, revision, selection, signal) {
      const data = record(await request(`/tests/${id(testId)}/editing-sessions/${id(editingSessionId)}/similar-test`, 'POST', signal,
        { id: reviewId, revision, choice: selection }, false, selection === 'continue' ? 202 : 200));
      if (selection === 'continue') {
        const run = parseRun(data.run);
        if (run.testId !== testId || run.editingSessionId !== editingSessionId || run.draftRevision !== revision || run.kind !== 'author') {
          throw new ApiError('新測試任務與目前草稿不符。', 'INVALID_RESPONSE');
        }
        return { run };
      }
      const test = parseTest(data.test);
      if (test.id === testId || !test.publishedVersionId || test.activeEditingSession?.status !== 'active') {
        throw new ApiError('相似案例的編輯週期不符。', 'INVALID_RESPONSE');
      }
      return { test };
    },
    async startEditingSession(testId, signal) {
      return parseSession(record(await request(`/tests/${id(testId)}/editing-session`, 'POST', signal, {})).session);
    },
    async getActiveEditingSession(testId, signal) {
      const data = record(await request(`/tests/${id(testId)}/editing-session`, 'GET', signal));
      return data.session === null ? null : parseSession(data.session);
    },
    async getEditingSession(testId, sessionId, signal) {
      return parseSession(record(await request(`/tests/${id(testId)}/editing-sessions/${id(sessionId)}`, 'GET', signal)).session);
    },
    async discardEditingSession(testId, sessionId, revision, signal) {
      await request(`/tests/${id(testId)}/editing-sessions/${id(sessionId)}/discard`, 'POST', signal, { revision, confirmed: true });
      // 以純讀端點確認真實狀態，不從 POST 成功碼推定已完成回收。
      return parseSession(record(await request(`/tests/${id(testId)}/editing-sessions/${id(sessionId)}`, 'GET', signal)).session);
    },
    async replaceDraftWithNewTest(testId, sessionId, revision, replyId, signal) {
      const data = record(await request(`/tests/${id(testId)}/editing-sessions/${id(sessionId)}/replace-with-new-test`, 'POST', signal, { revision, replyId, confirmed: true }));
      const sourceTest = parseTest(data.sourceTest);
      const test = parseTest(data.test);
      if (sourceTest.id !== testId || test.id === testId || test.workspaceId !== sourceTest.workspaceId) {
        throw new ApiError('放棄草稿與新增測試的回應不符。', 'INVALID_RESPONSE');
      }
      return { sourceTest, test };
    },
    async requestSummary(testId, editingSessionId, revision, validationRunId, signal) {
      return parseRun(record(await request(`/tests/${id(testId)}/draft/summary`, 'POST', signal, { editingSessionId, revision, validationRunId })).run);
    },
    async getWorkspace(workspaceId, signal) {
      const workspace = parseWorkspaceDetail(await request(`/workspaces/${id(workspaceId)}`, 'GET', signal));
      if (workspace.id !== workspaceId) throw new ApiError('Workspace 回應不符。', 'WORKSPACE_CONFLICT');
      return workspace;
    },
    async updateWorkspaceTestAccount(workspaceId, accountId, { revision, name, role, purpose }, signal) {
      const workspace = parseWorkspaceDetail(await request(`/workspaces/${id(workspaceId)}/test-accounts/${id(accountId)}`, 'PATCH', signal,
        { revision, name, role, purpose }, false, 200));
      if (workspace.id !== workspaceId || !workspace.settings?.testAccounts.some((account) => account.accountId === accountId)) {
        throw new ApiError('測試帳號或所屬 Workspace 不符。', 'WORKSPACE_CONFLICT');
      }
      return workspace;
    },
    async getWorkspaceAgentRuntime(workspaceId, signal) {
      return parseWorkspaceAgentRuntime(await request(`/workspaces/${id(workspaceId)}/agent-runtime`, 'GET', signal, undefined, false, 200), workspaceId);
    },
    async updateWorkspaceAgentRuntime(workspaceId, revision, selection, signal) {
      const { profileId, skillProfiles } = selection;
      return parseWorkspaceAgentRuntime(await request(`/workspaces/${id(workspaceId)}/agent-runtime`, 'PATCH', signal, { revision, profileId, skillProfiles }, false, 200), workspaceId);
    },
    async createWorkspace(name, signal) { return parseWorkspaceDetail(await request('/workspaces', 'POST', signal, name?.trim() ? { name: name.trim() } : {})); },
    async getWorkspaceConversation(workspaceId, signal) {
      const raw = record(await request(`/workspaces/${id(workspaceId)}/conversation`, 'GET', signal));
      const conversation = parseWorkspaceConversation(raw);
      if (conversation.workspaceId !== workspaceId) throw new ApiError('設定對話所屬 Workspace 不符。', 'WORKSPACE_CONFLICT');
      if (!signal?.aborted) recover(workspaceId, workspaceId, raw.messageRequest);
      return conversation;
    },
    async sendWorkspaceMessage(workspaceId, input, signal) {
      const data = await follow(workspaceId, workspaceId, crypto.randomUUID(), signal, {
        path: `/workspaces/${id(workspaceId)}/messages`, body: { content: input.content, revision: input.revision, contextRevision: input.contextRevision },
      });
      if (data.state !== 'dispatched') throw resultError(data);
      const run = await api.getRun(string(data.runId), signal, workspaceId);
      if (run.id !== data.runId || run.workspaceId !== workspaceId || run.testId !== null || run.authorMode !== 'workspace') throw new ApiError('設定任務所屬 Workspace 不符。', 'WORKSPACE_CONFLICT');
      return { run, conversationId: string(data.conversationId) };
    },
    async getWorkspaceProposal(workspaceId, proposalId, signal) { return ownedProposal(await request(proposalPath(workspaceId, proposalId), 'GET', signal), workspaceId, proposalId); },
    async confirmWorkspaceScope(workspaceId, proposalId, baseRevision, signal) { return ownedProposal(await request(`${proposalPath(workspaceId, proposalId)}/confirm-scope`, 'POST', signal, { baseRevision, confirmed: true }), workspaceId, proposalId); },
    async confirmWorkspaceProposal(workspaceId, proposalId, baseRevision, signal) {
      const data = record(await request(`${proposalPath(workspaceId, proposalId)}/confirm`, 'POST', signal, { baseRevision, confirmed: true }));
      const workspace = parseWorkspaceDetail(data.workspace);
      if (workspace.id !== workspaceId) throw new ApiError('Workspace 回應不符。', 'WORKSPACE_CONFLICT');
      return { workspace, proposal: ownedProposal(data.proposal, workspaceId, proposalId) };
    },
    async cancelWorkspaceProposal(workspaceId, proposalId, baseRevision, signal) { return ownedProposal(await request(`${proposalPath(workspaceId, proposalId)}/cancel`, 'POST', signal, { baseRevision, confirmed: true }), workspaceId, proposalId); },
    async saveWorkspaceProposalCredentials(workspaceId, proposalId, accountId, { baseRevision, expectedSecretVersion, username, password }, signal) {
      const encoder = new TextEncoder();
      if (!username || !password || encoder.encode(username).length > 4096 || encoder.encode(password).length > 4096) {
        throw new ApiError('登入帳號與密碼皆為必填，各限 4096 位元組。', 'INVALID_CREDENTIAL_LENGTH');
      }
      return mutateProposalCredentials(workspaceId, proposalId, accountId, 'PUT', { baseRevision, expectedSecretVersion, username, password }, signal);
    },
    async revokeWorkspaceProposalCredentials(workspaceId, proposalId, accountId, { baseRevision, expectedSecretVersion }, signal) {
      return mutateProposalCredentials(workspaceId, proposalId, accountId, 'DELETE', { baseRevision, expectedSecretVersion, confirmed: true }, signal);
    },
    async verifyWorkspaceProposalLogin(workspaceId, proposalId, { baseRevision, requestId, accountId, targetOrigin }, signal) {
      const data = record(await request(`${proposalPath(workspaceId, proposalId)}/verify-login`, 'POST', signal,
        { baseRevision, requestId, accountId, targetOrigin }, false, 202));
      const run = parseRun(data.run);
      if (run.workspaceId !== workspaceId || run.testId !== null || run.kind !== 'workspace_login_verification') {
        throw new ApiError('登入驗證任務與此 Workspace 不符。', 'WORKSPACE_CONFLICT');
      }
      return run;
    },
    async saveWorkspaceCredentials(workspaceId, roleId, input, signal) {
      if (!isProtectedCredentialTransport(base, window.location.href)) throw new ApiError('需 HTTPS 或明確的 loopback 本機連線才能保存登入資料。', 'INSECURE_TRANSPORT');
      if (!Number.isSafeInteger(input.expectedSecretVersion) || input.expectedSecretVersion < 0) throw new ApiError('需提供有效的登入資料版本。', 'INVALID_CREDENTIAL_VERSION');
      const role = parseWorkspaceRole(await request(`/workspaces/${id(workspaceId)}/roles/${id(roleId)}/credentials`, 'PUT', signal, { expectedSecretVersion: input.expectedSecretVersion, username: input.username, password: input.password }, true));
      if (role.roleId !== roleId || !role.configured) throw new ApiError('角色回應不符。', 'INVALID_RESPONSE');
      return role;
    },
    async revokeWorkspaceCredentials(workspaceId, roleId, expectedSecretVersion, signal) {
      if (!Number.isSafeInteger(expectedSecretVersion) || expectedSecretVersion < 0) throw new ApiError('需提供有效的登入資料版本。', 'INVALID_CREDENTIAL_VERSION');
      const data = record(await request(`/workspaces/${id(workspaceId)}/roles/${id(roleId)}/credentials`, 'DELETE', signal, { expectedSecretVersion, confirmed: true }, true));
      if (string(data.roleId) !== roleId || bool(data.configured)) throw new ApiError('角色撤銷回應不符。', 'INVALID_RESPONSE');
      return { roleId, secretRef: nullableString(data.secretRef), configured: false };
    },
    async getWorkspaceSettings(workspaceId, signal) {
      return parseWorkspaceSettings(await request(`/workspaces/${id(workspaceId)}`, 'GET', signal));
    },
    async updateWorkspaceSettings(workspaceId, input, signal) {
      // 只傳契約允許的欄位，避免 UI 資料或未定義欄位混入 PATCH。
      const body = {
        revision: input.revision,
        sites: input.sites?.map((site) => ({ name: site.name, url: site.url })),
        defaultTestUrl: input.defaultTestUrl, timeoutMs: input.timeoutMs,
      };
      return parseWorkspaceSettings(await request(`/workspaces/${id(workspaceId)}`, 'PATCH', signal, body));
    },
  };
  return api;}

export function isProtectedCredentialTransport(apiBase: string, pageUrl: string): boolean {
  try {
    const page = new URL(pageUrl);
    const api = new URL(apiBase, page);
    const loopback = (url: URL) => ['localhost', '127.0.0.1', '[::1]'].includes(url.hostname.toLowerCase());
    return !api.username && !api.password && (page.protocol === 'https:' || (page.protocol === 'http:' && loopback(page))) && (api.protocol === 'https:' || (api.protocol === 'http:' && loopback(api) && loopback(page)));
  } catch { return false; }
}

export function resolveMcpEndpoint(apiBase: string, pageUrl: string): string | null {
  try {
    const endpoint = new URL(apiBase, pageUrl);
    if (!['http:', 'https:'].includes(endpoint.protocol) || endpoint.username || endpoint.password || !/\/api\/?$/.test(endpoint.pathname)) return null;
    endpoint.pathname = endpoint.pathname.replace(/\/api\/?$/, '/mcp');
    endpoint.search = '';
    endpoint.hash = '';
    return endpoint.href;
  } catch { return null; }
}

export function resolveReportUrl(reportUrl: string | undefined, apiBase: string, pageUrl: string): string | null {
  if (!reportUrl) return null;
  try {
    const base = new URL(`${apiBase.replace(/\/+$/, '')}/`, pageUrl);
    const url = new URL(reportUrl, base);
    return url.protocol === 'http:' || url.protocol === 'https:' ? url.href : null;
  } catch {
    return null;
  }
}

export function resolveCustomReportPreviewUrl(preview: CustomReportPreview, apiBase: string, pageUrl: string): string | null {
  const href = resolveReportUrl(preview.reportUrl, apiBase, pageUrl);
  if (!href) return null;
  const directory = `runs/${encodeURIComponent(preview.evidenceRunId)}/artifacts`;
  const original = resolveReportUrl(`${directory}/custom-report.html`, apiBase, pageUrl);
  const rendered = resolveReportUrl(`${directory}/custom-report-preview-${encodeURIComponent(preview.id)}.html`, apiBase, pageUrl);
  return href === rendered || (!preview.sourcePreviewId && href === original) ? href : null;
}
