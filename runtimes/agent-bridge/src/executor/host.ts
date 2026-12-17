import type { HostAdapter, HostContext, HostOutcome, HostWork } from '../host-types.js';
import type { RemoteRef } from '../journal.js';
import { BridgeError } from '../safety.js';
import { isTrialStage, ExecutorError } from './types.js';
import { TrialExecution, type ExecutorOptions } from './trial.js';

const fail = (e: unknown): never => { throw e instanceof BridgeError ? e : e instanceof ExecutorError ? new BridgeError('host_rejected') : e; };

/**
 * Decorates a host. For a delegated trial stage it opens the bound local execution first (refusal => nothing runs),
 * hands the host ctx.browser, counts platform browser tool calls, and attaches the trial report to the candidate.
 * Other stages and managed claims pass through untouched.
 */
export function withLocalExecution(inner: HostAdapter, o: ExecutorOptions): HostAdapter {
  return {
    kind: inner.kind, id: inner.id,
    async run(work: HostWork, ctx: HostContext): Promise<HostOutcome> {
      if (!isTrialStage(work.claim.stage) || work.claim.raw.lease?.execution !== 'delegated') return inner.run(work, ctx);
      let exec: TrialExecution;
      try { exec = TrialExecution.open(work.claim, o, work.signal); } catch (e) { return fail(e); }
      const wrapped: HostContext = { ...ctx,
        callTool: (name, args) => { exec.notePlatformTool(name); return ctx.callTool(name, args); },
        browser: { runScript: async script => { try { const r = await exec.runScript(script); ctx.progress(`script batch ${r.batch}: ${r.status}`); return r; } catch (e) { return fail(e); } }, run: async plan => { try { const r = await exec.run(plan); ctx.progress(`batch ${r.batch}: ${r.status}`); return r; } catch (e) { return fail(e); } } } };
      try {
        const out = await inner.run(work, wrapped);
        work.signal.throwIfAborted();
        const trial = await exec.finish().catch(fail);
        ctx.guard(trial);
        if (out.kind !== 'candidate') throw new BridgeError('host_rejected'); // a trial never submits formal evidence
        return { kind: 'candidate', payload: { ...out.payload, trial } };
      } finally { await exec.dispose(); }
    },
    cancel(remote?: RemoteRef) { return inner.cancel(remote); },
  };
}
