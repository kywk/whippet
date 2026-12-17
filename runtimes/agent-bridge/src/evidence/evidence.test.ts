import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { mkdirSync, mkdtempSync, rmSync } from 'node:fs';
import { createServer, type Server } from 'node:http';
import type { AddressInfo } from 'node:net';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test, { type TestContext } from 'node:test';
import { BridgeAPI } from '../bridge-api.js';
import { BASE, FakeServer, claimBody, privateDir } from '../bridge-fixture.js';
import { BridgeDaemon } from '../daemon.js';
import { BridgeJournal } from '../journal.js';
import { loadChromium } from '../probe/chromium.js';
import { workerDir } from '../resident.js';
import { SeatPool, type ExecutorOptions } from '../executor/index.js';
import { createEvidenceCollector } from './index.js';

const pw = loadChromium(workerDir());
const skip = pw ? false : 'playwright-core not installed';
const env = { playwright: '1.55.0', browsers: [{ name: 'chromium', build: '1' }] };
const sha = (s: string) => createHash('sha256').update(s).digest('hex');

async function site(t: TestContext) {
  const hits: string[] = [];
  const s: Server = createServer((req, res) => { hits.push(req.url ?? ''); res.writeHead(200, { 'content-type': 'text/html' }); res.end('<h1>Shop</h1><p id=t>total</p>'); });
  await new Promise<void>(r => s.listen(0, '127.0.0.1', r));
  t.after(() => { s.closeAllConnections(); s.close(); });
  return { origin: `http://127.0.0.1:${(s.address() as AddressInfo).port}`, hits };
}
const PLAN = (text = 'Shop') => JSON.stringify({ steps: [{ op: 'goto', path: '/' }, { op: 'expectVisible', id: 'total', selector: '#t' }, { op: 'expectText', id: 'title', selector: 'h1', text }] });

function setup(t: TestContext, origin: string, over: { script?: string; task?: Record<string, any>; lease?: Record<string, any>; scope?: Record<string, any>; seats?: SeatPool } = {}) {
  const server = new FakeServer(), dir = privateDir(t), root = mkdtempSync(join(tmpdir(), 'ev-root-')); mkdirSync(join(root, 'shop'));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const journal = new BridgeJournal(join(dir, 'journal.json')); journal.open(); t.after(() => journal.close());
  const api = new BridgeAPI({ baseURL: BASE, fetcher: server.fetcher }, server.credential);
  let daemon!: BridgeDaemon;
  const executor: ExecutorOptions = { roots: { qa: root }, launcher: pw?.launcher, seats: over.seats ?? new SeatPool(1), currentEnvironmentHash: () => daemon.checkInBody([]).environmentHash };
  daemon = new BridgeDaemon({ api, journal, routes: {}, hosts: [], instanceId: 'bridge-1', version: 't', env, heartbeatMs: 20,
    evidence: createEvidenceCollector({ executor, playwrightVersion: () => '1.55.0' }) });
  const envHash = daemon.checkInBody([]).environmentHash, script = over.script ?? PLAN();
  const expected = [{ id: 'main', assertions: ['title', 'total'] }];
  server.claims.push(claimBody({ lease: { stage: 'validate', scopeRevision: 5, policyRevision: 3, environmentHash: envHash, challenge: 'c1.abc', allowedTools: [], ...(over.lease ?? {}) },
    task: { kind: 'validation', runId: 'run-1', revision: 4, scriptKind: 'plan', sealedScript: script, files: null, bundleHash: sha(script), scriptHash: sha(script), expectedTests: expected, independent: true,
      challenge: 'c1.abc', environmentHash: envHash, timeoutMs: 30000,
      executionScope: { stage: 'validate', origins: [origin], directory: { mode: 'existing', rootId: 'qa', relativePath: 'shop', access: 'read' }, scopeRevision: 5, policyRevision: 3, ...(over.scope ?? {}) }, ...(over.task ?? {}) } }));
  return { server, daemon, executor };
}
const submission = (server: FakeServer) => [...server.submissions.values()][0];

