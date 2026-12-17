import assert from 'node:assert/strict';
import { readFileSync, statSync } from 'node:fs';
import { join } from 'node:path';
import test from 'node:test';
import { BridgeAPI, parseClaim } from './bridge-api.js';
import { BASE, FakeServer, claimBody, privateDir, privateFile } from './bridge-fixture.js';
import { CredentialStore } from './credentials.js';
import { BridgeDaemon } from './daemon.js';
import type { HostAdapter, HostContext, HostOutcome, HostWork } from './host-types.js';
import { BridgeJournal } from './journal.js';
import { pair } from './resident.js';
import { BridgeError } from './safety.js';
import { routeSkill, MAIN_SKILLS } from './skills.js';

const env = { playwright: '1.55.0', browsers: [{ name: 'chromium', build: '1' }] };
const routes = { 'test-author': { host: 'cli', target: 'fake' } } as const;

class FakeHost implements HostAdapter {
  readonly kind = 'cli' as const; readonly id = 'fake';
  runs = 0; cancels: unknown[] = [];
  constructor(private readonly fn: (work: HostWork, ctx: HostContext) => Promise<HostOutcome> = async () => ({ kind: 'candidate', payload: { message: 'ok', requestValidation: false } })) {}
  async run(work: HostWork, ctx: HostContext) { this.runs++; return this.fn(work, ctx); }
  async cancel(remote?: unknown) { this.cancels.push(remote); }
}
function daemon(t: any, server: FakeServer, host: HostAdapter, extra: Record<string, unknown> = {}) {
  const dir = privateDir(t), journal = new BridgeJournal(join(dir, 'journal.json')); journal.open(); t.after(() => journal.close());
  const api = new BridgeAPI({ baseURL: BASE, fetcher: server.fetcher }, server.credential);
  return { dir, journal, api, d: new BridgeDaemon({ api, journal, routes: routes as any, hosts: [host], instanceId: 'bridge-1', version: 't', env, heartbeatMs: 20, ...extra }) };
}

