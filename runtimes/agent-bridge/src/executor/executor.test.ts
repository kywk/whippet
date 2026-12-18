import assert from 'node:assert/strict';
import { mkdirSync, mkdtempSync, readdirSync, rmSync } from 'node:fs';
import { createServer, type Server } from 'node:http';
import type { AddressInfo } from 'node:net';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test, { type TestContext } from 'node:test';
import { BridgeAPI } from '../bridge-api.js';
import { BASE, FakeServer, claimBody, privateDir } from '../bridge-fixture.js';
import { BridgeDaemon } from '../daemon.js';
import type { HostAdapter, HostContext, HostOutcome, HostWork } from '../host-types.js';
import { BridgeJournal } from '../journal.js';
import { loadChromium } from '../probe/chromium.js';
import { workerDir } from '../resident.js';
import { SeatPool, TrialExecution, baselineDigest, fingerprint, parsePlan, withLocalExecution, type ExecutorOptions, type Step } from './index.js';

const pw = loadChromium(workerDir());
const skip = pw ? false : 'playwright-core not installed';
const env = { playwright: '1.55.0', browsers: [{ name: 'chromium', build: '1' }] };

async function site(t: TestContext, handler: (url: string) => [number, string, Record<string, string>?]) {
  const hits: string[] = [];
  const s: Server = createServer((req, res) => { hits.push(req.url ?? ''); const [code, body, h] = handler(req.url ?? ''); res.writeHead(code, { 'content-type': 'text/html', ...h }); res.end(body); });
  await new Promise<void>(r => s.listen(0, '127.0.0.1', r));
  t.after(() => { s.closeAllConnections(); s.close(); });
  return { origin: `http://127.0.0.1:${(s.address() as AddressInfo).port}`, hits };
}
const PAGE = `<h1 id=t>Shop</h1><input id=q><button id=go onclick="document.getElementById('out').textContent='done:'+document.getElementById('q').value">Go</button><p id=out></p><a id=next href="/next">next</a><a id=leave href="/leave">leave</a>`;
const shop = (t: TestContext, other?: string) => site(t, u => u === '/' ? [200, PAGE] : u === '/next' ? [200, '<h2 id=n>Next page</h2>'] : u === '/leave' ? [302, '', { location: other ?? 'http://127.0.0.1:1/' }] : [404, '']);

function setup(t: TestContext, origins: string[], opts: { stage?: string; baseline?: any[]; hostFn?: (w: HostWork, c: HostContext) => Promise<HostOutcome>; seats?: SeatPool; scope?: Record<string, unknown>; lease?: Record<string, unknown>; tools?: string[]; budget?: Record<string, number> } = {}) {
  const server = new FakeServer(), dir = privateDir(t), root = mkdtempSync(join(tmpdir(), 'exec-root-')); mkdirSync(join(root, 'shop'));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const journal = new BridgeJournal(join(dir, 'journal.json')); journal.open(); t.after(() => journal.close());
  const api = new BridgeAPI({ baseURL: BASE, fetcher: server.fetcher }, server.credential);
  let daemon!: BridgeDaemon;
  const executor: ExecutorOptions = { workerDir: workerDir(), roots: { qa: root }, launcher: pw?.launcher, seats: opts.seats ?? new SeatPool(1), currentEnvironmentHash: () => daemon.checkInBody([]).environmentHash };
  const seen: { browser: boolean }[] = [];
  const inner: HostAdapter = { kind: 'cli', id: 'fake', cancel: async () => undefined,
    run: async (w, c) => { seen.push({ browser: !!c.browser }); return (opts.hostFn ?? (async () => ({ kind: 'candidate', payload: { message: 'ok', requestValidation: false } })))(w, c); } };
  daemon = new BridgeDaemon({ api, journal, routes: { 'test-author': { host: 'cli', target: 'fake' } } as any, hosts: [withLocalExecution(inner, executor)], instanceId: 'bridge-1', version: 't', env, heartbeatMs: 20 });
  const st = opts.stage ?? 'script_trial', envHash = daemon.checkInBody([]).environmentHash;
  server.claims.push(claimBody({ lease: { stage: st, scopeRevision: 5, policyRevision: 3, environmentHash: envHash, allowedTools: opts.tools ?? ['read_draft'], ...(opts.lease ?? {}) }, budget: opts.budget,
    task: { executionScope: { stage: st, origins, directory: { mode: 'existing', rootId: 'qa', relativePath: 'shop', access: 'read' }, scopeRevision: 5, policyRevision: 3, ...(opts.baseline ? { baseline: opts.baseline } : {}), ...(opts.scope ?? {}) } } }));
  return { server, daemon, seen, executor, root, api };
}
const submitted = (server: FakeServer) => [...server.submissions.values()][0];
const toolCalls = (server: FakeServer) => server.calls.filter(c => /\/tool$/.test(c.path));