test('real Chromium runs the sealed script and the Bridge itself writes the evidence and its report', { skip }, async t => {
  const s = await site(t), x = setup(t, s.origin);
  assert.deepEqual(await x.daemon.tick(), { attemptId: 'a-1', outcome: 'submitted' });
  const body = submission(x.server), ev = body.evidence;
  assert.equal(body.kind, 'evidence'); assert.equal(body.output, undefined);
  assert.equal(ev.stage, 'validate'); assert.equal(ev.status, 'passed'); assert.equal(ev.challenge, 'c1.abc'); assert.equal(ev.revision, 4);
  assert.equal(ev.browser, 'chromium'); assert.ok(ev.browserVersion); assert.equal(ev.playwright, '1.55.0');
  assert.equal(ev.bundleHash, 'sha256:' + sha(PLAN())); assert.equal(ev.scopeRevision, 5); assert.equal(ev.policyRevision, 3);
  assert.deepEqual(ev.tests, [{ id: 'main', status: 'passed', assertions: [{ id: 'title', status: 'passed' }, { id: 'total', status: 'passed' }] }]);
  assert.equal(ev.artifacts.length, 1); assert.equal(ev.artifacts[0].kind, 'report'); assert.match(ev.artifacts[0].sha256, /^sha256:[0-9a-f]{64}$/);
  const upload = x.server.calls.find(c => /\/artifacts\/report/.test(c.path));
  assert.ok(upload, 'the report was uploaded before the submit');
  assert.ok(s.hits.includes('/'));
  assert.equal(x.executor.seats.busy, 0, 'seat released');
  assert.equal(x.server.calls.filter(c => /\/tool$/.test(c.path)).length, 0, 'no platform tool involved');
});

test('a failing assertion yields failed evidence with the later assertion skipped, never passed', { skip }, async t => {
  const s = await site(t), script = JSON.stringify({ steps: [{ op: 'goto', path: '/' }, { op: 'expectText', id: 'title', selector: 'h1', text: 'Nope' }, { op: 'expectVisible', id: 'total', selector: '#t' }] });
  const x = setup(t, s.origin, { script });
  await x.daemon.tick();
  const ev = submission(x.server).evidence;
  assert.equal(ev.status, 'failed');
  assert.deepEqual(ev.tests[0].assertions, [{ id: 'title', status: 'failed' }, { id: 'total', status: 'skipped' }]);
});

for (const [name, over, extra] of [
  ['environment drift', { lease: { environmentHash: 'sha256:other' }, task: { environmentHash: 'sha256:other' } }, ''],
  ['script digest differs from the sealed hash', { task: { scriptHash: 'a'.repeat(64), bundleHash: 'a'.repeat(64) } }, ''],
  ['a Playwright bundle (not runnable by the plan collector)', { task: { scriptKind: 'playwright', independent: false, expectedTests: [] } }, ''],
  ['whippet expectation does not match the script', { task: { expectedTests: [{ id: 'main', assertions: ['title'] }] } }, ''],
  ['task challenge differs from the lease', { task: { challenge: 'c1.other' } }, ''],
  ['scope revision differs from the lease', { scope: { scopeRevision: 9 } }, ''],
  ['multi-file bundle', { task: { files: [{ path: 'a.ts' }] } }, ''],
  ['no origin in scope', { scope: { origins: [] } }, ''],
  ['seat taken', { seats: (() => { const p = new SeatPool(1); p.acquire('other'); return p; })() }, ''],
] as const) {
  test(`refused before a browser starts: ${name}`, { skip }, async t => {
    const s = await site(t), x = setup(t, s.origin, over as any);
    const r = await x.daemon.tick() as any;
    assert.equal(r.outcome, 'stopped'); assert.equal(r.code, 'host_rejected');
    assert.equal(x.server.submissions.size, 0, 'nothing submitted');
    assert.equal(s.hits.length, 0, 'the site was never contacted');
  });
}

test('cancellation during validation submits nothing and closes the browser', { skip }, async t => {
  const s = await site(t);
  const script = JSON.stringify({ steps: [{ op: 'goto', path: '/' }, { op: 'wait', ms: 5000 }, { op: 'expectVisible', id: 'total', selector: '#t' }, { op: 'expectText', id: 'title', selector: 'h1', text: 'Shop' }] });
  const x = setup(t, s.origin, { script });
  x.server.cancelFromBeat = 3;
  const r = await x.daemon.tick() as any;
  assert.equal(r.outcome, 'stopped');
  assert.equal(x.server.submissions.size, 0);
  assert.equal(x.executor.seats.busy, 0);
});
