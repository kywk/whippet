import type { Claim } from '../bridge-api.js';
import { probeDirectory } from '../probe/directory.js';
import { loadChromium, type Launcher } from '../probe/chromium.js';
import { baselineDigest, checkRepairComplete, checkRepairPlan, parsePlan } from './plan.js';
import { scopeFromClaim } from './scope.js';
import { SeatPool } from './seat.js';
import { LocalBrowserSession } from './session.js';
import { ExecutorError, type BatchReport, type ExecutionScope, type TrialReport } from './types.js';

export interface ExecutorOptions {
  roots: Readonly<Record<string, string>>; launcher: Launcher | undefined; seats: SeatPool;
  currentEnvironmentHash: () => string; isolatedBase?: string; now?: () => number;
}
export function createExecutorOptions(roots: Record<string, string>, workerDir: string, environmentHash: () => string, seats = new SeatPool(1)): ExecutorOptions {
  return { roots, launcher: loadChromium(workerDir)?.launcher, seats, currentEnvironmentHash: environmentHash };
}

/** The per-attempt handle a host receives as ctx.browser. */
export interface LocalBrowser { run(plan: unknown): Promise<BatchReport> }

/**
 * One delegated trial attempt. Binding checks (stage, scope revision, environment, directory, seat, time)
 * all happen in open(); a failure leaves no browser and no seat behind.
 */
export class TrialExecution implements LocalBrowser {
  private platformCalls = 0; private steps: TrialReport['steps'] = [];
  private readonly startedAt = new Date().toISOString();
  private lastStatus: TrialReport['status'] = 'passed'; private lastReason?: string;
  private constructor(readonly scope: ExecutionScope, private readonly session: LocalBrowserSession, private readonly release: () => void) {}

  static open(claim: Claim, o: ExecutorOptions, signal: AbortSignal): TrialExecution {
    const scope = scopeFromClaim(claim, o.currentEnvironmentHash(), o.now?.());
    const d = probeDirectory({ mode: scope.directory.mode, rootId: scope.directory.rootId, relativePath: scope.directory.relativePath, access: scope.directory.access }, o.roots, o.isolatedBase);
    if (!d.rootRegistered || d.escaped || !d.readable || (d.writeAttempted && (!d.writable || !d.cleaned)) || (scope.directory.mode === 'existing' && !d.exists)) throw new ExecutorError('directory_invalid');
    const release = o.seats.acquire(claim.lease.attemptId);
    return new TrialExecution(scope, new LocalBrowserSession(o.launcher, scope, signal), release);
  }
  /** Called by the host wrapper for every platform tool call the host makes while this attempt runs. */
  notePlatformTool(name: string) { if (name.startsWith('browser_')) this.platformCalls++; }

  async run(raw: unknown): Promise<BatchReport> {
    const plan = parsePlan(raw);
    if (this.scope.stage === 'repair') checkRepairPlan(plan, this.scope.baseline);
    const report = await this.session.runBatch(plan);
    this.steps.push(...report.steps);
    if (report.status !== 'passed') { this.lastStatus = report.status; this.lastReason = report.reason; }
    return report;
  }
  /** Final report. Throws when a repair dropped a baseline assertion. Always closes the browser and frees the seat. */
  async finish(): Promise<TrialReport> {
    try {
      let repair: TrialReport['repair'];
      let status = this.lastStatus, reason = this.lastReason;
      if (this.session.batches === 0) { status = 'aborted'; reason = 'no_actions'; }
      if (this.scope.stage === 'repair') {
        checkRepairComplete(this.scope.baseline, this.session.assertions);
        repair = { baselineDigest: baselineDigest(this.scope.baseline!), before: this.scope.baseline!.length, after: this.session.assertions.length, lowered: false };
      }
      await this.session.close();
      const s = this.session;
      return { schema: 1, trial: true, publishable: false, stage: this.scope.stage, environmentHash: this.scope.environmentHash, scopeRevision: this.scope.scopeRevision, policyRevision: this.scope.policyRevision,
        status, ...(reason ? { reason } : {}), counters: { localActions: s.actions, planBatches: s.batches, platformBrowserToolCalls: this.platformCalls, blockedRequests: s.blocked },
        steps: this.steps, assertions: s.assertions, ...(repair ? { repair } : {}), browser: { name: 'chromium', version: s.facts.version, closed: s.facts.closed }, startedAt: this.startedAt, endedAt: new Date().toISOString() };
    } finally { await this.dispose(); }
  }
  /** Cancel / failure path: close the browser, free the seat. Safe to call repeatedly. */
  async dispose() { await this.session.close(); this.release(); }
}