test('plan grammar is closed: no script ops, unknown fields, duplicate assertion ids or oversized plans', () => {
  for (const bad of [{ steps: [] }, { steps: [{ op: 'evaluate', code: '1' }] }, { steps: [{ op: 'goto', path: 'http://x/' }] }, { steps: [{ op: 'goto', path: '//evil/x' }] },
    { steps: [{ op: 'click', selector: '#a', extra: 1 }] }, { steps: [{ op: 'expectVisible', id: 'a', selector: '#a' }, { op: 'expectVisible', id: 'a', selector: '#b' }] },
    { steps: [{ op: 'expectVisible', selector: '#a' }] }, { steps: Array.from({ length: 101 }, () => ({ op: 'wait', ms: 1 })) }, { steps: [{ op: 'click', selector: '#a' }], x: 1 }]) assert.throws(() => parsePlan(bad), { code: 'plan_invalid' });
  parsePlan({ steps: [{ op: 'goto', path: '/' }, { op: 'expectText', id: 'h', selector: 'h1', text: 'Shop' }] });
});

test('five consecutive local actions in one batch: real Chromium, zero platform browser tool calls, trial marked unpublishable', { skip }, async t => {
  const s = await shop(t);
  const steps: Step[] = [{ op: 'goto', path: '/' }, { op: 'fill', selector: '#q', value: 'abc' }, { op: 'click', selector: '#go' }, { op: 'expectText', id: 'out', selector: '#out', text: 'done:abc' }, { op: 'click', selector: '#next' }, { op: 'expectUrl', id: 'url', path: '/next' }, { op: 'expectVisible', id: 'n', selector: '#n' }];
  const x = setup(t, [s.origin], { hostFn: async (_w, c) => { const r: any = await c.browser!.run({ steps }); assert.equal(r.status, 'passed'); return { kind: 'candidate', payload: { message: 'trial ok', requestValidation: false } }; } });
  const r = await x.daemon.tick();
  assert.deepEqual(r, { attemptId: 'a-1', outcome: 'submitted' });
  const body = submitted(x.server), trial = body.output.trial;
  assert.equal(body.kind, 'candidate');
  assert.equal(trial.trial, true); assert.equal(trial.publishable, false); assert.equal(trial.status, 'passed');
  assert.equal(trial.counters.localActions, 7); assert.equal(trial.counters.planBatches, 1); assert.equal(trial.counters.platformBrowserToolCalls, 0);
  assert.equal(toolCalls(x.server).length, 0, 'the platform saw no browser tool call');
  assert.equal(trial.browser.closed, true); assert.equal(x.executor.seats.busy, 0);
  assert.deepEqual(trial.assertions.map((a: any) => a.status), ['passed', 'passed', 'passed']);
  assert.ok(s.hits.includes('/next'));
  assert.equal(JSON.stringify(trial).includes('Shop'), false, 'no page text in the report');
});

test('platform browser tool calls are counted (and only those)', { skip }, async t => {
  const s = await shop(t);
  const x = setup(t, [s.origin], { tools: ['read_draft', 'browser_navigate'], hostFn: async (_w, c) => { await c.callTool('read_draft', {}); await c.callTool('browser_navigate', { url: 'x' }); await c.browser!.run({ steps: [{ op: 'goto', path: '/' }] }); return { kind: 'candidate', payload: { message: 'm', requestValidation: false } }; } });
  await x.daemon.tick();
  assert.equal(submitted(x.server).output.trial.counters.platformBrowserToolCalls, 1);
  assert.equal(toolCalls(x.server).length, 2);
});

test('traffic and navigation outside the approved origin are blocked and stop the plan; the other site gets no request', { skip }, async t => {
  const other = await site(t, () => [200, 'other']), s = await shop(t, other.origin + '/stolen');
  const x = setup(t, [s.origin], { hostFn: async (_w, c) => { const r: any = await c.browser!.run({ steps: [{ op: 'goto', path: '/' }, { op: 'click', selector: '#leave' }, { op: 'expectVisible', id: 'never', selector: '#t' }] }); assert.equal(r.status, 'aborted'); assert.equal(r.reason, 'scope_violation'); assert.equal(r.steps[2].status, 'skipped'); return { kind: 'candidate', payload: { message: 'm', requestValidation: false } }; } });
  await x.daemon.tick();
  assert.deepEqual(other.hits, []);
  const trial = submitted(x.server).output.trial;
  assert.equal(trial.status, 'aborted'); assert.ok(trial.counters.blockedRequests >= 1);
});

