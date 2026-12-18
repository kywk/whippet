import { createHash } from 'node:crypto';
import { readPrivate } from './state.js';
import { BridgeError, boundedJSON, canonical, object } from './safety.js';
import { bridgeBase } from './bridge-api.js';
import type { HostAdapter, HostContext, HostOutcome, HostWork } from './host-types.js';
import type { RemoteRef } from './journal.js';
import { setTimeout as delay } from 'node:timers/promises';

/** Approved on the host side at install time. Tasks cannot name a card, path or credential. */
export interface A2AHostConfig {
  id: string; baseURL: string; cardPath?: string;
  /** Pin of the approved Agent Card (sha256: + canonical JSON). Mismatch => the host is refused. */
  cardSha256: string;
  credentialFile?: string; pollMs?: number; maxArtifactBytes?: number; fetcher?: typeof fetch;
}
const TERMINAL = new Set(['completed', 'failed', 'canceled', 'rejected']);
const BLOCKED = new Set(['input-required', 'auth-required']);

export class A2AHost implements HostAdapter {
  readonly kind = 'a2a' as const;
  readonly id: string;
  private readonly base: string;
  private readonly fetcher: typeof fetch;
  private rpcURL?: string;
  constructor(private readonly config: A2AHostConfig) {
    if (!/^[a-z0-9][a-z0-9._-]{0,63}$/i.test(config.id) || !/^sha256:[0-9a-f]{64}$/.test(config.cardSha256)) throw new BridgeError('invalid_input');
    this.id = config.id; this.base = bridgeBase(config.baseURL); this.fetcher = config.fetcher ?? fetch;
  }
  private token(): string | undefined { return this.config.credentialFile ? readPrivate(this.config.credentialFile, 8193).replace(/\r?\n$/, '') : undefined; }
  private async http(url: string, init: RequestInit, signal?: AbortSignal): Promise<any> {
    const token = this.token();
    let response: Response;
    try {
      response = await this.fetcher(url, { ...init, redirect: 'error', signal: signal ? AbortSignal.any([signal, AbortSignal.timeout(30000)]) : AbortSignal.timeout(30000),
        headers: { 'Content-Type': 'application/json', Accept: 'application/json', ...(token ? { Authorization: `Bearer ${token}` } : {}) } });
    } catch { if (signal?.aborted) throw new BridgeError('cancelled'); throw new BridgeError('host_failed'); }
    if (!response.ok) { await response.body?.cancel().catch(() => undefined); throw new BridgeError('host_failed'); }
    return boundedJSON(response, 32 * 1024 * 1024);
  }
  /** Verify the approved card; return the RPC endpoint, which must stay on the approved origin. */
  private async endpoint(signal?: AbortSignal): Promise<string> {
    if (this.rpcURL) return this.rpcURL;
    const card = object(await this.http(this.base + (this.config.cardPath ?? '/.well-known/agent-card.json'), { method: 'GET' }, signal));
    const digest = 'sha256:' + createHash('sha256').update(canonical(card)).digest('hex');
    if (digest !== this.config.cardSha256) throw new BridgeError('host_rejected');
    const url = new URL(typeof card.url === 'string' ? card.url : '', this.base + '/');
    if (url.origin !== new URL(this.base).origin || url.username || url.password || url.search || url.hash) throw new BridgeError('host_rejected');
    this.cardSkills = Array.isArray(card.skills) ? card.skills.map((s: any) => s?.id) : [];
    return (this.rpcURL = url.href);
  }
  private cardSkills: unknown[] = [];
  private async rpc(method: string, params: unknown, signal?: AbortSignal): Promise<any> {
    const reply = object(await this.http(await this.endpoint(signal), { method: 'POST', body: JSON.stringify({ jsonrpc: '2.0', id: 1, method, params }) }, signal));
    if (reply.error || !Object.hasOwn(reply, 'result')) throw new BridgeError('host_failed');
    return reply.result;
  }

  async run(work: HostWork, ctx: HostContext): Promise<HostOutcome> {
    await this.endpoint(work.signal);
    if (!this.cardSkills.includes(work.skill)) throw new BridgeError('host_rejected');
    const message = { role: 'user', messageId: work.claim.lease.attemptId, kind: 'message',
      parts: [{ kind: 'data', data: { skill: work.skill, auxiliary: work.auxiliary, allowedTools: work.claim.allowedTools, limits: work.claim.limits, input: work.claim.input } }] };
    ctx.guard(message);
    let task = object(await this.rpc('message/send', { message, configuration: { blocking: false } }, work.signal));
    if (typeof task.id !== 'string') throw new BridgeError('invalid_response');
    const taskId = task.id;
    ctx.remote({ host: 'a2a', taskId, ...(typeof task.contextId === 'string' ? { contextId: task.contextId } : {}) });
    const poll = this.config.pollMs ?? 1000;
    for (;;) {
      const state = object(task.status).state;
      if (state === 'completed') break;
      if (TERMINAL.has(state)) throw new BridgeError(state === 'canceled' ? 'cancelled' : 'host_failed');
      if (BLOCKED.has(state)) { await this.stop(taskId); throw new BridgeError('host_rejected'); }
      try { await delay(poll, undefined, { signal: work.signal }); } catch { await this.stop(taskId); throw work.signal.reason instanceof BridgeError ? work.signal.reason : new BridgeError('cancelled'); }
      task = object(await this.rpc('tasks/get', { id: taskId }, work.signal).catch(async error => { if (work.signal.aborted) await this.stop(taskId); throw error; }));
      if (task.id !== taskId) throw new BridgeError('invalid_response');
    }
    return await this.collect(task, ctx);
  }
  /** Map terminal task artifacts: one data part {kind,payload} => outcome; file parts => verified uploads. */
  private async collect(task: Record<string, any>, ctx: HostContext): Promise<HostOutcome> {
    const max = this.config.maxArtifactBytes ?? 16 * 1024 * 1024;
    let outcome: HostOutcome | undefined;
    const artifacts = Array.isArray(task.artifacts) ? task.artifacts : [];
    for (const artifact of artifacts) {
      for (const part of object(artifact).parts ?? []) {
        if (part?.kind === 'data' && part.data?.kind && !outcome) {
          const d = object(part.data);
          if (d.kind !== 'candidate' && d.kind !== 'evidence') throw new BridgeError('invalid_response');
          ctx.guard(d.payload); outcome = { kind: d.kind, payload: object(d.payload) };
        } else if (part?.kind === 'file') {
          const file = object(part.file);
          if (typeof file.bytes !== 'string' || file.uri !== undefined) throw new BridgeError('host_rejected'); // no external URLs as attachments
          const bytes = Buffer.from(file.bytes, 'base64');
          if (bytes.length > max) throw new BridgeError('invalid_response');
          await ctx.uploadArtifact(String(object(artifact).artifactId ?? ''), bytes, String(file.mimeType ?? 'application/octet-stream'));
        }
      }
    }
    if (!outcome) throw new BridgeError('invalid_response');
    return outcome;
  }
  private async stop(taskId: string) {
    try { await this.rpc('tasks/cancel', { id: taskId }); } catch { /* best effort */ }
  }
  async cancel(remote?: RemoteRef): Promise<void> {
    if (remote?.host === 'a2a' && remote.taskId) await this.stop(remote.taskId);
  }
}
