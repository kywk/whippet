import { randomUUID } from 'node:crypto';
import { setTimeout as delay } from 'node:timers/promises';
import { BridgeAPI, FORBIDDEN_ENVELOPE_KEYS, type Claim, type Lease } from './bridge-api.js';
import { CredentialStore } from './credentials.js';
import { BridgeJournal, type AttemptRecord } from './journal.js';
import { BridgeError, secretGuard } from './safety.js';
import { auxiliaryFor, routeSkill, type SkillRoutes } from './skills.js';
import type { HostAdapter, HostContext, HostOutcome } from './host-types.js';
import { bridgeEnvironmentHash, type EnvironmentInfo } from './environment.js';

export interface DaemonOptions {
  api: BridgeAPI; journal: BridgeJournal; routes: SkillRoutes; hosts: HostAdapter[];
  instanceId: string; version: string; env: EnvironmentInfo;
  store?: CredentialStore; stored?: Parameters<CredentialStore['write']>[0];
  secrets?: string[];
  /** AA-09 login components: agent_tool login runs here, never via the model-visible tool channel. */
  login?: { tool: { login(lease: Lease, accountId: string, origin: string, signal?: AbortSignal): Promise<{ ok: boolean; accountId: string; origin: string; reason?: string }> }; closeAttempt(attemptId: string): Promise<void> };
  /** Operator log: fixed event names and codes only; never task content, tokens or model output. */
  log?: (event: Record<string, unknown>) => void;
  heartbeatMs?: number; rotateMs?: number; idleMs?: number; backoffMs?: number; maxBackoffMs?: number;
  sleep?: (ms: number, signal?: AbortSignal) => Promise<void>;
  /** Registration for src/probe: answers check-in probe challenges. */
  probe?: (probes: unknown[], environmentHash: string, signal?: AbortSignal) => Promise<unknown>;
  /** Registration for src/evidence: the Bridge's own collector for the formal validate stage (never a host). */
  evidence?: { collect(claim: Claim, ctx: HostContext, signal: AbortSignal): Promise<HostOutcome> };
}
export interface AttemptSummary { attemptId: string; outcome: 'submitted' | 'stopped' | 'rejected'; code?: string }

/**
 * Resident Bridge: outbound HTTPS only, one attempt at a time (existing single-task safety stays).
 * Order of durability: journal first, then network.
 */
export class BridgeDaemon {
  private readonly hostMap = new Map<string, HostAdapter>();
  private guard: (v: unknown) => void;
  private lastRotate = 0;
  private stored?: DaemonOptions['stored'];
  constructor(private readonly o: DaemonOptions) {
    for (const h of o.hosts) this.hostMap.set(`${h.kind}:${h.id}`, h);
    this.guard = secretGuard(o.secrets ?? []);
    this.stored = o.stored;
    this.lastRotate = o.stored?.rotatedAt ? Date.parse(o.stored.rotatedAt) : Date.now();
  }
  private sleep(ms: number, signal?: AbortSignal) { return (this.o.sleep ?? ((m, s) => delay(m, undefined, { signal: s }).then(() => undefined)))(ms, signal); }

  capabilities() {
    const skills = Object.keys(this.o.routes);
    return { skills, hosts: Object.values(this.o.routes).map(r => `${r!.host}:${r!.target}`) };
  }
  checkInBody(active: string[]) {
    const cap = this.capabilities();
    return { instanceId: this.o.instanceId, version: this.o.version, skills: cap.skills,
      environmentHash: bridgeEnvironmentHash(this.o.version, this.o.env, cap.hosts),
      playwright: this.o.env.playwright, browsers: [...new Set(this.o.env.browsers.map(b => b.name))], capacity: 1, activeAttempts: active };
  }