test('refusals happen before any browser or host work: scope, environment, stage binding, directory, seat', { skip }, async t => {
  const s = await shop(t);
  const cases: [string, Parameters<typeof setup>[2]][] = [
    ['environment drift', { lease: { environmentHash: 'sha256:other' } }],
    ['scope revision mismatch', { scope: { scopeRevision: 4 } }],
    ['scope for another stage', { scope: { stage: 'explore' } }],
    ['no origins', { scope: { origins: [] } }],
    ['root not registered', { scope: { directory: { mode: 'existing', rootId: 'nope', relativePath: 'shop', access: 'read' } } }],
    ['directory traversal', { scope: { directory: { mode: 'existing', rootId: 'qa', relativePath: '../x', access: 'read' } } }],
    ['seat taken', { seats: (() => { const p = new SeatPool(1); p.acquire('someone-else'); return p; })() }],
  ];
  for (const [name, o] of cases) {
    const x = setup(t, [s.origin], o);
    const r = await x.daemon.tick();
    assert.deepEqual(r, { attemptId: 'a-1', outcome: 'stopped', code: 'host_rejected' }, name);
    assert.equal(x.seen.length, 0, name + ': host never ran');
  }
  assert.deepEqual(s.hits, []);
});

test('cancellation closes the browser mid-plan, frees the seat and submits nothing', { skip }, async t => {
  const s = await site(t, u => u === '/' ? [200, '<p id=a>x</p>'] : [404, '']);
  let browserOpen = false;
  const x = setup(t, [s.origin], { hostFn: async (_w, c) => { browserOpen = true; await c.browser!.run({ steps: [{ op: 'goto', path: '/' }, { op: 'wait', ms: 5000 }, { op: 'wait', ms: 5000 }] }); return { kind: 'candidate', payload: { message: 'm', requestValidation: false } }; } });
  x.server.cancelFromBeat = 3;
  const r = await x.daemon.tick();
  assert.ok(browserOpen); assert.equal((r as any).outcome, 'stopped'); assert.equal((r as any).code, 'cancelled');
  assert.equal(x.server.submissions.size, 0); assert.equal(x.executor.seats.busy, 0);
  assert.equal(x.server.releases.length, 1);
});

test('repair may add assertions but never drop or loosen a baseline one', { skip }, async t => {
  const s = await shop(t);
  const keep: Step = { op: 'expectText', id: 'title', selector: '#t', text: 'Shop' };
  const baseline = [{ id: 'title', fingerprint: fingerprint(keep) }];
  assert.ok(baselineDigest(baseline).startsWith('sha256:'));
  const good = setup(t, [s.origin], { stage: 'repair', baseline, hostFn: async (_w, c) => { await c.browser!.run({ steps: [{ op: 'goto', path: '/' }, keep, { op: 'expectVisible', id: 'extra', selector: '#go' }] }); return { kind: 'candidate', payload: { message: 'm', requestValidation: false } }; } });
  assert.equal((await good.daemon.tick() as any).outcome, 'submitted');
  assert.deepEqual(submitted(good.server).output.trial.repair, { baselineDigest: baselineDigest(baseline), before: 1, after: 2, lowered: false });
  const lowered: [string, Step[]][] = [
    ['loosened text', [{ op: 'goto', path: '/' }, { ...keep, text: 'S' } as Step]],
    ['weaker op', [{ op: 'goto', path: '/' }, { op: 'expectVisible', id: 'title', selector: '#t' }]],
  ];
  for (const [name, steps] of lowered) {
    const x = setup(t, [s.origin], { stage: 'repair', baseline, hostFn: async (_w, c) => { await c.browser!.run({ steps }); return { kind: 'candidate', payload: { message: 'm', requestValidation: false } }; } });
    assert.deepEqual(await x.daemon.tick(), { attemptId: 'a-1', outcome: 'stopped', code: 'host_rejected' }, name);
    assert.equal(x.server.submissions.size, 0, name);
  }
  const dropped = setup(t, [s.origin], { stage: 'repair', baseline, hostFn: async (_w, c) => { await c.browser!.run({ steps: [{ op: 'goto', path: '/' }, { op: 'expectVisible', id: 'other', selector: '#go' }] }); return { kind: 'candidate', payload: { message: 'm', requestValidation: false } }; } });
  assert.equal((await dropped.daemon.tick() as any).outcome, 'stopped'); assert.equal(dropped.server.submissions.size, 0, 'dropping the baseline assertion is lowering');
  const none = setup(t, [s.origin], { stage: 'repair', hostFn: async (_w, c) => { await c.browser!.run({ steps: [{ op: 'goto', path: '/' }] }); return { kind: 'candidate', payload: { message: 'm', requestValidation: false } }; } });
  assert.equal((await none.daemon.tick() as any).outcome, 'stopped', 'repair without a server baseline fails closed');
});

