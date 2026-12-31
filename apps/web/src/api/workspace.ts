import { t } from '../i18n';
import {
  WORKSPACE_ARCHIVE_MODES, WORKSPACE_MANAGEMENT_STATES, WORKSPACE_MEMBER_ROLES, WORKSPACE_TEST_SCOPES,
  WORKSPACE_VERIFICATION_REASONS,
} from '../types';
import type {
  ManagedWorkspace, WorkspaceManagement, WorkspacePermissions, WorkspaceSiteLogin,
  WorkspaceSiteReadiness, WorkspaceSummary, WorkspaceMember, WorkspaceAccountCredentials,
  WorkspaceProposalCredentialInput, WorkspaceProposalCredentialVersion, BrowserSession, WhippetApi,
  WorkspaceCapabilities, WorkspaceCapability, WorkspaceConfig, WorkspaceConversationData,
  WorkspaceDetail, WorkspaceProposal, WorkspaceRoleRef, WorkspaceSettingsResponse,
} from '../types';
import { ApiError } from './errors';
import {
  record, string, revision, parseWorkspaceSnapshot, bool, nullableString, array, choice,
  positiveRevision, parseMessage, items,
} from './parse';
import { isProtectedCredentialTransport } from './transport';
import type { Request } from './transport';
import type { Messages } from './messages';
import { parseRun } from './history';

function parseWorkspaceSettings(value: unknown): WorkspaceSettingsResponse {
  const data = record(value);
  return { id: string(data.id), name: string(data.name), ...parseWorkspaceSnapshot(data) };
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
  if (timeoutMs < 1 || timeoutMs > 3_600_000) throw new ApiError(t('api.theWorkspaceTimeoutHasAnInvalid'), 'INVALID_RESPONSE');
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
  if (role.configured && (!role.secretRef || !role.secretVersion)) throw new ApiError(t('api.aConfiguredRoleIsMissingA'), 'INVALID_RESPONSE');
  return role;
}

