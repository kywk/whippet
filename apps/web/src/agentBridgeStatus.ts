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
  available: { label: '可接單', tone: 'ok', hint: '已連線且有空席位，會領取符合指派的新工作。' },
  connected: { label: '已連線', tone: 'ok', hint: '心跳正常，但席位已滿，暫不領取新工作。' },
  waiting: { label: '等待配對', tone: 'neutral', hint: '尚未用一次性碼完成配對，或配對後尚未回報心跳。' },
  reconciling: { label: '對帳中', tone: 'warm', hint: '有工作斷線或結果未知，正在核對原租約；不會自動改派。' },
  offline: { label: '離線／逾期', tone: 'bad', hint: '超過數個心跳未回報；席位已隔離，進行中的工作會轉為對帳。' },
  revoked: { label: '已撤銷', tone: 'neutral', hint: '已停止領件、續租與取密，需重新配對才能再接單。' },
};

export const phaseText: Record<AgentWorkPhase, string> = {
  leased: '已領取', running: '執行中', cancelling: '取消中', reconciling: '對帳中', collecting: '收件中', closed: '已結束',
};

/** 手動重派條件的文字：只在舊嘗試終止並回收後才可由使用者另派；Web 不提供自動重跑。 */
export function redispatchText(phase: AgentWorkPhase, reclaimed: boolean): string {
  if (phase === 'closed' && reclaimed) return '舊嘗試已終止並回收，可由使用者在工作區手動另派。';
  if (reclaimed) return '已回收，可由使用者在工作區手動另派。';
  return '尚不可重派：須先取消或確認舊嘗試終止並回收，之後才能手動另派。';
}