  /** Restart: resend identical undelivered submits, then reconcile everything else. Host work is never rerun. */
  async reconcileOnStart(signal?: AbortSignal): Promise<AttemptSummary[]> {
    const out: AttemptSummary[] = [];
    const open = this.o.journal.open_attempts();
    for (const a of open.filter(x => x.phase === 'submitting')) {
      try { await this.sendSubmit(a, signal); out.push({ attemptId: a.lease.attemptId, outcome: 'submitted' }); }
      catch (error) { if (!(error instanceof BridgeError) || !['lease_stale', 'idempotency_conflict'].includes(error.code)) throw error; /* fall through to reconcile */ }
    }
    const rest = this.o.journal.open_attempts();
    if (!rest.length) return out;
    const answers = await this.o.api.reconcile(rest.map(a => ({ lease: a.lease, ...(a.submit ? { submitId: a.submit.submitId } : {}) })), signal);
    for (const a of rest) {
      const answer = answers.find(x => x.attemptId === a.lease.attemptId);
      if (answer?.receipt) { this.o.journal.update(a.lease.attemptId, { phase: 'submitted', receipt: answer.receipt }); out.push({ attemptId: a.lease.attemptId, outcome: 'submitted' }); continue; }
      await this.stopAttempt(a, 'interrupted', signal);
      out.push({ attemptId: a.lease.attemptId, outcome: 'stopped', code: 'interrupted_task' });
    }
    return out;
  }
  private async stopAttempt(a: AttemptRecord, result: string, signal?: AbortSignal) {
    const host = this.hostMap.get(`${a.host}`);
    let cleanup: 'clean' | 'unknown' = 'clean';
    try { await host?.cancel(a.remote); } catch { cleanup = 'unknown'; }
    this.o.journal.update(a.lease.attemptId, { phase: 'stopped' });
    await this.o.api.release(a.lease, { stopped: true, cleanup }, signal).catch(() => undefined); // revoked identities may refuse; admin reconciles
  }
  private async sendSubmit(a: AttemptRecord, signal?: AbortSignal) {
    const s = a.submit!;
    const receipt = await this.o.api.submit(a.lease, s.submitId, s.kind, s.payload, signal);
    this.o.journal.update(a.lease.attemptId, { phase: 'submitted', receipt: { receiptId: receipt.receiptId, state: receipt.state } });
  }

  async rotate(signal?: AbortSignal) {
    if (this.o.journal.open_attempts().length) return; // never swap identity under a live lease
    const { credential, generation } = await this.o.api.rotate(signal);
    // The old generation is already dead server-side: persist first. If this write fails the operator must re-pair.
    if (this.o.store && this.stored) {
      this.stored = { ...this.stored, credential, generation: generation || this.stored.generation + 1, rotatedAt: new Date().toISOString() };
      this.o.store.write(this.stored);
    }
    this.o.api.setCredential(credential);
    this.lastRotate = Date.now();
  }

  /** One scheduling step. Returns the attempt summary when work was done. */
  async tick(signal?: AbortSignal): Promise<AttemptSummary | { idle: true; retryAfterMs: number }> {
    const info = await this.o.api.checkIn(this.checkInBody(this.o.journal.open_attempts().map(a => a.lease.attemptId)), signal);
    await this.o.probe?.(info.probes, this.checkInBody([]).environmentHash, signal);
    if (this.o.rotateMs && Date.now() - this.lastRotate >= this.o.rotateMs) await this.rotate(signal);
    const requestId = this.o.journal.beginClaim(randomUUID());
    const claim = await this.o.api.claim(requestId, 1, signal);
    if ('retryAfterSeconds' in claim) { this.o.journal.clearClaim(); return { idle: true, retryAfterMs: claim.retryAfterSeconds * 1000 }; }
    this.o.log?.({ event: 'claimed', attemptId: claim.lease.attemptId, skill: claim.skillId, role: claim.role });
    return this.runAttempt(claim, info.heartbeatSeconds, signal);
  }

