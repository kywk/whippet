// 配對與接單監看（AA-07）。依 contracts/agent-access-v1.md §1、§2；instances 清單為待 AA-05 對齊的假設契約。
import type { AgentRole } from './agentTypes';

export interface AgentPairingRequest { roles: AgentRole[]; workspaceIds: string[] }
/** 一次性碼只在簽發回應出現；Web 不持久化，重新整理即消失。 */
export interface AgentPairing { code: string; expiresAt: string; installCommand: string; installSteps: string[]; installStepCodes?: string[] }

export type AgentWorkPhase = 'leased' | 'running' | 'cancelling' | 'reconciling' | 'collecting' | 'closed';
export interface AgentInstanceWork {
  attemptId: string;
  runId?: string;
  workspaceId?: string;
  stage?: string;
  phase: AgentWorkPhase;
  leaseExpiresAt?: string;
  /** 舊嘗試已確認終止並完成回收；此後才允許由使用者手動另派。 */
  reclaimed: boolean;
}
export type AgentInstanceState = 'pending' | 'connected' | 'revoked';
export interface AgentInstance {
  id: string;
  name?: string;
  nameCode?: string;
  state: AgentInstanceState;
  version?: string;
  skills: string[];
  playwright?: string;
  browsers: string[];
  capacity: number;
  activeAttempts: number;
  generation?: number;
  heartbeatSeconds?: number;
  pairedAt?: string;
  lastSeenAt?: string;
  revokedAt?: string;
  work: AgentInstanceWork[];
}

/** 對使用者呈現的單一狀態：已連線、可接單、等待、對帳中、離線／逾期、已撤銷。 */
export type AgentInstanceStatus = 'available' | 'connected' | 'waiting' | 'reconciling' | 'offline' | 'revoked';