test('pairing stores a 0600 credential, refuses a second pairing, and a failed exchange writes nothing', async t => {
  const dir = privateDir(t), server = new FakeServer();
  const cfg = { baseURL: BASE, credentialFile: join(dir, 'cred.json') };
  await assert.rejects(pair(cfg, privateFile(dir, 'bad', 'wrong-code\n'), server.fetcher, env), { code: 'mcp_unauthorized' });
  assert.throws(() => new CredentialStore(cfg.credentialFile).read() ?? (() => { throw new Error('none'); })(), /none/);
  const id = await pair(cfg, privateFile(dir, 'code', 'good-code\n'), server.fetcher, env);
  assert.equal(id, 'bridge-1');
  assert.equal(statSync(cfg.credentialFile).mode & 0o777, 0o600);
  assert.equal(new CredentialStore(cfg.credentialFile).read()!.credential, 'cred-1');
  // code and credential never go through URL/argv: pair body carries the code, URL is bare
  assert.ok(server.calls.every(c => !c.path.includes('good-code')));
  await assert.rejects(pair(cfg, privateFile(dir, 'code2', 'good-code\n'), server.fetcher, env), { code: 'pairing_failed' });
});
test('rotation persists the new generation first, the old credential stops working, and rotation never happens under a live lease', async t => {
  const server = new FakeServer(), host = new FakeHost();
  const dir = privateDir(t), store = new CredentialStore(join(dir, 'cred.json'));
  const stored = { schemaVersion: 1 as const, baseURL: BASE, instanceId: 'bridge-1', installId: 'i', credential: 'cred-1', generation: 1 };
  store.write(stored);
  const { d, api, journal } = daemon(t, server, host, { store, stored });
  await d.rotate();
  assert.equal(store.read()!.credential, 'cred-2'); assert.equal(store.read()!.generation, 2);
  await api.checkIn({}); // new credential accepted
  assert.equal(server.calls.at(-1)!.auth, 'Bearer cred-2');
  await assert.rejects(new BridgeAPI({ baseURL: BASE, fetcher: server.fetcher }, 'cred-1').checkIn({}), { code: 'mcp_unauthorized' });
  journal.recordClaim({ lease: { attemptId: 'x', leaseId: 'l', generation: 1 }, runId: 'r', skillId: 'test-author', host: 'cli:fake', phase: 'running', deadlineAt: new Date().toISOString() });
  await d.rotate(); assert.equal(server.rotations, 1);
});
test('reconnect: outage backs off and resumes; a revoked identity stops the loop instead of spinning', async t => {
  const server = new FakeServer(), host = new FakeHost(); server.offline = true;
  const sleeps: number[] = [], ctl = new AbortController();
  const { d } = daemon(t, server, host, { sleep: async (ms: number) => { sleeps.push(ms); if (sleeps.length === 3) { server.offline = false; server.claims.push(claimBody()); } if (sleeps.length >= 4) ctl.abort(); } });
  await d.run(ctl.signal);
  assert.deepEqual(sleeps.slice(0, 3), [1000, 2000, 4000]); assert.equal(host.runs, 1);
  const second = daemon(t, server, new FakeHost());
  server.credential = 'other'; // revoked/rotated away after the Bridge loaded its copy
  await assert.rejects(second.d.run(new AbortController().signal), { code: 'mcp_unauthorized' });
});
test('journal: a lost submit response is resent with the identical submitId and body after restart; the host is not rerun', async t => {
  const server = new FakeServer(), host = new FakeHost(); server.claims.push(claimBody()); server.loseSubmitResponseOnce = true;
  const a = daemon(t, server, host);
  await assert.rejects(a.d.tick(), { code: 'bridge_unavailable' });
  const first = [...server.submissions.values()][0];
  const onDisk = JSON.parse(readFileSync(join(a.dir, 'journal.json'), 'utf8')).attempts['a-1'];
  assert.equal(onDisk.phase, 'submitting'); assert.equal(onDisk.submit.submitId, first.submitId);
  a.journal.close();
  const journal = new BridgeJournal(join(a.dir, 'journal.json')); journal.open(); t.after(() => journal.close());
  const restarted = new BridgeDaemon({ api: a.api, journal, routes: routes as any, hosts: [host], instanceId: 'bridge-1', version: 't', env });
  const out = await restarted.reconcileOnStart();
  assert.deepEqual(out, [{ attemptId: 'a-1', outcome: 'submitted' }]);
  const submits = server.calls.filter(c => c.path.endsWith('/submit'));
  assert.equal(submits.length, 2); assert.deepEqual(submits[0]!.body, submits[1]!.body);
  assert.equal(host.runs, 1); assert.equal(journal.data.attempts['a-1']!.phase, 'submitted');
});
test('journal: an interrupted running attempt is reconciled, its remote task cancelled and released, never resumed; a server receipt is honoured', async t => {
  const server = new FakeServer(), host = new FakeHost();
  const { d, journal } = daemon(t, server, host);
  const lease = (n: string) => ({ attemptId: n, leaseId: 'l', generation: 1 });
  journal.recordClaim({ lease: lease('a-run'), runId: 'r', skillId: 'test-author', host: 'cli:fake', phase: 'running', deadlineAt: 'x', remote: { host: 'cli', pid: 42 } });
  journal.recordClaim({ lease: lease('a-done'), runId: 'r', skillId: 'test-author', host: 'cli:fake', phase: 'running', deadlineAt: 'x' });
  server.reconcile = attempts => attempts.map(a => a.attemptId === 'a-done' ? { attemptId: 'a-done', state: 'closed', action: 'none', submit: { submitId: 's', receiptId: 'r9', state: 'accepted' } } : { attemptId: a.attemptId, state: 'running', action: 'stop' });
  const out = await d.reconcileOnStart();
  assert.deepEqual(out.map(o => o.outcome).sort(), ['stopped', 'submitted']);
  assert.deepEqual(host.cancels, [{ host: 'cli', pid: 42 }]); assert.equal(host.runs, 0);
  assert.equal(server.releases.length, 1); assert.deepEqual(server.releases[0], { leaseId: 'l', generation: 1, stopped: true, cleanup: 'clean' });
  assert.equal(journal.data.attempts['a-done']!.receipt!.receiptId, 'r9');
});
test('journal: an unresolved claim requestId is reused after restart', async t => {
  const server = new FakeServer(), host = new FakeHost(); server.offline = true;
  const a = daemon(t, server, host);
  const id1 = a.journal.beginClaim('11111111-1111-4111-8111-111111111111');
  a.journal.close();
  const j = new BridgeJournal(join(a.dir, 'journal.json')); j.open(); t.after(() => j.close());
  assert.equal(j.beginClaim('22222222-2222-4222-8222-222222222222'), id1);
});
test('lease tool gate: only allowed tools, budget cap, unknown_result stops without a new callId', async t => {
  const server = new FakeServer(); server.claims.push(claimBody());
  const seen: string[] = [];
  const host = new FakeHost(async (_w, ctx) => {
    await assert.rejects(ctx.callTool('rm_everything', {}), { code: 'tool_unavailable' });
    await ctx.callTool('read_draft', {}); await ctx.callTool('read_draft', {});
    await assert.rejects(ctx.callTool('read_draft', {}), { code: 'incomplete_task' });
    return { kind: 'candidate', payload: { message: 'm', requestValidation: false } };
  });
  const { d } = daemon(t, server, host);
  const r = await d.tick();
  assert.deepEqual(r, { attemptId: 'a-1', outcome: 'submitted' });
  const tools = server.calls.filter(c => c.path.endsWith('/tool')); assert.equal(tools.length, 2);
  assert.notEqual(tools[0]!.body.callId, tools[1]!.body.callId); void seen;
  const s2 = new FakeServer(); s2.claims.push(claimBody()); s2.toolReply = () => ({ error: { code: 'unknown_result' } });
  const h2 = new FakeHost(async (_w, ctx) => { await ctx.callTool('read_draft', {}); return { kind: 'candidate', payload: {} }; });
  const r2 = await daemon(t, s2, h2).d.tick();
  assert.deepEqual(r2, { attemptId: 'a-1', outcome: 'stopped', code: 'unknown_result' });
  assert.equal(s2.calls.filter(c => c.path.endsWith('/tool')).length, 1); assert.equal(s2.submissions.size, 0);
});
test('cancel: cancelRequested on heartbeat aborts the host, then releases as cancelled and submits nothing', async t => {
  const server = new FakeServer(); server.claims.push(claimBody()); server.cancelFromBeat = 2;
  const host = new FakeHost((w) => new Promise((_, reject) => w.signal.addEventListener('abort', () => reject(w.signal.reason))));
  const { d, journal } = daemon(t, server, host);
  const r = await d.tick();
  assert.deepEqual(r, { attemptId: 'a-1', outcome: 'stopped', code: 'cancelled' });
  assert.equal(server.releases[0].stopped, true); assert.equal(server.submissions.size, 0);
  assert.equal(journal.data.attempts['a-1']!.phase, 'stopped');
});
test('arbitrary commands/endpoints in a claim are refused; unknown, auxiliary or role-mismatched skills never reach a host', async t => {
  for (const key of ['command', 'argv', 'endpoint', 'url', 'agentCard', 'shell', 'env']) {
    assert.throws(() => parseClaim(claimBody({ task: { [key]: 'x' } })), { code: 'host_rejected' }, key);
    assert.throws(() => parseClaim(claimBody({ lease: { [key]: 'x' } })), { code: 'host_rejected' }, key);
  }
  // "url" inside DATA (input) is fine: it is content, not routing
  assert.equal((parseClaim(claimBody({ bundle: { url: 'https://shop.example.test' } })).input as any).url, 'https://shop.example.test');
  const all = Object.fromEntries(MAIN_SKILLS.map(s => [s, { host: 'cli', target: 'fake' }])) as any;
  for (const [role, skill] of [['workspace-setup', 'workspace-author'], ['qa-author', 'usecase-planner'], ['qa-author', 'test-author'], ['qa-author', 'module-authoring'], ['qa-author', 'acceptance-summary']]) assert.equal(routeSkill(all, role!, skill!).skill, skill);
  assert.throws(() => routeSkill(all, 'qa-author', 'playwright-authoring'), { code: 'unsupported_skill' });
  assert.throws(() => routeSkill(all, 'qa-author', 'workspace-author'), { code: 'host_rejected' });
  assert.throws(() => routeSkill({}, 'qa-author', 'test-author'), { code: 'unsupported_skill' });
  const server = new FakeServer(); server.claims.push(claimBody({ skillId: 'format-disk' }));
  const host = new FakeHost();
  const r = await daemon(t, server, host).d.tick();
  assert.deepEqual(r, { attemptId: 'a-1', outcome: 'rejected', code: 'unsupported_skill' }); assert.equal(host.runs, 0);
  assert.equal(server.releases[0].stopped, true);
});
test('a secret reaching host output is refused', async t => {
  const server = new FakeServer(); server.claims.push(claimBody());
  const host = new FakeHost(async (_w, ctx) => { ctx.guard({ leak: 'the-bridge-secret-value' }); return { kind: 'candidate', payload: {} }; });
  const r = await daemon(t, server, host, { secrets: ['the-bridge-secret-value'] }).d.tick();
  assert.deepEqual(r, { attemptId: 'a-1', outcome: 'stopped', code: 'sensitive_data' });
});

