import type { AgentTaskStatus } from '@agent-gateway/ui';

export interface Policy {
  workspace_ids: string[];
  capabilities: string[];
  tools: string[];
  resource_pools: string[];
  model_ids: string[];
  max_concurrency: number;
  model_request_budget: number;
}

export interface Project {
  id: string;
  name: string;
  background: string;
  policy_version: number;
  limits: Policy;
  policy: Policy;
  model_requests_used: number;
  model_requests_reserved: number;
}

export interface Workspace {
  id: string;
  project_id: string;
  name: string;
  enabled: boolean;
}

export interface KeyEntry {
  id: string;
  project_id: string;
  name: string;
  role: 'project' | 'project_admin';
  workspace_ids: string[];
  created_at: string;
  revoked_at: string | null;
}
export type AdminRole = 'platform_admin' | 'project_admin';

export interface Model {
  id: string;
  project_id: string;
  name: string;
  endpoint: string;
  model: string;
  enabled: boolean;
  credential_configured: boolean;
  version: number;
}
export type ModelSettings = Pick<Model, 'name' | 'endpoint' | 'model' | 'enabled'> & { credential?: string };

export interface GatewayNode {
  node_id: string;
  name: string;
  kind: 'manager' | 'worker';
  mode: 'managed' | 'self_managed';
  pool_id: string;
  capabilities: string[];
  ready_model_ids: string[];
  status: 'online' | 'busy' | 'draining' | 'offline';
  available_slots: number;
  last_heartbeat_at: string | null;
  capacity: number;
  project_ids: string[];
  enabled: boolean;
}
export type NodeSettings = Pick<GatewayNode, 'name' | 'kind' | 'mode' | 'pool_id' | 'capacity' | 'project_ids'>;

export interface ResourcePool {
  pool_id: string;
  capacity: number | null;
  occupied_slots: number;
  available_slots: number | null;
}

export interface GatewayTask {
  task_id: string;
  project_id: string;
  workspace_id: string;
  user_id: string;
  capability: string;
  status: AgentTaskStatus;
  policy_version: number;
  created_at: string;
  updated_at: string;
  reason_code?: string;
  attempt?: { attempt_id: string; node_id: string; lease_version: number; expires_at: string };
}

export interface AuditEvent {
  id: number;
  at: string;
  action: string;
  outcome: string;
  project_id?: string;
  workspace_id?: string;
  user_id?: string;
  task_id?: string;
  attempt_id?: string;
  node_id?: string;
  tool_id?: string;
  policy_version?: number;
}

export class AdminError extends Error {
  constructor(readonly status: number, readonly code?: string) {
    super(code ?? String(status));
  }
}

const errors: Record<string, string> = {
  unauthenticated: '管理身分無效或登入已過期。',
  forbidden: '目前身分無權執行這項操作。',
  not_found: '找不到這筆資料。請確認識別碼或重新載入。',
  invalid_request: 'Gateway 拒絕了欄位值。請檢查識別碼、欄位格式及授權範圍。',
  policy_denied: '啟用政策超過平台上限，請檢查識別碼與額度。',
  version_conflict: '政策已被更新。請載入目前版本，再確認要套用的變更。',
  conflict: '此識別碼已存在或資料狀態已變更。',
  invalid_state: '資料目前無法執行這項操作。請重新載入後再確認。',
};

export function describeAdminError(error: unknown): string {
  if (error instanceof AdminError) {
    return errors[error.code ?? ''] ?? (error.status === 409 ? errors.conflict : error.status === 401 ? errors.unauthenticated
      : `Gateway 無法處理這項操作（HTTP ${error.status}）。`);
  }
  return '無法連線至 Gateway。請確認服務已啟動後重試。';
}

const pathPart = encodeURIComponent;
const projectPath = (id: string) => `/projects/${pathPart(id)}`;
const json = (method: string, body: unknown) => ({ method, body: JSON.stringify(body) });

