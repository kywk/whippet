import { spawn } from 'node:child_process';
import { isAbsolute } from 'node:path';
import { BridgeError, object, strictJSON } from './safety.js';
import type { HostAdapter, HostContext, HostOutcome, HostWork } from './host-types.js';
import type { RemoteRef } from './journal.js';

/** Install-time registration. Executable and argument template are fixed; tasks can only fill closed placeholders. */
export interface CliHostConfig {
  id: string; executable: string; args: string[]; cwd?: string;
  /** Names copied from the Bridge environment. Secrets are never passed in argv; values here are the operator's choice. */
  inheritEnv?: string[];
  timeoutMs?: number; maxOutputBytes?: number; killGraceMs?: number;
}
const PLACEHOLDERS: Record<string, (w: HostWork) => string> = {
  '{skill}': w => w.skill, '{attemptId}': w => w.claim.lease.attemptId,
};
/** Validate at install time; a bad template never reaches spawn(). */
export function validateCliConfig(config: CliHostConfig): CliHostConfig {
  if (!/^[a-z0-9][a-z0-9._-]{0,63}$/i.test(config.id) || !isAbsolute(config.executable) || config.executable.includes('\0') ||
    !Array.isArray(config.args) || config.args.some(a => typeof a !== 'string' || a.includes('\0') || [...a.matchAll(/\{[^}]*\}/g)].some(m => !(m[0] in PLACEHOLDERS)))) throw new BridgeError('invalid_input');
  if (config.cwd !== undefined && !isAbsolute(config.cwd)) throw new BridgeError('invalid_input');
  return config;
}

/**
 * CLI adapter. Protocol (JSON lines):
 *   stdin  <- {"type":"task", skill, attemptId, allowedTools, limits, input}  (all structured work goes here)
 *   stdout -> {"type":"tool","id",name,arguments} | {"type":"progress",step} | {"type":"result",kind,payload}
 *   stdin  <- {"type":"tool_result","id",result} | {"type":"tool_error","id",code}
 * No shell, no model output in argv or env, spawn(file, argv) only.
 */
export class CliHost implements HostAdapter {
  readonly kind = 'cli' as const;
  readonly id: string;
  private readonly config: CliHostConfig;
  private pid?: number;
  constructor(config: CliHostConfig) { this.config = validateCliConfig(config); this.id = config.id; }

  async run(work: HostWork, ctx: HostContext): Promise<HostOutcome> {
    const c = this.config, maxBytes = c.maxOutputBytes ?? 8 * 1024 * 1024;
    const argv = c.args.map(a => a.replace(/\{[^}]*\}/g, m => PLACEHOLDERS[m]!(work)));
    const env: Record<string, string> = {};
    for (const name of c.inheritEnv ?? []) if (process.env[name] !== undefined) env[name] = process.env[name]!;
    const child = spawn(c.executable, argv, { shell: false, cwd: c.cwd, env, stdio: ['pipe', 'pipe', 'ignore'], windowsHide: true });
    this.pid = child.pid;
    if (child.pid) ctx.remote({ host: 'cli', pid: child.pid });
    return await new Promise<HostOutcome>((resolve, reject) => {
      let done = false, bytes = 0, buffer = '';
      const finish = (fn: () => void) => { if (done) return; done = true; clearTimeout(timer); work.signal.removeEventListener('abort', onAbort); fn(); };
      const stop = () => { child.stdin.destroy(); child.kill('SIGTERM'); setTimeout(() => child.kill('SIGKILL'), c.killGraceMs ?? 2000).unref(); };
      const fail = (code: ConstructorParameters<typeof BridgeError>[0]) => { stop(); finish(() => reject(new BridgeError(code))); };
      const onAbort = () => { stop(); finish(() => reject(work.signal.reason instanceof BridgeError ? work.signal.reason : new BridgeError('cancelled'))); };
      const timer = setTimeout(() => fail('incomplete_task'), c.timeoutMs ?? work.claim.limits.maxDurationMs);
      if (work.signal.aborted) return onAbort();
      work.signal.addEventListener('abort', onAbort, { once: true });
      const send = (value: unknown) => { if (!done && !child.stdin.destroyed) child.stdin.write(JSON.stringify(value) + '\n'); };
      let chain = Promise.resolve();
      const handle = async (line: string) => {
        let msg: Record<string, any>;
        try { msg = object(strictJSON(line)); } catch { return fail('invalid_response'); }
        if (msg.type === 'progress' && typeof msg.step === 'string') return ctx.progress(msg.step.slice(0, 200));
        if (msg.type === 'tool' && typeof msg.id === 'string' && typeof msg.name === 'string') {
          try { send({ type: 'tool_result', id: msg.id, result: await ctx.callTool(msg.name, object(msg.arguments ?? {})) }); }
          catch (error) {
            if (error instanceof BridgeError && (error.code === 'tool_unavailable' || error.code === 'tool_failed')) return send({ type: 'tool_error', id: msg.id, code: error.code });
            return fail(error instanceof BridgeError ? error.code : 'host_failed'); // budget, unknown_result, lease loss stop the task
          }
          return;
        }
        if (msg.type === 'browser' && typeof msg.id === 'string' && ctx.browser) {
          try { return send({ type: 'browser_result', id: msg.id, result: await ctx.browser.run(msg.plan) }); }
          catch (error) { if (error instanceof BridgeError && error.code === 'host_rejected') return fail('host_rejected'); return send({ type: 'tool_error', id: msg.id, code: error instanceof BridgeError ? error.code : 'tool_unavailable' }); }
        }
        if (msg.type === 'result' && (msg.kind === 'candidate' || msg.kind === 'evidence')) {
          try { ctx.guard(msg.payload); } catch { return fail('sensitive_data'); }
          const payload = object(msg.payload); stop(); return finish(() => resolve({ kind: msg.kind, payload }));
        }
        fail('invalid_response');
      };
      child.stdout.on('data', (chunk: Buffer) => {
        bytes += chunk.length; if (bytes > maxBytes) return fail('invalid_response');
        buffer += chunk.toString('utf8');
        let i: number;
        while ((i = buffer.indexOf('\n')) >= 0) { const line = buffer.slice(0, i); buffer = buffer.slice(i + 1); if (line.trim()) chain = chain.then(() => handle(line)); }
        if (buffer.length > 4 * 1024 * 1024) fail('invalid_response');
      });
      child.on('error', () => fail('host_failed'));
      child.on('close', () => { chain.then(() => finish(() => reject(new BridgeError('host_failed')))); });
      child.stdin.on('error', () => undefined);
      send({ type: 'task', skill: work.skill, attemptId: work.claim.lease.attemptId, allowedTools: work.claim.allowedTools, limits: work.claim.limits, auxiliary: work.auxiliary, input: work.claim.input });
    });
  }
  /** Only a pid this process spawned is signalled; a pid recorded by a previous process is never killed (pid reuse). */
  async cancel(remote?: RemoteRef): Promise<void> {
    if (this.pid && remote?.pid === this.pid) { try { process.kill(this.pid, 'SIGTERM'); } catch { /* already gone */ } }
  }
}