function parseWorkspaceAccountCredentials(value: unknown): WorkspaceAccountCredentials {
  const data = record(value);
  const secretVersion = data.secretVersion === null ? null : positiveRevision(data.secretVersion);
  const configured = bool(data.configured);
  if (configured && secretVersion === null) throw new ApiError(t('api.aConfiguredAccountIsMissingIts'), 'INVALID_RESPONSE');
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
  if (managementRevision < 1) throw new ApiError(t('api.theWorkspaceManagementVersionHasAn'), 'INVALID_RESPONSE');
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
  if (workspace.id !== workspaceId) throw new ApiError(t('api.theWorkspaceResponseDoesNotMatch'), 'WORKSPACE_CONFLICT');
  const impact = record(data.impact);
  return { workspace, impact: {
    queuedRuns: revision(impact.queuedRuns), activeRuns: revision(impact.activeRuns), externalClaims: revision(impact.externalClaims),
    browserLeases: revision(impact.browserLeases), unreleasedRunSlots: revision(impact.unreleasedRunSlots),
  } };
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
  if (result.currentProposal && result.currentProposal.workspaceId !== result.id) throw new ApiError(t('api.theProposalBelongsToADifferent'), 'WORKSPACE_CONFLICT');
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

const browserSessionId = /^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i;
function parseBrowserSession(value: unknown): BrowserSession {
  const data = record(value);
  const sessionId = string(data.sessionId);
  const leaseId = string(data.leaseId);
  if (!browserSessionId.test(sessionId) || !browserSessionId.test(leaseId)) throw new ApiError(t('api.theBrowserSessionIdHasAn'), 'INVALID_RESPONSE');
  return {
    sessionId, leaseId, state: choice(data.state, ['opening', 'ready'] as const),
    createdAt: string(data.createdAt), deadlineAt: string(data.deadlineAt),
  };
}

type WorkspaceApi = Pick<WhippetApi,
  | 'adminWorkspaces' | 'listBrowserSessions' | 'listMembers' | 'updateMember'
  | 'listWorkspaces' | 'getWorkspace' | 'updateWorkspaceTestAccount' | 'createWorkspace'
  | 'getWorkspaceConversation' | 'sendWorkspaceMessage' | 'getWorkspaceProposal' | 'confirmWorkspaceScope'
  | 'confirmWorkspaceProposal' | 'cancelWorkspaceProposal' | 'saveWorkspaceProposalCredentials' | 'revokeWorkspaceProposalCredentials'
  | 'verifyWorkspaceProposalLogin' | 'saveWorkspaceCredentials' | 'revokeWorkspaceCredentials' | 'getWorkspaceSettings'
  | 'updateWorkspaceSettings'
>;

export function createWorkspaceApi(request: Request, base: string, messages: Messages, getRun: WhippetApi['getRun']): WorkspaceApi {
  const id = encodeURIComponent;
  const { follow, recover, resultError } = messages;
  const adminWorkspacePath = (workspaceId: string) => `/admin/workspaces/${id(workspaceId)}`;
  const proposalPath = (workspaceId: string, proposalId: string) => `/workspaces/${id(workspaceId)}/proposals/${id(proposalId)}`;
  async function mutateProposalCredentials(workspaceId: string, proposalId: string, accountId: string, method: 'PUT' | 'DELETE',
    input: WorkspaceProposalCredentialInput | (WorkspaceProposalCredentialVersion & { confirmed: true }), signal?: AbortSignal) {
    if (!isProtectedCredentialTransport(base, window.location.href)) throw new ApiError(t('api.managingSignInDetailsRequiresHttps'), 'INSECURE_TRANSPORT');
    if (!Number.isSafeInteger(input.expectedSecretVersion) || input.expectedSecretVersion < 0) throw new ApiError(t('api.aValidSignInDetailsVersion'), 'INVALID_CREDENTIAL_VERSION');
    const data = await request(`${proposalPath(workspaceId, proposalId)}/test-accounts/${id(accountId)}/credentials`, method, signal, input, true, 200);
    const result = parseWorkspaceAccountCredentials(data);
    if (result.accountId !== accountId || result.configured !== (method === 'PUT')) throw new ApiError(t('api.theAccountCredentialResponseDoesNot'), 'INVALID_RESPONSE');
    return result;
  }
  function ownedProposal(value: unknown, workspaceId: string, proposalId: string) {
    const proposal = parseWorkspaceProposal(value);
    if (proposal.workspaceId !== workspaceId || proposal.id !== proposalId) throw new ApiError(t('api.theProposalIdOrItsWorkspace'), 'WORKSPACE_CONFLICT');
    return proposal;
  }
  return {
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
        if (updated.workspace.name !== name) throw new ApiError(t('api.theResponseForRenamingTheWorkspace'), 'INVALID_RESPONSE');
        return updated;
      },
      async archive(workspaceId, revision, mode, signal) {
        const updated = parseManagedWorkspace(await request(`${adminWorkspacePath(workspaceId)}/archive`, 'POST', signal, { revision, mode }, false, [200, 202]), workspaceId);
        if (updated.workspace.management.state === 'active' || updated.workspace.management.archiveMode !== mode) {
          throw new ApiError(t('api.theWorkspaceArchiveStatusResponseDoes'), 'INVALID_RESPONSE');
        }
        return updated;
      },
      async restore(workspaceId, revision, signal) {
        const updated = parseManagedWorkspace(await request(`${adminWorkspacePath(workspaceId)}/restore`, 'POST', signal, { revision }, false, 200), workspaceId);
        if (updated.workspace.management.state !== 'active') throw new ApiError(t('api.theWorkspaceRestoreStatusResponseDoes'), 'INVALID_RESPONSE');
        return updated;
      },
    },
    async listBrowserSessions(workspaceId, signal) {
      return items(await request(`/workspaces/${id(workspaceId)}/browser-sessions`, 'GET', signal, undefined, false, 200), parseBrowserSession);
    },
    async listMembers(workspaceId, signal) {
      return items(await request(`/workspaces/${id(workspaceId)}/members`, 'GET', signal, undefined, false, 200), parseMember);
    },
    async updateMember(workspaceId, userId, role, signal) {
      const member = parseMember(record(await request(`/workspaces/${id(workspaceId)}/members/${id(userId)}`, 'PUT', signal, { role }, false, 200)).member);
      if (member.id !== userId || member.role !== role) throw new ApiError(t('api.theResponseForSavingTheWorkspace'), 'INVALID_RESPONSE');
      return member;
    },
    async listWorkspaces(signal) {
      return items(await request('/workspaces', 'GET', signal), parseWorkspaceDetail);
    },
    async getWorkspace(workspaceId, signal) {
      const workspace = parseWorkspaceDetail(await request(`/workspaces/${id(workspaceId)}`, 'GET', signal));
      if (workspace.id !== workspaceId) throw new ApiError(t('api.theWorkspaceResponseDoesNotMatch'), 'WORKSPACE_CONFLICT');
      return workspace;
    },
    async updateWorkspaceTestAccount(workspaceId, accountId, { revision, name, role, purpose }, signal) {
      const workspace = parseWorkspaceDetail(await request(`/workspaces/${id(workspaceId)}/test-accounts/${id(accountId)}`, 'PATCH', signal,
        { revision, name, role, purpose }, false, 200));
      if (workspace.id !== workspaceId || !workspace.settings?.testAccounts.some((account) => account.accountId === accountId)) {
        throw new ApiError(t('api.theTestAccountOrItsWorkspace'), 'WORKSPACE_CONFLICT');
      }
      return workspace;
    },
    async createWorkspace(name, signal) { return parseWorkspaceDetail(await request('/workspaces', 'POST', signal, name?.trim() ? { name: name.trim() } : {})); },
    async getWorkspaceConversation(workspaceId, signal) {
      const raw = record(await request(`/workspaces/${id(workspaceId)}/conversation`, 'GET', signal));
      const conversation = parseWorkspaceConversation(raw);
      if (conversation.workspaceId !== workspaceId) throw new ApiError(t('api.theSetupConversationBelongsToA'), 'WORKSPACE_CONFLICT');
      if (!signal?.aborted) recover(workspaceId, workspaceId, raw.messageRequest);
      return conversation;
    },
    async sendWorkspaceMessage(workspaceId, input, signal) {
      const data = await follow(workspaceId, workspaceId, crypto.randomUUID(), signal, {
        path: `/workspaces/${id(workspaceId)}/messages`, body: { content: input.content, revision: input.revision, contextRevision: input.contextRevision },
      });
      if (data.state !== 'dispatched') throw resultError(data);
      const run = await getRun(string(data.runId), signal, workspaceId);
      if (run.id !== data.runId || run.workspaceId !== workspaceId || run.testId !== null || run.authorMode !== 'workspace') throw new ApiError(t('api.theSetupTaskBelongsToA'), 'WORKSPACE_CONFLICT');
      return { run, conversationId: string(data.conversationId) };
    },
    async getWorkspaceProposal(workspaceId, proposalId, signal) { return ownedProposal(await request(proposalPath(workspaceId, proposalId), 'GET', signal), workspaceId, proposalId); },
    async confirmWorkspaceScope(workspaceId, proposalId, baseRevision, signal) { return ownedProposal(await request(`${proposalPath(workspaceId, proposalId)}/confirm-scope`, 'POST', signal, { baseRevision, confirmed: true }), workspaceId, proposalId); },
    async confirmWorkspaceProposal(workspaceId, proposalId, baseRevision, signal) {
      const data = record(await request(`${proposalPath(workspaceId, proposalId)}/confirm`, 'POST', signal, { baseRevision, confirmed: true }));
      const workspace = parseWorkspaceDetail(data.workspace);
      if (workspace.id !== workspaceId) throw new ApiError(t('api.theWorkspaceResponseDoesNotMatch'), 'WORKSPACE_CONFLICT');
      return { workspace, proposal: ownedProposal(data.proposal, workspaceId, proposalId) };
    },
    async cancelWorkspaceProposal(workspaceId, proposalId, baseRevision, signal) { return ownedProposal(await request(`${proposalPath(workspaceId, proposalId)}/cancel`, 'POST', signal, { baseRevision, confirmed: true }), workspaceId, proposalId); },
    async saveWorkspaceProposalCredentials(workspaceId, proposalId, accountId, { baseRevision, expectedSecretVersion, username, password }, signal) {
      const encoder = new TextEncoder();
      if (!username || !password || encoder.encode(username).length > 4096 || encoder.encode(password).length > 4096) {
        throw new ApiError(t('api.usernameAndPasswordAreRequiredUp'), 'INVALID_CREDENTIAL_LENGTH');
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
        throw new ApiError(t('api.theSignInVerificationTaskDoes'), 'WORKSPACE_CONFLICT');
      }
      return run;
    },
    async saveWorkspaceCredentials(workspaceId, roleId, input, signal) {
      if (!isProtectedCredentialTransport(base, window.location.href)) throw new ApiError(t('api.savingSignInDetailsRequiresHttps'), 'INSECURE_TRANSPORT');
      if (!Number.isSafeInteger(input.expectedSecretVersion) || input.expectedSecretVersion < 0) throw new ApiError(t('api.aValidSignInDetailsVersion'), 'INVALID_CREDENTIAL_VERSION');
      const role = parseWorkspaceRole(await request(`/workspaces/${id(workspaceId)}/roles/${id(roleId)}/credentials`, 'PUT', signal, { expectedSecretVersion: input.expectedSecretVersion, username: input.username, password: input.password }, true));
      if (role.roleId !== roleId || !role.configured) throw new ApiError(t('api.theRoleResponseDoesNotMatch'), 'INVALID_RESPONSE');
      return role;
    },
    async revokeWorkspaceCredentials(workspaceId, roleId, expectedSecretVersion, signal) {
      if (!Number.isSafeInteger(expectedSecretVersion) || expectedSecretVersion < 0) throw new ApiError(t('api.aValidSignInDetailsVersion'), 'INVALID_CREDENTIAL_VERSION');
      const data = record(await request(`/workspaces/${id(workspaceId)}/roles/${id(roleId)}/credentials`, 'DELETE', signal, { expectedSecretVersion, confirmed: true }, true));
      if (string(data.roleId) !== roleId || bool(data.configured)) throw new ApiError(t('api.theRoleRevocationResponseDoesNot'), 'INVALID_RESPONSE');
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
}