  async runAttempt(claim: Claim, heartbeatSeconds: number, outer?: AbortSignal): Promise<AttemptSummary> {
    const { lease } = claim, id = lease.attemptId, journal = this.o.journal, api = this.o.api;
    let route;
    const formal = (claim.stage === 'validate' || claim.stage === 'release_run') && !!this.o.evidence; // formal validation is collected by the Bridge itself, not routed to a host
    try {
      if (claim.instanceId !== this.o.instanceId) throw new BridgeError('host_rejected');
      route = formal ? undefined : routeSkill(this.o.routes, claim.role, claim.skillId);
    } catch (error) {
      const code = error instanceof BridgeError ? error.code : 'host_rejected';
      journal.recordClaim({ lease, runId: claim.runId, skillId: claim.skillId, host: 'none', phase: 'claimed', deadlineAt: claim.deadlineAt });
      await this.stopAttempt(journal.data.attempts[id]!, 'rejected', outer);
      return { attemptId: id, outcome: 'rejected', code };
    }
    const host = !route ? undefined : route.host === 'mcp' ? undefined : this.hostMap.get(`${route.host}:${route.target}`);
    const hostKey = route ? `${route.host}:${route.target}` : 'evidence:collector';
    journal.recordClaim({ lease, runId: claim.runId, skillId: claim.skillId, host: hostKey, phase: 'claimed', deadlineAt: claim.deadlineAt });
    const record = () => journal.data.attempts[id]!;
    const deadline = Date.parse(claim.deadlineAt), expires = Date.parse(claim.expiresAt);
    if (!host && !formal || expires <= Date.now() || expires > deadline || deadline <= Date.now()) {
      await this.stopAttempt(record(), 'rejected', outer);
      return { attemptId: id, outcome: 'rejected', code: host || formal ? 'lease_lost' : 'host_rejected' };
    }
    journal.update(id, { phase: 'running' });
    const controller = new AbortController();
    const signal = outer ? AbortSignal.any([controller.signal, outer]) : controller.signal;
    const budgetTimer = setTimeout(() => controller.abort(new BridgeError('lease_lost')), Math.min(claim.limits.maxDurationMs, deadline - Date.now()));
    const intervalMs = this.o.heartbeatMs ?? Math.min(heartbeatSeconds, 30) * 1000;
    let completed: string[] = [], inflight: Promise<void> | undefined;
    const beat = async () => {
      const r = await api.heartbeat(lease, { completedSteps: completed, remoteTaskId: record().remote?.taskId }, signal);
      const exp = Date.parse(r.expiresAt);
      if (exp <= Date.now() || exp > deadline) throw new BridgeError('lease_lost');
      if (r.cancelRequested) throw new BridgeError('cancelled');
    };
    const timer = setInterval(() => { if (inflight || signal.aborted) return; inflight = beat().catch(e => controller.abort(e)).finally(() => { inflight = undefined; }); }, intervalMs);
    let calls = 0;
    const ctx: HostContext = {
      guard: this.guard,
      progress: step => { completed = [...completed.slice(-49), step]; },
      remote: ref => journal.update(id, { remote: ref }),
      uploadArtifact: (artifactId, bytes, mime) => api.uploadArtifact(lease, artifactId, bytes, mime, signal),
      callTool: async (name, args) => {
        signal.throwIfAborted();
        if (typeof name !== 'string' || !claim.allowedTools.includes(name)) throw new BridgeError('tool_unavailable');
        if (++calls > claim.limits.maxToolCalls) throw new BridgeError('incomplete_task');
        this.guard(args);
        if (name === 'browser_login_account' && this.o.login) {
          // The credential is used inside this process by the registered login tool; the host only gets the outcome.
          const keys = Object.keys(args);
          if (keys.length !== 2 || typeof args.accountId !== 'string' || typeof args.targetOrigin !== 'string') throw new BridgeError('tool_unavailable');
          try { return await this.o.login.tool.login(lease, args.accountId, args.targetOrigin, signal); }
          catch (error) { return { ok: false, reason: String((error as { code?: unknown })?.code ?? 'login_failed') }; }
        }
        const callId = randomUUID();
        try {
          // A lost response is resent with the SAME callId: the server replays the receipt, the side effect runs once.
          for (let tries = 1; ; tries++) {
            try { const r = await api.tool(lease, callId, name, args, signal); this.guard(r.result); return r.result; }
            catch (error) { if (!(error instanceof BridgeError && error.code === 'bridge_unavailable') || tries >= 3) throw error; await this.sleep(200 * tries, signal); }
          }
        }
        catch (error) {
          if (error instanceof BridgeError && ['tool_failed', 'tool_unavailable'].includes(error.code)) throw error; // the tool itself failed; the host may continue
          controller.abort(error); throw error;
        } // unknown_result / lease loss stop the attempt; never a new callId
      },
    };
    try {
      await beat();
      const outcome = formal ? await this.o.evidence!.collect(claim, ctx, signal) : await host!.run({ claim, skill: route!.skill, auxiliary: auxiliaryFor(route!.skill), signal }, ctx);
      signal.throwIfAborted();
      clearInterval(timer); // no heartbeat may race the submit: once it commits the lease is no longer live
      if (inflight) await inflight;
      signal.throwIfAborted();
      journal.prepareSubmit(id, { submitId: randomUUID(), kind: outcome.kind, payload: outcome.payload });
      // Failure here leaves phase "submitting": the identical body is resent after reconnect/restart.
      await this.sendSubmit(record(), signal);
      await api.release(lease, { stopped: true, cleanup: 'clean' }).catch(() => undefined);
      journal.update(id, { phase: 'submitted' });
      this.o.log?.({ event: 'attempt_submitted', attemptId: id });
      return { attemptId: id, outcome: 'submitted' };
    } catch (error) {
      const reason = signal.aborted && signal.reason instanceof BridgeError ? signal.reason : error;
      const code = reason instanceof BridgeError ? reason.code : 'host_failed';
      this.o.log?.({ event: 'attempt_stopped', attemptId: id, code, phase: record().phase });
      if (record().phase === 'submitting') throw reason; // keep for identical resend; do not rerun work
      await this.stopAttempt(record(), code === 'cancelled' || code === 'cancel_requested' ? 'cancelled' : 'failed');
      return { attemptId: id, outcome: 'stopped', code };
    } finally {
      clearInterval(timer); clearTimeout(budgetTimer); controller.abort();
      await this.o.login?.closeAttempt(id).catch(() => undefined); // lease ended / cancelled / revoked: drop held sessions and channels if (inflight) await inflight.catch(() => undefined);
    }
  }

