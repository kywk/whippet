import type { AiMode, AiPage, AiProvider } from './aiAdminTypes';
import type { SUPERVISOR_CONNECTIONS, SUPERVISOR_ENGINES, SUPERVISOR_MODEL_FIELDS, SUPERVISOR_OPERATIONS, SUPERVISOR_READINESS, SUPERVISOR_REASON_LABELS } from './types';

export type AiSupervisorEngine = typeof SUPERVISOR_ENGINES[number];
export type AiSupervisorReason = keyof typeof SUPERVISOR_REASON_LABELS;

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
  connection: typeof SUPERVISOR_CONNECTIONS[number];
  lastActivityAt: string | null;
  capabilities: { engines: AiSupervisorEngine[]; modelModes: AiMode[] } | null;
  readiness: typeof SUPERVISOR_READINESS[number];
  probeId: string | null;
  verifiedAt: string | null;
  reasons: AiSupervisorReason[];
}

export interface AiSupervisor {
  id: string;
  name: string;
  enabled: boolean;
  revision: number;
  workspaceIds: string[];
  operations: typeof SUPERVISOR_OPERATIONS[number][];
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

export type AiSupervisorAccess = { tokenId: string; token: string; url: string } | { tokenId: string; token?: never; url?: never };

export type AiSupervisorChange =
  | { action: 'configure'; settings: AiSupervisorModelSettings }
  | { action: 'setKey'; apiKey: string }
  | { action: 'revokeKey' }
  | { action: 'retry'; workspaceId: string; requestId: string };

export interface AiSupervisorApi {
  list(after: string | null, signal: AbortSignal): Promise<AiPage<AiSupervisor>>;
  create(input: NewAiSupervisor, signal: AbortSignal): Promise<AiSupervisor>;
  setWorkspaces(supervisor: AiSupervisor, workspaceIds: string[], signal: AbortSignal): Promise<void>;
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
