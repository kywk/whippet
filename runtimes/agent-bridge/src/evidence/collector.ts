import { createHash } from 'node:crypto';
import type { Claim } from '../bridge-api.js';
import type { HostContext, HostOutcome } from '../host-types.js';
import { BridgeError } from '../safety.js';
import { probeDirectory } from '../probe/directory.js';
import { isAssertion, parsePlan } from '../executor/plan.js';
import { LocalBrowserSession } from '../executor/session.js';
import type { ExecutorOptions } from '../executor/trial.js';
import { ExecutorError, type ExecutionScope, type Plan } from '../executor/types.js';
import { validationTaskFromClaim } from './task.js';
import { closeBrowser, launchBrowser } from '../probe/chromium.js';
import { runPlaywrightBundle } from './playwright-run.js';
import { EvidenceError, type EvidenceDocument, type EvidenceTest, type ReportDocument, type ValidationTask } from './types.js';

const sha = (b: Buffer | string) => 'sha256:' + createHash('sha256').update(b).digest('hex');
const refuse = (e: unknown): never => { throw e instanceof BridgeError ? e : (e instanceof EvidenceError || e instanceof ExecutorError) ? new BridgeError('host_rejected') : e; };

export interface CollectorOptions { executor: ExecutorOptions; playwrightVersion: () => string; workerDir?: string; now?: () => number }
export interface EvidenceCollector { collect(claim: Claim, ctx: HostContext, signal: AbortSignal): Promise<HostOutcome> }

/**
 * The formal-validation collector. The Bridge runs the sealed script itself in a real local Chromium and writes
 * the report and the evidence from what actually happened: the host (model) is not involved, cannot supply a
 * result, and sees no report. Everything is refused before a browser starts when the lease, scope, environment,
 * script digest or Whippet's frozen expectation do not match.
 */
export function createEvidenceCollector(o: CollectorOptions): EvidenceCollector {
  return {
    async collect(claim, ctx, signal) {
      let task: ValidationTask, plan: Plan | undefined;
      try {
        task = validationTaskFromClaim(claim, o.executor.currentEnvironmentHash());
        if (sha(task.script) !== 'sha256:' + task.scriptHash) throw new EvidenceError('script_integrity');
        if (!task.independent || !task.expectedTests.length) throw new EvidenceError('expectation_mismatch');
        if (task.scriptKind === 'plan') {
          if (task.bundleHash !== task.scriptHash) throw new EvidenceError('script_integrity');
          plan = parsePlan(JSON.parse(task.script));
          const planned = plan.steps.filter(isAssertion).map(s => (s as { id: string }).id).sort().join(',');
          const wanted = task.expectedTests.flatMap(t => t.assertions).sort().join(',');
          if (task.expectedTests.length !== 1 || planned !== wanted) throw new EvidenceError('expectation_mismatch');
        } else if (!o.workerDir) throw new EvidenceError('script_unsupported');
      } catch (e) { return refuse(e); }
      const now = o.now ?? Date.now;
      const deadlineAt = Math.min(Date.parse(claim.deadlineAt), now() + task.timeoutMs);
      if (!(deadlineAt > now())) return refuse(new EvidenceError('deadline_exceeded'));
      const scope: ExecutionScope = { ...task.executionScope, stage: 'script_trial', environmentHash: task.environmentHash, deadlineAt, maxDurationMs: claim.limits.maxDurationMs };
      const d = probeDirectory({ mode: scope.directory.mode, rootId: scope.directory.rootId, relativePath: scope.directory.relativePath, access: scope.directory.access }, o.executor.roots, o.executor.isolatedBase);
      if (!d.rootRegistered || d.escaped || !d.readable || (d.writeAttempted && (!d.writable || !d.cleaned)) || (scope.directory.mode === 'existing' && !d.exists)) return refuse(new EvidenceError('directory_invalid'));
      let release: () => void;
      try { release = o.executor.seats.acquire(claim.lease.attemptId); } catch { return refuse(new EvidenceError('seat_busy')); }
      const session = new LocalBrowserSession(o.executor.launcher, scope, signal);
      const startedAt = new Date(now()).toISOString();
      try {
        ctx.progress('validation: running sealed script');
        let tests: EvidenceTest[], browserVersion: string;
        if (plan) {
          const batch = await session.runBatch(plan);
          await session.close();
          const ran = new Map(session.assertions.map(a => [a.id, a.status]));
          const required = task.expectedTests[0]!;
          const assertions = required.assertions.map(id => ({ id, status: (ran.get(id) ?? 'skipped') as 'passed' | 'failed' | 'skipped' }));
          tests = [{ id: required.id, status: batch.status === 'passed' && assertions.every(a => a.status === 'passed') ? 'passed' : 'failed', assertions }];
          if (!session.facts.closed || !session.facts.version) throw new EvidenceError('browser_unavailable');
          browserVersion = session.facts.version;
        } else {
          tests = (await runPlaywrightBundle(task, o.workerDir!, signal, deadlineAt)).tests;
          const probe = await launchBrowser(o.executor.launcher);
          await closeBrowser(probe.browser, probe.facts);
          if (!probe.facts.version || !probe.facts.closed) throw new EvidenceError('browser_unavailable');
          browserVersion = probe.facts.version;
        }
        const testStatus: EvidenceTest['status'] = tests.every(t => t.status === 'passed') ? 'passed' : 'failed';
        const report: ReportDocument = { schema: 1, runId: task.runId, challenge: task.challenge, bundleHash: 'sha256:' + task.bundleHash, scriptHash: 'sha256:' + task.scriptHash, tests };
        const bytes = Buffer.from(JSON.stringify(report));
        ctx.guard(report);
        await ctx.uploadArtifact('report', bytes, 'application/json');
        const evidence: EvidenceDocument = {
          workspaceId: claim.workspaceId, runId: task.runId, instanceId: claim.instanceId, stage: task.executionScope.stage, revision: task.revision,
          bundleHash: report.bundleHash, scriptHash: report.scriptHash, environmentHash: task.environmentHash,
          scopeRevision: scope.scopeRevision, policyRevision: scope.policyRevision, challenge: task.challenge,
          playwright: o.playwrightVersion(), browser: 'chromium', browserVersion, startedAt, endedAt: new Date(now()).toISOString(),
          status: testStatus === 'passed' ? 'passed' : 'failed', tests, artifacts: [{ id: 'report', kind: 'report', sha256: sha(bytes), bytes: bytes.length }],
        };
        ctx.guard(evidence);
        return { kind: 'evidence', payload: evidence as unknown as Record<string, unknown> };
      } catch (e) { return refuse(e); }
      finally { await session.close(); release(); }
    },
  };
}