  /** Resident loop with reconnect backoff. 401/403 stops: the identity is revoked or rotated away and needs re-pairing. */
  async run(signal: AbortSignal) {
    await this.reconcileOnStart(signal);
    let backoff = this.o.backoffMs ?? 1000;
    while (!signal.aborted) {
      try {
        const r = await this.tick(signal);
        backoff = this.o.backoffMs ?? 1000;
        if ('idle' in r) await this.sleep(Math.min(r.retryAfterMs, this.o.idleMs ?? 300000), signal);
      } catch (error) {
        if (signal.aborted) break;
        this.o.log?.({ event: 'loop_error', code: error instanceof BridgeError ? error.code : 'unexpected' });
        if (error instanceof BridgeError && error.code === 'mcp_unauthorized') throw error;
        if (error instanceof BridgeError && ['bridge_unavailable', 'rate_limited', 'busy', 'unknown_result'].includes(error.code)) {
          await this.sleep(backoff, signal).catch(() => undefined);
          backoff = Math.min(backoff * 2, this.o.maxBackoffMs ?? 60000);
          // after an outage, resend pending submits and reconcile before taking new work
          try { await this.reconcileOnStart(signal); } catch { /* next loop retries */ }
          continue;
        }
        throw error;
      }
    }
  }
}
export { FORBIDDEN_ENVELOPE_KEYS };
