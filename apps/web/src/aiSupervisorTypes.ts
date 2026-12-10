import type { AiPage } from './aiTeamTypes';
export type AiMode = 'managed' | 'self_managed';
export type AiProvider = 'opencode' | 'openai-responses';
import type { TeamAccess, TeamRunKind } from './aiTeamTypes';
import type { AgentRuntimeSkill, SUPERVISOR_CONNECTIONS, SUPERVISOR_ENGINES, SUPERVISOR_MODEL_FIELDS, SUPERVISOR_OPERATIONS, SUPERVISOR_READINESS, SUPERVISOR_REASON_LABELS } from './types';

export type AiSupervisorEngine = typeof SUPERVISOR_ENGINES[number];
export type AiSupervisorReason = keyof typeof SUPERVISOR_REASON_LABELS;
export type AiSupervisorConnection = typeof SUPERVISOR_CONNECTIONS[number];
export type AiSupervisorOperation = typeof SUPERVISOR_OPERATIONS[number];

export interface AiSupervisorModelSettings {
  mode: AiMode;
  engine: AiSupervisorEngine | null;
  provider: AiProvider | null;
  model: string | null;
  profileId: string | null;
  probeNodeId: string | null;
}

export interface AiSupervisorWorkspace {
  workspaceId: string;
  tokenId: string | null;
  registrationId: string | null;
  connection: AiSupervisorConnection;
  lastActivityAt: string | null;
  capabilities: {
    engines: AiSupervisorEngine[];
    modelModes: AiMode[];
    operations: AiSupervisorOperation[];
    runKinds: TeamRunKind[];
    skillIds: AgentRuntimeSkill[];
    maxWorkers: number;
    maxLaunches: number;
  } | null;
  allowedOperations: AiSupervisorOperation[];
  readiness: typeof SUPERVISOR_READINESS[number];
  probeId: string | null;
  verifiedAt: string | null;
  reasons: AiSupervisorReason[];
  capacity: {
    assignedWorkers: number;
    retainedLaunches: number;
    running: number;
    reportedFreeLaunches: number | null;
    reportedFreeDispatches: number | null;
    launchable: number | null;
    dispatchable: number | null;
  };
}

export interface AiSupervisor {
  id: string;
  name: string;
  enabled: boolean;
  revision: number;
  workspaceIds: string[];
  operations: AiSupervisorOperation[];
  limits: { workers: number; launches: number };
  model: AiSupervisorModelSettings & {
    configVersion: number;
    key: { configured: boolean; version: number } | null;
    missingFields: typeof SUPERVISOR_MODEL_FIELDS[number][];
  };
  workspaces: AiSupervisorWorkspace[];
}

export interface NewAiSupervisor {
  name: string;
  workspaceIds: string[];
  modelMode: AiMode;
  requestId: string;
}

export type AiSupervisorAccess = TeamAccess;
export type SupervisorPolicySettings = Pick<AiSupervisor, 'workspaceIds' | 'operations' | 'limits'>;

export type AiSupervisorChange =
  | { action: 'configure'; settings: AiSupervisorModelSettings }
  | { action: 'setKey'; apiKey: string }
  | { action: 'revokeKey' }
  | { action: 'retry'; workspaceId: string; requestId: string };

export interface AiSupervisorApi {
  list(after: string | null, signal: AbortSignal, workspaceId?: string): Promise<AiPage<AiSupervisor>>;
  create(input: NewAiSupervisor, signal: AbortSignal): Promise<AiSupervisor>;
  setPolicy(supervisor: AiSupervisor, settings: SupervisorPolicySettings, signal: AbortSignal): Promise<void>;
  issueAccess(supervisorId: string, workspaceId: string, input: { requestId: string; expectedTokenId: string | null }, signal: AbortSignal): Promise<AiSupervisorAccess>;
  change(supervisor: AiSupervisor, change: AiSupervisorChange, signal: AbortSignal): Promise<void>;
}

export function canIssueSupervisorAccess(supervisor: AiSupervisor, workspace: AiSupervisorWorkspace): boolean {
  return supervisor.enabled && supervisor.workspaceIds.includes(workspace.workspaceId) &&
    !workspace.reasons.includes('workspace_archiving') && !workspace.reasons.includes('workspace_archived');
}

export function canProbeSupervisor({ enabled, model, workspaceIds }: AiSupervisor, workspace: AiSupervisorWorkspace): boolean {
  const { capabilities, connection, readiness, registrationId, reasons, workspaceId } = workspace;
  const registered = registrationId !== null && (connection === 'online' || connection === 'reconciling');
  return enabled && workspaceIds.includes(workspaceId) && registered &&
    model.missingFields.length === 0 && readiness !== 'verifying' && readiness !== 'needs_configuration' && model.engine !== null &&
    capabilities?.engines.includes(model.engine) === true && capabilities.modelModes.includes(model.mode) &&
    !reasons.includes('workspace_archiving') && !reasons.includes('workspace_archived');
}
