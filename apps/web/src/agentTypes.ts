import type { AgentExecutionApi } from './agentExecutionTypes';
// Agent 來源管理（AA-03）。引擎＝模型迴圈 profile；來源＝誰提供模型／Agent；執行位置＝managed 或 delegated。
export const AGENT_ROLES = ['workspace-setup', 'qa-author'] as const;
export type AgentRole = typeof AGENT_ROLES[number];
export const AGENT_ROLE_LABELS: Record<AgentRole, string> = { 'workspace-setup': 'Workspace 設定', 'qa-author': 'QA 撰寫' };
export type AgentKind = 'direct' | 'external' | 'corgi';
export const AGENT_KIND_LABELS: Record<AgentKind, string> = { direct: '直連模型', external: '外部 Agent', corgi: 'Corgi' };
export type AgentHealth = 'unchecked' | 'ok' | 'failed';
export type AgentProtocol = 'responses' | 'chat_completions';

export interface AgentSource {
  id: string;
  scope: 'site' | 'workspace';
  ownerWorkspaceId?: string;
  kind: AgentKind;
  name: string;
  enabled: boolean;
  roles: AgentRole[];
  revision: number;
  version: number;
  updatedAt: string;
  config: { baseURL?: string; protocol?: AgentProtocol; model?: string; engine?: string; project?: string; accessClient?: string; credentialConfigured: boolean };
  configured: boolean;
  health: AgentHealth;
  reason?: string;
  checkedAt?: string;
}

export interface AgentSourceDraft {
  name: string;
  kind: AgentKind;
  enabled: boolean;
  roles: AgentRole[];
  config: { baseURL: string; protocol: AgentProtocol; model: string; engine: string; project?: string; accessClient?: string; secret?: string; rotateSecret?: string };
}

export interface AgentGrantWorkspace { workspaceId: string; roles: AgentRole[] }
export interface AgentPolicyView {
  policy: { allowedOrigins: string[]; allowWorkspaceDirect: boolean; allowWorkspaceExternal: boolean; revision: number };
  defaults: Record<AgentRole, string | null>;
  grants: { sourceId: string; workspaces: AgentGrantWorkspace[] }[];
}

export type AgentAssignmentState = 'assigned' | 'pending_setup' | 'unassigned';
export interface AgentAssignmentView {
  role: AgentRole;
  state: AgentAssignmentState;
  sourceId?: string;
  sourceVersion?: number;
  sourceKind?: AgentKind;
  sourceName?: string;
  usable: boolean;
  reason?: string;
}
export interface AgentAssignments { revision: number; assignments: AgentAssignmentView[] }

export interface AgentProbeItem { check: string; status: 'ok' | 'failed' | 'unsupported'; reason?: string; latencyMs?: number }
export interface AgentProbeResult { traceId: string; checkedAt: string; items: AgentProbeItem[] }

/** workspaceId 省略代表全站範圍。 */
export interface AgentAdminApi extends AgentBridgeApi {
  listSources(workspaceId: string | undefined, signal?: AbortSignal): Promise<AgentSource[]>;
  createSource(workspaceId: string | undefined, draft: AgentSourceDraft, signal?: AbortSignal): Promise<AgentSource>;
  updateSource(workspaceId: string | undefined, id: string, expectedRevision: number, patch: Partial<AgentSourceDraft>, signal?: AbortSignal): Promise<AgentSource>;
  probeSource(workspaceId: string | undefined, id: string, checks: string[], signal?: AbortSignal): Promise<AgentProbeResult>;
  getPolicy(signal?: AbortSignal): Promise<AgentPolicyView>;
  putPolicy(input: AgentPolicyView, signal?: AbortSignal): Promise<AgentPolicyView>;
  getAssignments(workspaceId: string, signal?: AbortSignal): Promise<AgentAssignments>;
  /** 首次選用 Corgi 時回 202，帶 linkId；此時只寫入建立意圖，尚未呼叫 Corgi。 */
  putAssignments(workspaceId: string, expectedRevision: number, items: { role: AgentRole; sourceId: string | null }[], signal?: AbortSignal): Promise<AgentAssignments & { linkId?: string }>;
  getCorgiLink(workspaceId: string, signal?: AbortSignal): Promise<CorgiLink | null>;
  reconcileCorgiLink(workspaceId: string, signal?: AbortSignal): Promise<CorgiLink>;
  /** 母案：validate 離線檢查 Manifest；plan 與 Gateway 握手比對；register 補送缺件（不代為核准）。 */
  corgiParent(sourceId: string, action: 'validate' | 'plan' | 'register', signal?: AbortSignal): Promise<CorgiParentReport>;
}

export type CorgiLinkStatus = 'creating' | 'pending_setup' | 'partial' | 'available' | 'unavailable' | 'paused' | 'archived' | 'no_access';
export interface CorgiRequirement { name: string; available: boolean; reason?: string; pendingApproval?: boolean }
export interface CorgiLink {
  linkId: string; workspaceId: string; sourceId: string; externalProjectId: string; projectId?: string;
  status: CorgiLinkStatus; revision: number; lastCheckedAt?: string; reason?: string; traceId?: string; retryAt?: string;
  configured: number; available: number; total: number; requirements: CorgiRequirement[];
}
export interface CorgiParentCheck { check: string; status: 'ok' | 'failed' | 'pending' | 'skipped'; reason?: string; detail?: string }
export interface CorgiParentReport {
  operation: 'validate' | 'plan' | 'register'; ok: boolean; manifestHash?: string; traceId?: string; checkedAt: string;
  accessClient?: string; projectId?: string; registrationId?: string; checks: CorgiParentCheck[];
  items?: { Kind: string; Name: string; Status: string; ActionRequired: string }[];
}

export interface AgentBridgeApi extends AgentExecutionApi {
  listInstances(workspaceId: string | undefined, sourceId: string, signal?: AbortSignal): Promise<import('./agentBridgeTypes').AgentInstance[]>;
  createPairing(workspaceId: string | undefined, sourceId: string, input: import('./agentBridgeTypes').AgentPairingRequest, signal?: AbortSignal): Promise<import('./agentBridgeTypes').AgentPairing>;
  revokeInstance(workspaceId: string | undefined, sourceId: string, instanceId: string, signal?: AbortSignal): Promise<void>;
}
