import { createHash, randomUUID } from 'node:crypto';
import { BridgeError, boundedJSON, object, strictJSON, type BridgeCode } from './safety.js';

/** Lease triple plus identity returned by B/claim (contract §2). */
export interface Lease { attemptId: string; leaseId: string; generation: number }
export interface Claim {
  lease: Lease; runId: string; workspaceId: string; instanceId: string;
  role: string; stage: string; skillId: string;
  expiresAt: string; deadlineAt: string;
  allowedTools: string[]; limits: { maxToolCalls: number; maxDurationMs: number };
  input: Record<string, unknown>; raw: Record<string, any>;
}
export interface CheckIn { serverTime?: string; heartbeatSeconds: number; cancel: string[]; probes: unknown[] }
export interface Heartbeat { expiresAt: string; cancelRequested: boolean }
export interface ToolReply { result: unknown }
export interface Receipt { receiptId: string; state: string; runId?: string }

const SECRET_URL = /[?#]/;
/** B base URL: HTTPS only, or literal loopback HTTP for tests. No credentials, query, fragment or redirect. */
export function bridgeBase(raw: string): string {
  try {
    const u = new URL(raw);
    if (u.username || u.password || SECRET_URL.test(raw) ||
      !(u.protocol === 'https:' || u.protocol === 'http:' && ['127.0.0.1', '[::1]'].includes(u.hostname))) throw new Error();
    return u.href.replace(/\/$/, '');
  } catch { throw new BridgeError('invalid_input'); }
}

const errorCodes: Record<string, BridgeCode> = {
  unknown_result: 'unknown_result', lease_stale: 'lease_stale', idempotency_conflict: 'idempotency_conflict',
  invalid_identity: 'mcp_unauthorized', grant_revoked: 'mcp_unauthorized', capacity_busy: 'busy', cancel_requested: 'cancel_requested',
  tool_failed: 'tool_failed', browser_unavailable: 'tool_failed', tool_unavailable: 'tool_unavailable', forbidden: 'tool_unavailable', budget_exceeded: 'incomplete_task',
};

export interface ApiOptions { baseURL: string; fetcher?: typeof fetch; timeoutMs?: number }

/** Thin outbound-only client for /api/agent/v1. Each call is sent exactly once; ambiguity is surfaced, never retried here. */
export class BridgeAPI {
  readonly base: string;
  private readonly fetcher: typeof fetch;
  private readonly timeoutMs: number;
  constructor(options: ApiOptions, private credential?: string) {
    this.base = bridgeBase(options.baseURL);
    this.fetcher = options.fetcher ?? fetch; this.timeoutMs = options.timeoutMs ?? 30000;
  }
  setCredential(credential: string | undefined) { this.credential = credential; }
  get paired() { return !!this.credential; }
  /** For the registered login components only (they build their own Bearer requests). */
  currentCredential(): string | undefined { return this.credential; }

  private async post(path: string, body: unknown, signal?: AbortSignal, auth = true, method = 'POST', raw?: { bytes: Buffer; type: string }): Promise<{ status: number; body: any; headers: Headers }> {
    if (auth && !this.credential) throw new BridgeError('credential_unavailable');
    const requestSignal = signal ? AbortSignal.any([signal, AbortSignal.timeout(this.timeoutMs)]) : AbortSignal.timeout(this.timeoutMs);
    let response: Response;
    try {
      response = await this.fetcher(this.base + path, { method, redirect: 'error', signal: requestSignal,
        headers: { 'Content-Type': raw?.type ?? 'application/json', Accept: 'application/json', ...(auth ? { Authorization: `Bearer ${this.credential}` } : {}) },
        body: raw ? new Uint8Array(raw.bytes) : JSON.stringify(body) });
    } catch (error) {
      if (signal?.aborted) throw new BridgeError('cancelled');
      throw new BridgeError('bridge_unavailable');
    }
    if (response.status === 204) { await response.body?.cancel().catch(() => undefined); return { status: 204, body: undefined, headers: response.headers }; }
    if (!response.ok) {
      let code: string | undefined;
      try { const value = await boundedJSON(response, 64 * 1024); code = value?.error?.code ?? value?.error; } catch { /* body is untrusted */ }
      const mapped = code && errorCodes[code];
      if (mapped) throw new BridgeError(mapped);
      throw new BridgeError(response.status === 401 || response.status === 403 ? 'mcp_unauthorized' : response.status === 429 ? 'rate_limited' : response.status === 409 ? 'lease_stale' : response.status >= 500 ? 'bridge_unavailable' : 'invalid_response');
    }
    if (!response.headers.get('content-type')?.startsWith('application/json')) { await response.body?.cancel().catch(() => undefined); throw new BridgeError('invalid_response'); }
    return { status: response.status, body: object(await boundedJSON(response)), headers: response.headers };
  }

  /** One-time code exchange. Response loss means the operator must revoke and re-pair. */
  async pair(input: { code: string; installationId: string; version: string; environmentHash: string; capabilities: unknown; capacity: number }, signal?: AbortSignal): Promise<{ instanceId: string; credential: string; generation: number }> {
    const reply = (await this.post('/pair', input, signal, false)).body;
    if (typeof reply.instanceId !== 'string' || typeof reply.credential !== 'string' || !reply.credential || reply.credential.length > 8192 || !/^[\x21-\x7e]+$/.test(reply.credential)) throw new BridgeError('pairing_failed');
    return { instanceId: reply.instanceId, credential: reply.credential, generation: Number.isSafeInteger(reply.credentialGeneration) ? reply.credentialGeneration : 1 };
  }
  async rotate(signal?: AbortSignal): Promise<{ credential: string; generation: number }> {
    const reply = (await this.post('/rotate', { requestId: randomUUID() }, signal)).body;
    if (typeof reply.credential !== 'string' || !reply.credential || reply.credential.length > 8192 || !/^[\x21-\x7e]+$/.test(reply.credential)) throw new BridgeError('invalid_response');
    return { credential: reply.credential, generation: Number.isSafeInteger(reply.credentialGeneration) ? reply.credentialGeneration : 0 };
  }
  async checkIn(body: Record<string, unknown>, signal?: AbortSignal): Promise<CheckIn> {
    const reply = (await this.post('/check-in', body, signal)).body;
    const seconds = reply.heartbeatSeconds;
    if (!Number.isSafeInteger(seconds) || seconds < 1 || seconds > 30) throw new BridgeError('invalid_response');
    const cancel = reply.cancel ?? [];
    if (!Array.isArray(cancel) || !cancel.every((x: any) => x && typeof x.attemptId === 'string')) throw new BridgeError('invalid_response');
    return { serverTime: reply.serverTime, heartbeatSeconds: seconds, cancel: cancel.map((x: any) => x.attemptId), probes: Array.isArray(reply.probes) ? reply.probes : [] };
  }
  /** Registration for src/probe: B/probes/{id}/result. */
  async probeResult(probeId: string, body: unknown, signal?: AbortSignal): Promise<void> { await this.post(`/probes/${enc(probeId)}/result`, body, signal); }
  async claim(requestId: string, seats: number, signal?: AbortSignal): Promise<Claim | { retryAfterSeconds: number }> {
    const r = await this.post('/claim', { requestId, availableSlots: seats }, signal);
    if (r.status === 204) return { retryAfterSeconds: Math.min(300, Math.max(1, Number(r.headers.get('retry-after')) || 5)) };
    return parseClaim(r.body);
  }
  async heartbeat(lease: Lease, body: { progress?: unknown; completedSteps?: string[]; remoteTaskId?: string }, signal?: AbortSignal): Promise<Heartbeat> {
    const reply = (await this.post(`/attempts/${enc(lease.attemptId)}/heartbeat`, { ...triple(lease), ...body }, signal)).body;
    if (typeof reply.expiresAt !== 'string' || !Number.isFinite(Date.parse(reply.expiresAt)) || typeof reply.cancelRequested !== 'boolean') throw new BridgeError('invalid_response');
    return { expiresAt: reply.expiresAt, cancelRequested: reply.cancelRequested };
  }
  async tool(lease: Lease, callId: string, tool: string, args: Record<string, unknown>, signal?: AbortSignal): Promise<ToolReply> {
    const reply = (await this.post(`/attempts/${enc(lease.attemptId)}/tool`, { ...triple(lease), callId, tool, arguments: args }, signal)).body;
    if (reply.error?.code === 'unknown_result' || reply.error === 'unknown_result') throw new BridgeError('unknown_result');
    if (reply.status !== undefined && reply.status !== 'ok') throw new BridgeError('tool_unavailable');
    if (!Object.hasOwn(reply, 'result')) throw new BridgeError('invalid_response');
    return { result: reply.result };
  }
  async submit(lease: Lease, submitId: string, kind: 'candidate' | 'evidence', payload: Record<string, unknown>, signal?: AbortSignal): Promise<Receipt> {
    const body = { submitId, ...triple(lease), kind, ...(kind === 'candidate' ? { output: payload } : { evidence: payload }) };
    return receipt((await this.post(`/attempts/${enc(lease.attemptId)}/submit`, body, signal)).body);
  }
  async release(lease: Lease, body: { stopped: boolean; cleanup: 'clean' | 'unknown' }, signal?: AbortSignal): Promise<void> {
    await this.post(`/attempts/${enc(lease.attemptId)}/release`, { ...triple(lease), ...body }, signal);
  }
  async uploadArtifact(lease: Lease, artifactId: string, bytes: Buffer, type: string, signal?: AbortSignal): Promise<void> {
    const sha = 'sha256:' + createHash('sha256').update(bytes).digest('hex');
    await this.post(`/attempts/${enc(lease.attemptId)}/artifacts/${enc(artifactId)}?sha256=${sha}&leaseId=${enc(lease.leaseId)}&generation=${lease.generation}`, undefined, signal, true, 'PUT', { bytes, type });
  }
  async reconcile(attempts: { lease: Lease; submitId?: string }[], signal?: AbortSignal): Promise<{ attemptId: string; state: string; action: string; receipt?: Receipt }[]> {
    const reply = (await this.post('/reconcile', { attempts: attempts.map(a => ({ ...a.lease, ...(a.submitId ? { submitId: a.submitId } : {}) })) }, signal)).body;
    if (!Array.isArray(reply.items)) throw new BridgeError('invalid_response');
    return reply.items.map((a: any) => ({ attemptId: String(object(a).attemptId), state: String(a.state), action: String(a.action ?? 'none'), ...(a.submit?.receiptId ? { receipt: receipt(a.submit) } : {}) }));
  }
}
const enc = encodeURIComponent;
/** Body carries leaseId+generation only; attemptId is the path (server rejects unknown fields). */
const triple = (l: Lease) => ({ leaseId: l.leaseId, generation: l.generation });
function receipt(value: any): Receipt {
  const r = object(value);
  if (typeof r.receiptId !== 'string' || typeof r.state !== 'string') throw new BridgeError('invalid_response');
  return { receiptId: r.receiptId, state: r.state, ...(typeof r.runId === 'string' ? { runId: r.runId } : {}) };
}
/** Envelope keys that would let a task steer the host. They are never trusted, so a claim containing them is rejected. */
export const FORBIDDEN_ENVELOPE_KEYS = ['command', 'cmd', 'argv', 'args', 'executable', 'shell', 'endpoint', 'url', 'agentCard', 'agentCardUrl', 'host', 'hostUrl', 'cwd', 'env', 'script', 'exec'];
/**
 * Single parse point for B/claim, aligned with contracts/samples/agent-bridge/claim.response.json:
 * { lease:{workspaceId,runId,attemptId,leaseId,generation,instanceId,expiresAt,deadlineAt,role,stage,allowedTools,...},
 *   task:{...MCP task_claim snapshot, contextBundle:{author:{skillId,budget?,...},...}} }
 * Limits come from author.budget when valid; otherwise conservative fallbacks (10 tools, lease deadline).
 */
export function parseClaim(body: Record<string, any>): Claim {
  const lease = object(body.lease), task = object(body.task);
  for (const key of Object.keys(body)) if (!['lease', 'task'].includes(key)) throw new BridgeError('invalid_response');
  for (const key of [...Object.keys(lease), ...Object.keys(task)]) if (FORBIDDEN_ENVELOPE_KEYS.includes(key)) throw new BridgeError('host_rejected');
  const str = (v: unknown) => { if (typeof v !== 'string' || !v) throw new BridgeError('invalid_response'); return v; };
  if (!Number.isSafeInteger(lease.generation) || lease.generation < 1 || !Array.isArray(lease.allowedTools) || !lease.allowedTools.every((t: unknown) => typeof t === 'string')) throw new BridgeError('invalid_response');
  const deadline = Date.parse(str(lease.deadlineAt)), expires = Date.parse(str(lease.expiresAt));
  if (!Number.isFinite(deadline) || !Number.isFinite(expires)) throw new BridgeError('invalid_response');
  const bundle = object(task.contextBundle), author = object(bundle.author ?? {});
  const skillId = typeof author.skillId === 'string' ? author.skillId : Array.isArray(author.skills) && typeof author.skills[0]?.id === 'string' ? author.skills[0].id : undefined;
  const budget = author.budget && typeof author.budget === 'object' ? author.budget : {};
  const maxToolCalls = Number.isSafeInteger(budget.maxToolCalls) && budget.maxToolCalls >= 0 ? budget.maxToolCalls : 10;
  const maxDurationMs = Number.isSafeInteger(budget.maxDurationMs) && budget.maxDurationMs > 0 ? budget.maxDurationMs : Math.max(1, deadline - Date.now());
  return {
    lease: { attemptId: str(lease.attemptId), leaseId: str(lease.leaseId), generation: lease.generation },
    runId: str(lease.runId), workspaceId: str(lease.workspaceId), instanceId: str(lease.instanceId),
    role: str(lease.role), stage: str(lease.stage), skillId: skillId ?? '',
    expiresAt: lease.expiresAt, deadlineAt: lease.deadlineAt, allowedTools: lease.allowedTools,
    limits: { maxToolCalls, maxDurationMs },
    input: object(task.contextBundle), raw: body,
  };
}
export const newId = () => randomUUID();
export { strictJSON };