test('login component: browser_login_account runs inside the Bridge, the host sees only the outcome, and the attempt is closed afterwards', async t => {
  const server = new FakeServer(); server.claims.push(claimBody({ lease: { allowedTools: ['browser_login_account'] } }));
  const closed: string[] = [], logins: unknown[][] = [];
  const login = { tool: { login: async (lease: any, accountId: string, origin: string) => { logins.push([lease.attemptId, accountId, origin]); return { ok: true, accountId, origin }; } }, closeAttempt: async (id: string) => { closed.push(id); } };
  let seen: unknown;
  const host = new FakeHost(async (_w, ctx) => { seen = await ctx.callTool('browser_login_account', { accountId: 'shop-user', targetOrigin: 'https://shop.example.test' }); return { kind: 'candidate', payload: {} }; });
  await daemon(t, server, host, { login }).d.tick();
  assert.deepEqual(seen, { ok: true, accountId: 'shop-user', origin: 'https://shop.example.test' });
  assert.deepEqual(logins, [['a-1', 'shop-user', 'https://shop.example.test']]);
  assert.equal(server.calls.filter(c => c.path.endsWith('/tool')).length, 0); // never through the model-visible tool channel
  assert.deepEqual(closed, ['a-1']);
  // malformed arguments and login errors never leak detail
  const s2 = new FakeServer(); s2.claims.push(claimBody({ lease: { allowedTools: ['browser_login_account'] } }));
  const bad = { tool: { login: async () => { throw Object.assign(new Error('password=hunter2'), { code: 'login_rejected' }); } }, closeAttempt: async () => undefined };
  let out: unknown;
  const h2 = new FakeHost(async (_w, ctx) => { out = await ctx.callTool('browser_login_account', { accountId: 'a', targetOrigin: 'https://x.test' }); await assert.rejects(ctx.callTool('browser_login_account', { accountId: 'a' }), { code: 'tool_unavailable' }); return { kind: 'candidate', payload: {} }; });
  await daemon(t, s2, h2, { login: bad }).d.tick();
  assert.deepEqual(out, { ok: false, reason: 'login_rejected' });
});
