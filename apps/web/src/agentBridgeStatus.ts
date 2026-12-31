import { t } from './i18n';
import type { AgentInstance, AgentInstanceStatus, AgentWorkPhase } from './agentBridgeTypes';

/** 契約預設：心跳 30 秒、租約 90 秒；超過三個心跳未見即視為離線／逾期。 */
export const DEFAULT_HEARTBEAT_SECONDS = 30;
const STALE_BEATS = 3;

export function isStale(instance: AgentInstance, now = Date.now()): boolean {
  if (!instance.lastSeenAt) return true;
  const seen = Date.parse(instance.lastSeenAt);
  if (Number.isNaN(seen)) return true;
  return now - seen > (instance.heartbeatSeconds ?? DEFAULT_HEARTBEAT_SECONDS) * STALE_BEATS * 1000;
}

export function instanceStatus(instance: AgentInstance, now = Date.now()): AgentInstanceStatus {
  if (instance.state === 'revoked') return 'revoked';
  if (instance.state === 'pending') return 'waiting';
  // 離線優先於其他：已逾期個體上的工作一律視為待對帳，但狀態仍標離線讓使用者辨識斷線。
  if (isStale(instance, now)) return 'offline';
  if (instance.work.some((w) => w.phase === 'reconciling')) return 'reconciling';
  if (instance.activeAttempts < instance.capacity) return 'available';
  return 'connected';
}

export const statusText: Record<AgentInstanceStatus, { label: string; tone: 'ok' | 'warm' | 'neutral' | 'bad'; hint: string }> = {
  available: { get label() { return t('agents.readyForWork'); }, tone: 'ok', get hint() { return t('agents.connectedWithFreeSlotsItClaims'); } },
  connected: { get label() { return t('agents.connected'); }, tone: 'ok', get hint() { return t('agents.theHeartbeatIsNormalButAll'); } },
  waiting: { get label() { return t('agents.waitingToPair'); }, tone: 'neutral', get hint() { return t('agents.notPairedWithAOneTime'); } },
  reconciling: { get label() { return t('agents.reconciling'); }, tone: 'warm', get hint() { return t('agents.someWorkLostItsConnectionOr'); } },
  offline: { get label() { return t('agents.offlineOverdue'); }, tone: 'bad', get hint() { return t('agents.severalHeartbeatsWereMissedItsSlots'); } },
  revoked: { get label() { return t('agents.revoked3'); }, tone: 'neutral', get hint() { return t('agents.itNoLongerClaimsWorkRenews'); } },
};

export const phaseText: Record<AgentWorkPhase, string> = {
  get leased() { return t('agents.claimed'); }, get running() { return t('common.running'); }, get cancelling() { return t('common.canceling'); }, get reconciling() { return t('agents.reconciling'); }, get collecting() { return t('agents.receiving'); }, get closed() { return t('agents.ended'); },
};

/** 手動重派條件的文字：只在舊嘗試終止並回收後才可由使用者另派；Web 不提供自動重跑。 */
export function redispatchText(phase: AgentWorkPhase, reclaimed: boolean): string {
  if (phase === 'closed' && reclaimed) return t('agents.theOldAttemptHasStoppedAnd');
  if (reclaimed) return t('agents.recoveredYouCanReassignItManually');
  return t('agents.cannotBeReassignedYetCancelThe');
}
