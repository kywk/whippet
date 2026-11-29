import { ApiError } from './api';
import { canIssueSupervisorAccess, canProbeSupervisor } from './aiSupervisorTypes';
import type { AiSupervisor, AiSupervisorApi, AiSupervisorWorkspace } from './aiSupervisorTypes';

export function createMockAiSupervisors(workspaceId: string, canManage: () => boolean): AiSupervisorApi {
  const now = new Date().toISOString();
  const capacity = { assignedWorkers: 0, retainedLaunches: 0, running: 0, reportedFreeLaunches: null,
    reportedFreeDispatches: null, launchable: null, dispatchable: null };
  const capabilities: NonNullable<AiSupervisorWorkspace['capabilities']> = {
    engines: ['builtin'], modelModes: ['managed'], operations: [], runKinds: ['author'], skillIds: ['test-author'], maxWorkers: 0, maxLaunches: 0,
  };
  const aWorkspace: AiSupervisorWorkspace = {
    workspaceId, tokenId: 'demo-token-a', registrationId: 'demo-registration-a', connection: 'online', lastActivityAt: now,
    capabilities, capacity, allowedOperations: [],
    readiness: 'needs_configuration', probeId: null, verifiedAt: null, reasons: ['key_missing'],
  };
  const a: AiSupervisor = {
    id: 'demo-supervisor-a', name: '主管 A', enabled: true, revision: 1, operations: [], limits: { workers: 0, launches: 0 },
    workspaceIds: [workspaceId], workspaces: [aWorkspace],
    model: {
      mode: 'managed', engine: 'builtin', provider: 'openai-responses', model: 'demo-model', configVersion: 1,
      profileId: 'demo-profile', probeNodeId: 'demo-node', key: { configured: false, version: 0 }, missingFields: ['apiKey'],
    },
  };
  const b: AiSupervisor = {
    ...a, id: 'demo-supervisor-b', name: '主管 B',
    model: { ...a.model, mode: 'self_managed', engine: 'codex', key: null, profileId: null, probeNodeId: null, missingFields: [] },
    workspaces: [{
      ...aWorkspace, tokenId: 'demo-token-b', registrationId: 'demo-registration-b',
      capabilities: { ...capabilities, engines: ['codex'], modelModes: ['self_managed'] },
      readiness: 'ready', probeId: 'demo-probe-b', verifiedAt: now, reasons: [],
    }],
  };
  const supervisors = new Map([a, b].map((supervisor) => [supervisor.id, supervisor]));
  const created = new Map<string, string>();
  const issued = new Map<string, string>();

  function authorize(signal: AbortSignal) {
    signal.throwIfAborted();
    if (!canManage()) throw new ApiError('AI 主管由 Super Admin 管理。', 'forbidden', 403);
  }

  function waiting(id: string, model: AiSupervisor['model']): AiSupervisorWorkspace {
    return {
      workspaceId: id, tokenId: null, registrationId: null, connection: 'waiting_connection', lastActivityAt: null,
      capabilities: null, capacity, allowedOperations: [], readiness: model.missingFields.length ? 'needs_configuration' : 'needs_probe',
      probeId: null, verifiedAt: null, reasons: ['waiting_connection'],
    };
  }

  return {
    async list(_after, signal, scope) {
      authorize(signal);
      return { items: [...supervisors.values()].filter((item) => !scope || item.workspaceIds.includes(scope)), nextAfter: null };
    },
    async create(input, signal) {
      authorize(signal);
      const previousId = created.get(input.requestId);
      if (previousId) return supervisors.get(previousId)!;
      const managed = input.modelMode === 'managed';
      const model: AiSupervisor['model'] = {
        mode: input.modelMode, engine: null, provider: null, model: null, profileId: null, probeNodeId: null, configVersion: 1,
        key: managed ? { configured: false, version: 0 } : null,
        missingFields: managed ? ['engine', 'provider', 'model', 'profileId', 'apiKey'] : ['engine', 'provider', 'model'],
      };
      const supervisor: AiSupervisor = {
        id: crypto.randomUUID(), revision: 1, name: input.name, enabled: true, workspaceIds: input.workspaceIds,
        operations: [], limits: { workers: 0, launches: 0 }, model, workspaces: input.workspaceIds.map((id) => waiting(id, model)),
      };
      supervisors.set(supervisor.id, supervisor);
      created.set(input.requestId, supervisor.id);
      return supervisor;
    },
    async setPolicy(snapshot, { workspaceIds, operations, limits }, signal) {
      authorize(signal);
      const supervisor = supervisors.get(snapshot.id);
      if (!supervisor || supervisor.revision !== snapshot.revision) throw new ApiError('主管政策已變更。', 'stale_revision', 409);
      const workspaces = workspaceIds.map((id) => supervisor.workspaces.find((workspace) => workspace.workspaceId === id) ?? waiting(id, supervisor.model));
      supervisors.set(supervisor.id, { ...supervisor, revision: supervisor.revision + 1, workspaceIds, operations, limits, workspaces });
    },
    async issueAccess(supervisorId, workspaceId, input, signal) {
      authorize(signal);
      const supervisor = supervisors.get(supervisorId);
      const workspace = supervisor?.workspaces.find((item) => item.workspaceId === workspaceId);
      if (!supervisor || !workspace || !canIssueSupervisorAccess(supervisor, workspace)) throw new ApiError('找不到可核發憑證的 Workspace。', 'not_found', 404);
      const previousTokenId = issued.get(input.requestId);
      if (previousTokenId) return { tokenId: previousTokenId };
      if (workspace.tokenId !== input.expectedTokenId) throw new ApiError('主管憑證已變更。', 'stale_revision', 409);
      const tokenId = crypto.randomUUID();
      const workspaces = supervisor.workspaces.map((item) => item === workspace ? { ...waiting(workspaceId, supervisor.model), tokenId } : item);
      supervisors.set(supervisor.id, { ...supervisor, workspaces });
      issued.set(input.requestId, tokenId);
      return { tokenId, token: `demo-${tokenId}`, url: new URL('/mcp', window.location.href).href };
    },
    async change(snapshot, change, signal) {
      authorize(signal);
      const supervisor = supervisors.get(snapshot.id);
      if (!supervisor || supervisor.model.configVersion !== snapshot.model.configVersion) {
        throw new ApiError('主管設定已變更，請重新載入後再試。', 'stale_revision', 409);
      }
      if (change.action === 'retry') {
        const workspace = supervisor.workspaces.find((item) => item.workspaceId === change.workspaceId);
        if (!workspace || !canProbeSupervisor(supervisor, workspace)) {
          throw new ApiError('主管目前無法驗證模型。', 'action_unavailable', 409);
        }
        const workspaces = supervisor.workspaces.map((item): AiSupervisorWorkspace => item === workspace
          ? { ...workspace, readiness: 'ready', reasons: [], probeId: change.requestId, verifiedAt: new Date().toISOString() } : item);
        supervisors.set(supervisor.id, { ...supervisor, workspaces });
        return;
      }

      const model = { ...supervisor.model };
      if (change.action === 'configure') {
        Object.assign(model, change.settings);
        model.key = model.mode === 'managed' ? model.key ?? { configured: false, version: 0 } : null;
      } else {
        if (!model.key || model.key.version !== snapshot.model.key?.version) {
          throw new ApiError('模型金鑰版本已變更，請重新載入後再試。', 'stale_revision', 409);
        }
        model.key = { configured: change.action === 'setKey', version: model.key.version + 1 };
      }
      const required = model.mode === 'managed' ? ['engine', 'provider', 'model', 'profileId'] as const
        : ['engine', 'provider', 'model'] as const;
      model.missingFields = required.filter((field) => model[field] === null);
      if (model.key && !model.key.configured) model.missingFields.push('apiKey');
      model.configVersion++;
      const workspaces = supervisor.workspaces.map((workspace): AiSupervisorWorkspace => ({
        ...workspace, probeId: null, verifiedAt: null, readiness: model.missingFields.length ? 'needs_configuration' : 'needs_probe',
        reasons: model.missingFields.includes('apiKey') ? ['key_missing'] : ['verification_required'],
      }));
      supervisors.set(supervisor.id, { ...supervisor, model, workspaces });
    },
  };
}
