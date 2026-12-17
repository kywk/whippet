import { BridgeError, uuid } from './safety.js';
import { PrivateState } from './state.js';
import type { Lease } from './bridge-api.js';

export type AttemptPhase = 'claimed' | 'running' | 'submitting' | 'submitted' | 'released' | 'stopped';
export interface RemoteRef { host: 'a2a' | 'cli' | 'mcp'; taskId?: string; contextId?: string; pid?: number }
export interface AttemptRecord {
  lease: Lease; runId: string; skillId: string; host: string; phase: AttemptPhase; deadlineAt: string;
  remote?: RemoteRef;
  submit?: { submitId: string; kind: 'candidate' | 'evidence'; payload: Record<string, unknown> };
  receipt?: { receiptId: string; state: string };
}
export interface BridgeJournalData { schemaVersion: 2; pendingClaim?: string; attempts: Record<string, AttemptRecord> }
const PHASES = ['claimed', 'running', 'submitting', 'submitted', 'released', 'stopped'];

/**
 * Private durable journal. Every state change is fsynced BEFORE the matching request goes out:
 * claim requestId, attempt + lease, remote task ref, and the exact undelivered submit body.
 * Restart only reconciles and resends the identical submit; it never reruns host work.
 */
export class BridgeJournal {
  private readonly file: PrivateState;
  data: BridgeJournalData = { schemaVersion: 2, attempts: {} };
  constructor(path: string) { this.file = new PrivateState(path); }
  open() {
    this.file.lock();
    try {
      const v = this.file.readAny();
      if (v) {
        if (v.schemaVersion !== 2 || typeof v.attempts !== 'object' || v.attempts === null || Array.isArray(v.attempts) ||
          (v.pendingClaim !== undefined && !uuid(v.pendingClaim))) throw new BridgeError('journal_unavailable');
        for (const [id, a] of Object.entries<any>(v.attempts)) {
          if (!a || a.lease?.attemptId !== id || !PHASES.includes(a.phase) || (a.phase === 'submitting' && !(a.submit && typeof a.submit.submitId === 'string'))) throw new BridgeError('journal_unavailable');
        }
        this.data = v as BridgeJournalData;
      }
    } catch (error) { this.file.unlock(); throw error instanceof BridgeError && error.code === 'journal_unavailable' ? error : new BridgeError('journal_unavailable'); }
  }
  close() { try { this.file.unlock(); } catch { /* lock already gone */ } }
  private save() { this.file.writeAny(this.data); }

  /** Reuse an unresolved requestId after restart: the server answers a replay with the original lease. */
  beginClaim(newRequestId: string): string {
    if (!this.data.pendingClaim) { this.data.pendingClaim = newRequestId; this.save(); }
    return this.data.pendingClaim;
  }
  clearClaim() { delete this.data.pendingClaim; this.save(); }
  recordClaim(record: AttemptRecord) {
    this.data.attempts[record.lease.attemptId] = record; delete this.data.pendingClaim; this.save();
  }
  update(attemptId: string, change: Partial<AttemptRecord>) {
    const a = this.data.attempts[attemptId]; if (!a) throw new BridgeError('journal_unavailable');
    Object.assign(a, change); this.save();
  }
  /** Persist the exact submit body, then (and only then) the caller may send it. Never overwritten once set. */
  prepareSubmit(attemptId: string, submit: NonNullable<AttemptRecord['submit']>) {
    const a = this.data.attempts[attemptId]; if (!a) throw new BridgeError('journal_unavailable');
    if (a.submit) return a.submit;
    a.submit = submit; a.phase = 'submitting'; this.save(); return submit;
  }
  open_attempts(): AttemptRecord[] { return Object.values(this.data.attempts).filter(a => !['submitted', 'released', 'stopped'].includes(a.phase)); }
  /** Drop finished attempts beyond a small history to bound file size. */
  prune(keep = 50) {
    const done = Object.values(this.data.attempts).filter(a => ['submitted', 'released', 'stopped'].includes(a.phase));
    for (const a of done.slice(0, Math.max(0, done.length - keep))) delete this.data.attempts[a.lease.attemptId];
    this.save();
  }
}
