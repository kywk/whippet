export interface AiPage<T> { items: T[]; nextAfter: string | null }
import type { AiSupervisorConnection, AiSupervisorEngine, AiSupervisorReason } from './aiSupervisorTypes';
import type { AgentRuntimeSkill, RunStatus, TEAM_RUN_KINDS } from './types';

export type TeamRunKind = typeof TEAM_RUN_KINDS[number];
export type TeamAccess = { tokenId: string; token: string; url: string } | { tokenId: string; token?: never; url?: never };

interface TeamResource {
  id: string;
  accessTokenId: string | null;
  connection: AiSupervisorConnection;
  lastActivityAt: string | null;
  capacity: { total: number | null; occupied: number; available: number | null };
}

export interface TeamNode extends TeamResource {
  workspaceIds: string[] | null;
  control: 'enabled' | 'paused' | 'draining' | 'removed';
  operations: ('supervisor_probe' | 'launch' | 'stop')[];
}

export interface TeamWorker extends TeamResource {
  workspaceId: string;
  name: string;
  supervisorId: string | null;
  assignmentVersion: number;
  accepting: boolean;
  origin: { kind: 'managed'; nodeId: string; launchId: string; createdBySupervisorId: string } | { kind: 'external' };
  process: { state: 'starting' | 'ready' | 'stopping' | 'failed' | 'stopped'; reason: AiSupervisorReason | null; reclaimed: boolean } | null;
  capabilities: { engine: AiSupervisorEngine; runKinds: TeamRunKind[]; skillIds: AgentRuntimeSkill[] } | null;
  reasons: AiSupervisorReason[];
  allowedActions: ('assign' | 'set_accepting' | 'cancel' | 'stop')[];
}

export interface TeamRouting {
  workspaceId: string;
  revision: number;
  runKinds: TeamRunKind[];
}

export interface TeamAttempt {
  supervisorId: string;
  workerId: string;
  workspaceId: string;
  assignmentVersion: number;
  attemptId: string;
  nodeId: string | null;
  leaseId: string | null;
}

export interface RunTeam {
  mode: 'managed' | 'external';
  dispatchId: string | null;
  offerExpiresAt: string | null;
  attempt: TeamAttempt | null;
  reclaimed: boolean | null;
  cancellation: { requestId: string; state: 'requested' | 'resolved'; requestedAt: string; resolvedAt: string | null } | null;
  reason: AiSupervisorReason | null;
}

export interface TeamRunResult { runId: string; status: RunStatus; team: RunTeam }
export interface TeamCancelRequest { runId: string; attemptId: string; requestId: string }

export interface NewTeamNode { nodeId: string; workspaceIds: string[]; requestId: string }
export interface NewTeamWorker { name: string; workspaceId: string; requestId: string }

export interface AiTeamApi {
  listNodes(after: string | null, signal: AbortSignal, workspaceId?: string): Promise<AiPage<TeamNode>>;
  listWorkers(after: string | null, signal: AbortSignal, workspaceId?: string): Promise<AiPage<TeamWorker>>;
  createNode(input: NewTeamNode, signal: AbortSignal): Promise<{ node: TeamNode; access?: TeamAccess }>;
  createWorker(input: NewTeamWorker, signal: AbortSignal): Promise<{ worker: TeamWorker; access?: TeamAccess }>;
  issueAccess(kind: 'node' | 'worker', id: string, input: { requestId: string; expectedTokenId: string | null }, signal: AbortSignal): Promise<TeamAccess>;
  assignWorker(worker: TeamWorker, supervisorId: string, signal: AbortSignal): Promise<TeamWorker>;
  setAccepting(worker: TeamWorker, accepting: boolean, signal: AbortSignal): Promise<TeamWorker>;
  cancelAttempt(worker: TeamWorker, input: TeamCancelRequest, signal: AbortSignal): Promise<TeamRunResult>;
  stopWorker(worker: TeamWorker, requestId: string, signal: AbortSignal): Promise<TeamWorker>;
  getRouting(workspaceId: string, signal: AbortSignal): Promise<TeamRouting>;
  setRouting(workspaceId: string, input: { revision: number; runKinds: TeamRunKind[] }, signal: AbortSignal): Promise<TeamRouting>;
}
