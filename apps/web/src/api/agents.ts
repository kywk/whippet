import { t } from '../i18n';
import type { ManagerStatus } from '../managerTypes';
import { AGENT_ROLES } from '../agentTypes';
import type { AgentInstance, AgentInstanceWork, AgentPairing } from '../agentBridgeTypes';
import { EXEC_STAGES } from '../agentExecutionTypes';
import type { ExecEligibility, ExecPolicy, ExecProbe } from '../agentExecutionTypes';
import type {
  AgentAssignments, AgentKind, CorgiLink, CorgiParentReport, AgentPolicyView, AgentProbeResult,
  AgentRole, AgentSource, AgentSourceDraft,
} from '../agentTypes';
import type { AgentToken, AgentToolAudit, WhippetApi } from '../types';
import { ApiError } from './errors';
import {
  record, string, optionalString, revision, bool, nullableString, array, choice, optionalNumber,
  positiveRevision, items,
} from './parse';
import type { Request } from './transport';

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
    available: optionalNumber(d.available) ?? 0, total: optionalNumber(d.total) ?? 0,
    aliases: array(d.aliases ?? [], (item) => {
      const r = record(item);
      return { name: string(r.name), available: bool(r.available), reason: optionalString(r.reason) };
    }),
  };
}
function parseCorgiReport(value: unknown): CorgiParentReport {
  const d = record(value);
  return {
    ok: bool(d.ok), checkedAt: string(d.checkedAt), projectId: string(d.projectId),
    checks: array(d.checks ?? [], (item) => {
      const c = record(item);
      return { check: string(c.check), status: choice(c.status, ['ok', 'failed'] as const), reason: optionalString(c.reason), detail: optionalString(c.detail) };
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
function parseAgentPairing(value: unknown): AgentPairing {
  const data = record(value);
  return {
    code: string(data.code), expiresAt: string(data.expiresAt), installCommand: string(data.installCommand),
    installSteps: data.installSteps == null ? [] : array(data.installSteps, string),
    installStepCodes: data.installStepCodes == null ? undefined : array(data.installStepCodes, string),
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
    id: string(data.id), name: optionalString(data.name), nameCode: optionalString(data.nameCode), state: choice(data.state, ['pending', 'connected', 'revoked'] as const),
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

function parseAgentToken(value: unknown, workspaceId: string): AgentToken {
  const data = record(value);
  if (Object.hasOwn(data, 'token') || Object.hasOwn(data, 'digest') || Object.hasOwn(data, 'hash') || Object.hasOwn(data, 'prefix')) throw new ApiError(t('api.theAgentTokenListContainsSecret'), 'INVALID_RESPONSE');
  const result = { id: string(data.id), workspaceId: string(data.workspaceId), name: string(data.name), createdAt: string(data.createdAt), revokedAt: nullableString(data.revokedAt), lastUsedAt: nullableString(data.lastUsedAt) };
  if (result.workspaceId !== workspaceId) throw new ApiError(t('api.theAgentTokenBelongsToA'), 'WORKSPACE_CONFLICT');
  return result;
}

function parseAgentToolAudit(value: unknown, workspaceId: string): AgentToolAudit {
  const data = record(value);
  const result = { id: string(data.id), tokenId: string(data.tokenId), workspaceId: string(data.workspaceId), toolName: string(data.toolName), decision: choice(data.decision, ['allowed', 'denied', 'rate_limited', 'failed'] as const), occurredAt: string(data.occurredAt) };
  if (result.workspaceId !== workspaceId) throw new ApiError(t('api.theAuditEntryBelongsToA'), 'WORKSPACE_CONFLICT');
  return result;
}

type AgentsApi = Pick<WhippetApi,
  | 'agents' | 'managers' | 'listAgentTokens' | 'createAgentToken'
  | 'revokeAgentToken' | 'listAgentToolAudit'
>;

export function createAgentsApi(request: Request): AgentsApi {
  const id = encodeURIComponent;
  return {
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
      async archiveCorgiLink(workspaceId, projectId, reason, signal) {
        const d = record(await request(`/workspaces/${id(workspaceId)}/corgi-link/archive`, 'POST', signal, { requestId: agentRequestId(), projectId, reason }, false, 200));
        return parseCorgiLink(d.link);
      },
      async corgiParent(sourceId, signal) {
        return parseCorgiReport(await request(`/admin/agent-sources/${id(sourceId)}/diagnose`, 'POST', signal, {}, false, 200));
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
        if (manager.id !== managerId) throw new ApiError(t('api.theManagerIdDoesNotMatch'), 'INVALID_RESPONSE');
        return manager;
      },
    },
    async listAgentTokens(workspaceId, signal) {
      return items(await request(`/workspaces/${id(workspaceId)}/agent-tokens`, 'GET', signal, undefined, false, 200), (value) => parseAgentToken(value, workspaceId));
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
  };
}