test('a trial never submits formal evidence; non-trial stages and managed claims pass through untouched', { skip }, async t => {
  const s = await shop(t);
  const ev = setup(t, [s.origin], { hostFn: async (_w, c) => { await c.browser!.run({ steps: [{ op: 'goto', path: '/' }] }); return { kind: 'evidence', payload: { status: 'passed' } }; } });
  assert.equal((await ev.daemon.tick() as any).outcome, 'stopped'); assert.equal(ev.server.submissions.size, 0);
  const val = setup(t, [s.origin], { stage: 'validate', hostFn: async () => ({ kind: 'candidate', payload: { message: 'm', requestValidation: false } }) });
  assert.equal((await val.daemon.tick() as any).outcome, 'submitted');
  assert.deepEqual(val.seen, [{ browser: false }]); assert.equal(submitted(val.server).output.trial, undefined);
});

test('TrialExecution frees its seat when disposed without finishing', { skip }, async t => {
  const s = await shop(t), x = setup(t, [s.origin]);
  const claim = (await import('../bridge-api.js')).parseClaim(x.server.claims[0]);
  const e = TrialExecution.open(claim, x.executor, new AbortController().signal);
  assert.equal(x.executor.seats.busy, 1);
  await e.dispose(); assert.equal(x.executor.seats.busy, 0);
  void readdirSync;
});

test('same plan, two paths: one local batch (delegated) vs one platform tool call per step (stepwise stand-in for managed): same outcome, round trips differ', { skip }, async t => {
  const s = await shop(t);
  const steps: Step[] = [{ op: 'goto', path: '/' }, { op: 'fill', selector: '#q', value: 'z' }, { op: 'click', selector: '#go' }, { op: 'expectText', id: 'out', selector: '#out', text: 'done:z' }, { op: 'click', selector: '#next' }, { op: 'expectUrl', id: 'url', path: '/next' }];
  const local = setup(t, [s.origin], { hostFn: async (_w, c) => { await c.browser!.run({ steps }); return { kind: 'candidate', payload: { message: 'm', requestValidation: false } }; } });
  await local.daemon.tick();
  const stepwise = setup(t, [s.origin], { tools: ['read_draft', 'browser_navigate'], budget: { maxToolCalls: 20 }, hostFn: async (_w, c) => {
    for (const step of steps) { await c.callTool('browser_navigate', {}); await c.browser!.run({ steps: [step] }); } // one platform round trip per action
    return { kind: 'candidate', payload: { message: 'm', requestValidation: false } }; } });
  await stepwise.daemon.tick();
  const a = submitted(local.server).output.trial, b = submitted(stepwise.server).output.trial;
  assert.deepEqual(a.assertions.map((x: any) => [x.id, x.fingerprint, x.status]), b.assertions.map((x: any) => [x.id, x.fingerprint, x.status]));
  assert.equal(a.counters.platformBrowserToolCalls, 0); assert.equal(toolCalls(local.server).length, 0);
  assert.equal(b.counters.platformBrowserToolCalls, steps.length); assert.equal(toolCalls(stepwise.server).length, steps.length);
});

test('a script trial can run a real Playwright script locally; the trial report records its tests and expects and stays unpublishable', { skip, timeout: 60000 }, async t => {
  const s = await shop(t);
  const script = `import { test, expect } from '@playwright/test';\ntest('shop heading', async ({ page }) => { await page.goto('/'); await expect(page.locator('#t')).toHaveText('Shop'); await expect(page.locator('#out')).toHaveText('x', { timeout: 500 }); });`;
  const x = setup(t, [s.origin], { hostFn: async (_w, c) => { const r: any = await c.browser!.runScript!({ script }); assert.equal(r.status, 'failed'); return { kind: 'candidate', payload: { message: 'ok', requestValidation: false } }; } });
  assert.deepEqual(await x.daemon.tick(), { attemptId: 'a-1', outcome: 'submitted' });
  const trial = submitted(x.server).candidate?.trial ?? submitted(x.server).trial ?? JSON.parse(JSON.stringify(submitted(x.server))).output?.trial;
  assert.ok(trial, JSON.stringify(submitted(x.server)).slice(0, 300));
  assert.equal(trial.publishable, false); assert.equal(trial.status, 'failed'); assert.equal(trial.browser.closed, true); assert.ok(trial.browser.version);
  assert.deepEqual(trial.assertions.map((a: any) => [a.id, a.status]), [['t1.a1', 'passed'], ['t1.a2', 'failed']]);
  assert.equal(trial.steps.length, 1); assert.equal(trial.counters.planBatches, 1);
});