export function createAdminClient(onUnauthorized: () => void) {
  let sessionGeneration = 0;
  async function request<T>(path: string, options: RequestInit = {}): Promise<T> {
    const generation = sessionGeneration;
    const response = await fetch(`/v1/admin${path}`, {
      ...options,
      credentials: 'same-origin',
      cache: 'no-store',
      headers: options.body === undefined ? undefined : { 'Content-Type': 'application/json' },
    });
    if (!response.ok) {
      if (response.status === 401 && path !== '/session' && generation === sessionGeneration && !options.signal?.aborted) {
        onUnauthorized();
      }
      const failure = await response.json().catch(() => undefined);
      throw new AdminError(response.status, failure?.error?.code);
    }
    return response.status === 204 ? undefined as T : response.json();
  }

  return {
    session: (signal: AbortSignal) => request<{ role: AdminRole }>('/session', { signal }),
    async login(adminToken: string) {
      await request<{ role: 'platform_admin' }>('/session', json('POST', { admin_token: adminToken }));
      sessionGeneration += 1;
    },
    async logout() {
      await request<void>('/session', { method: 'DELETE' });
      sessionGeneration += 1;
    },
    projects: async (signal: AbortSignal) => (await request<{ projects: Project[] }>('/projects', { signal })).projects,
    project: (id: string, signal: AbortSignal) => request<Project>(projectPath(id), { signal }),
    createProject: (body: Pick<Project, 'id' | 'name' | 'background'>) => request<Project>('/projects', json('POST', body)),
    updateProject: (id: string, body: Pick<Project, 'name' | 'background'>) => request<Project>(projectPath(id), json('PATCH', body)),
    workspaces: async (id: string, signal: AbortSignal) =>
      (await request<{ workspaces: Workspace[] }>(`${projectPath(id)}/workspaces`, { signal })).workspaces,
    saveWorkspace: (project: string, workspace: string, body: Pick<Workspace, 'name' | 'enabled'>) =>
      request<Workspace>(`${projectPath(project)}/workspaces/${pathPart(workspace)}`, json('PUT', body)),
    savePolicy: (id: string, body: { expected_version: number; policy: Policy; limits?: Policy }) =>
      request<Project>(`${projectPath(id)}/policy`, json('PUT', body)),
    keys: async (id: string, signal: AbortSignal) =>
      (await request<{ keys: KeyEntry[] }>(`${projectPath(id)}/keys`, { signal })).keys,
    issueKey: (id: string, body: Pick<KeyEntry, 'name' | 'role' | 'workspace_ids'>) =>
      request<{ key: KeyEntry; token: string }>(`${projectPath(id)}/keys`, json('POST', body)),
    rotateKey: (project: string, key: string) =>
      request<{ key: KeyEntry; token: string }>(`${projectPath(project)}/keys/${pathPart(key)}/rotate`, json('POST', {})),
    revokeKey: (project: string, key: string) =>
      request<void>(`${projectPath(project)}/keys/${pathPart(key)}`, { method: 'DELETE' }),
    models: async (id: string, signal: AbortSignal) =>
      (await request<{ models: Model[] }>(`${projectPath(id)}/models`, { signal })).models,
    saveModel: (project: string, model: string, body: ModelSettings) =>
      request<Model>(`${projectPath(project)}/models/${pathPart(model)}`, json('PUT', body)),
    nodes: async (signal: AbortSignal) => (await request<{ nodes: GatewayNode[] }>('/nodes', { signal })).nodes,
    createNode: (body: NodeSettings & { id: string }) => request<{ node: GatewayNode; token: string }>('/nodes', json('POST', body)),
    updateNode: (id: string, body: NodeSettings & { enabled: boolean }) => request<GatewayNode>(`/nodes/${pathPart(id)}`, json('PUT', body)),
    resourcePool: (id: string, signal: AbortSignal) => request<ResourcePool>(`/resource-pools/${pathPart(id)}`, { signal }),
    saveResourcePool: (id: string, capacity: ResourcePool['capacity']) =>
      request<ResourcePool>(`/resource-pools/${pathPart(id)}`, json('PUT', { capacity })),
    tasks: async (project: string, signal: AbortSignal) => {
      const filter = project ? `?project_id=${pathPart(project)}` : '';
      return (await request<{ tasks: GatewayTask[] }>(`/tasks${filter}`, { signal })).tasks;
    },
    audit: async (project: string, after: number, limit: number, signal: AbortSignal) => {
      const params = new URLSearchParams({ after_id: String(after), limit: String(limit) });
      if (project) params.set('project_id', project);
      return (await request<{ events: AuditEvent[] }>(`/audit?${params}`, { signal })).events;
    },
  };
}

export type AdminClient = ReturnType<typeof createAdminClient>;
