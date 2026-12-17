import { chmodSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import type { TestContext } from 'node:test';

export const BASE = 'http://127.0.0.1:19600/api/agent/v1';
export function privateDir(t: TestContext): string {
  const dir = mkdtempSync(join(tmpdir(), 'bridge-test-')); chmodSync(dir, 0o700);
  t.after(() => rmSync(dir, { recursive: true, force: true })); return dir;
}
export function privateFile(dir: string, name: string, text: string): string {
  const path = join(dir, name); writeFileSync(path, text, { mode: 0o600 }); chmodSync(path, 0o600); return path;
}
export function claimBody(over: { lease?: Record<string, any>; skillId?: string; budget?: Record<string, number>; bundle?: Record<string, any>; task?: Record<string, any> } = {}) {
  const future = (ms: number) => new Date(Date.now() + ms).toISOString();
  return {
    lease: { workspaceId: 'ws-1', runId: 'run-1', attemptId: 'a-1', leaseId: 'l-1', generation: 1, instanceId: 'bridge-1',
      expiresAt: future(90_000), deadlineAt: future(600_000), role: 'qa-author', stage: 'validate', execution: 'delegated',
      allowedTools: ['read_draft'], accountRefs: [], ...(over.lease ?? {}) },
    task: { runId: 'run-1', testId: 't-1', attemptId: 'a-1', leaseId: 'l-1', state: 'active', ...(over.task ?? {}),
      contextBundle: { author: { skillId: over.skillId ?? 'test-author', budget: { maxToolCalls: 2, maxDurationMs: 60_000, ...(over.budget ?? {}) } }, script: '', toolDefinitions: [], ...(over.bundle ?? {}) } },
  };
}
const KEYS: Record<string, string[]> = {
  '/pair': ['code', 'installationId', 'version', 'environmentHash', 'capabilities', 'capacity'], '/rotate': ['requestId'],
  '/check-in': ['instanceId', 'version', 'environmentHash', 'skills', 'playwright', 'browsers', 'capacity', 'activeAttempts'],
  '/claim': ['requestId', 'availableSlots'], '/reconcile': ['attempts'],
  heartbeat: ['leaseId', 'generation', 'progress', 'completedSteps', 'remoteTaskId'], tool: ['leaseId', 'generation', 'callId', 'tool', 'arguments'],
  submit: ['submitId', 'leaseId', 'generation', 'kind', 'output', 'evidence'], release: ['leaseId', 'generation', 'stopped', 'cleanup'],
};
/** In-process fake Bridge server (AA-05 not available yet). Behaviour only; shapes follow bridge-api.ts parseClaim. */
export class FakeServer {
  credential = 'cred-1';
  claims: any[] = [];
  calls: { path: string; body: any; auth?: string | null }[] = [];
  submissions = new Map<string, any>();
  releases: any[] = [];
  heartbeats = 0;
  cancelFromBeat = Infinity;
  loseSubmitResponseOnce = false;
  offline = false;
  rotations = 0;
  reconcile: (attempts: any[]) => any[] = attempts => attempts.map(a => ({ attemptId: a.attemptId, state: 'running', action: 'stop' }));
  toolReply: (body: any) => any = b => ({ callId: b.callId, status: 'ok', result: { ok: true } });
  readonly fetcher: typeof fetch = async (input, init) => {
    const url = String(input), path = url.slice(BASE.length).split('?')[0]!;
    const headers = init?.headers as Record<string, string>;
    const body = init?.body && typeof init.body === 'string' ? JSON.parse(init.body) : undefined;
    this.calls.push({ path, body, auth: headers.Authorization });
    if (this.offline) throw new TypeError('offline');
    const route = /^\/attempts\/[^/]+\/(heartbeat|tool|submit|release)/.exec(path)?.[1] ?? path;
    // like the real server: unknown fields are refused (catches attemptId leaking into bodies)
    if (KEYS[route] && body && Object.keys(body).some(k => !KEYS[route]!.includes(k))) return new Response(JSON.stringify({ error: { code: 'invalid_request' } }), { status: 400, headers: { 'content-type': 'application/json' } });
    const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), { status, headers: { 'content-type': 'application/json' } });
    if (path === '/pair') return body.code === 'good-code' ? json({ instanceId: 'bridge-1', credential: this.credential, credentialGeneration: 1 }) : json({ error: { code: 'invalid_identity' } }, 401);
    if (headers.Authorization !== `Bearer ${this.credential}`) return json({ error: { code: 'invalid_identity' } }, 401);
    if (path === '/rotate') { if (typeof body?.requestId !== 'string') return json({ error: { code: 'invalid_request' } }, 400); this.rotations++; this.credential = `cred-${this.rotations + 1}`; return json({ credential: this.credential, credentialGeneration: this.rotations + 1 }); }
    if (path === '/check-in') return json({ serverTime: new Date().toISOString(), heartbeatSeconds: 30, leaseSeconds: 90, probes: [], cancel: [] });
    if (path === '/claim') { const c = this.claims.shift(); return c ? json(c) : new Response(null, { status: 204, headers: { 'retry-after': '1' } }); }
    if (path === '/reconcile') return json({ items: this.reconcile(body.attempts) });
    const m = /^\/attempts\/([^/]+)\/(heartbeat|tool|submit|release|artifacts)/.exec(path);
    if (!m) return json({ error: { code: 'not_found' } }, 404);
    if (m[2] === 'heartbeat') { this.heartbeats++; return json({ expiresAt: new Date(Date.now() + 90_000).toISOString(), cancelRequested: this.heartbeats >= this.cancelFromBeat }); }
    if (m[2] === 'tool') return json(this.toolReply(body), this.toolReply(body).error ? 409 : 200);
    if (m[2] === 'release') { this.releases.push(body); return json({}); }
    if (m[2] === 'artifacts') return json({});
    // submit: same submitId + same body replays the receipt; different body conflicts
    const prior = this.submissions.get(body.submitId);
    if (prior && JSON.stringify(prior) !== JSON.stringify(body)) return json({ error: { code: 'idempotency_conflict' } }, 409);
    this.submissions.set(body.submitId, body);
    if (this.loseSubmitResponseOnce) { this.loseSubmitResponseOnce = false; throw new TypeError('connection reset'); }
    return json({ receiptId: `r-${body.submitId}`, state: 'accepted', runId: 'run-1', replayed: !!prior });
  };
}
