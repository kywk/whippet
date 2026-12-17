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
const SPEC = (heading = 'Shop') => `import { test, expect } from '@playwright/test';
test('cart total', async ({ page }) => {
  await page.goto('/');
  await expect(page.locator('#t')).toBeVisible();
  await expect(page.getByRole('heading')).toHaveText('${heading}', { timeout: 1500 });
});
test('second', async ({ page }) => { await page.goto('/'); await expect(page.locator('#t')).toHaveText('total'); });`;
const FROZEN = [{ id: 't1', assertions: ['a1', 'a2'] }, { id: 't2', assertions: ['a1'] }];

function setup(t: TestContext, origin: string, over: { script?: string; files?: unknown; expected?: unknown; bundleHash?: string; lease?: Record<string, any>; task?: Record<string, any> } = {}) {
  const server = new FakeServer(), dir = privateDir(t), root = mkdtempSync(join(tmpdir(), 'pw-root-')); mkdirSync(join(root, 'shop'));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const journal = new BridgeJournal(join(dir, 'journal.json')); journal.open(); t.after(() => journal.close());
  const api = new BridgeAPI({ baseURL: BASE, fetcher: server.fetcher }, server.credential);
  let daemon!: BridgeDaemon;
  const executor: ExecutorOptions = { roots: { qa: root }, launcher: pw?.launcher, seats: new SeatPool(1), currentEnvironmentHash: () => daemon.checkInBody([]).environmentHash };
  daemon = new BridgeDaemon({ api, journal, routes: {}, hosts: [], instanceId: 'bridge-1', version: 't', env, heartbeatMs: 20,
    evidence: createEvidenceCollector({ executor, workerDir: workerDir(), playwrightVersion: () => '1.55.0' }) });
  const envHash = daemon.checkInBody([]).environmentHash, script = over.script ?? SPEC();
  server.claims.push(claimBody({ lease: { stage: 'validate', scopeRevision: 5, policyRevision: 3, environmentHash: envHash, challenge: 'c1.abc', allowedTools: [], ...(over.lease ?? {}) },
    task: { kind: 'validation', runId: 'run-1', revision: 4, scriptKind: 'playwright', sealedScript: script, files: over.files ?? null, bundleHash: over.bundleHash ?? sha(script), scriptHash: sha(script),
      expectedTests: over.expected ?? FROZEN, independent: true, challenge: 'c1.abc', environmentHash: envHash, timeoutMs: 30000,
      executionScope: { stage: 'validate', origins: [origin], directory: { mode: 'existing', rootId: 'qa', relativePath: 'shop', access: 'read' }, scopeRevision: 5, policyRevision: 3 }, ...(over.task ?? {}) } }));
  return { server, daemon };
}
const submission = (server: FakeServer) => [...server.submissions.values()][0];

test('a real Playwright TS bundle runs on the host and the evidence maps onto the frozen ids', { skip, timeout: 60000 }, async t => {
  const s = await site(t), x = setup(t, s.origin);
  assert.deepEqual(await x.daemon.tick(), { attemptId: 'a-1', outcome: 'submitted' });
  const ev = submission(x.server).evidence;
  assert.equal(ev.status, 'passed'); assert.equal(ev.stage, 'validate'); assert.equal(ev.bundleHash, 'sha256:' + sha(SPEC()));
  assert.deepEqual(ev.tests, [
    { id: 't1', status: 'passed', assertions: [{ id: 'a1', status: 'passed' }, { id: 'a2', status: 'passed' }] },
    { id: 't2', status: 'passed', assertions: [{ id: 'a1', status: 'passed' }] }]);
  assert.ok(s.hits.length > 0);
});

test('a real failing assertion is reported as failed with the later assertions skipped', { skip, timeout: 60000 }, async t => {
  const s = await site(t), script = SPEC('Something else');
  const x = setup(t, s.origin, { script, expected: [{ id: 't1', assertions: ['a1', 'a2'] }, { id: 't2', assertions: ['a1'] }] });
  assert.equal(((await x.daemon.tick()) as any).outcome, 'submitted');
  const ev = submission(x.server).evidence;
  assert.equal(ev.status, 'failed');
  assert.deepEqual(ev.tests[0], { id: 't1', status: 'failed', assertions: [{ id: 'a1', status: 'passed' }, { id: 'a2', status: 'failed' }] });
  assert.equal(ev.tests[1].status, 'passed');
});

test('more expect() calls than Whippet froze, a changed script digest or an unreachable origin are refused or fail, never invented', { skip, timeout: 60000 }, async t => {
  const s = await site(t);
  const few = setup(t, s.origin, { expected: [{ id: 't1', assertions: ['a1'] }, { id: 't2', assertions: ['a1'] }] });
  assert.equal(((await few.daemon.tick()) as any).outcome, 'stopped'); assert.equal(few.server.submissions.size, 0);
  const tampered = setup(t, s.origin, { task: { scriptHash: sha('other') } });
  assert.equal(((await tampered.daemon.tick()) as any).outcome, 'stopped'); assert.equal(tampered.server.submissions.size, 0);
  const out = setup(t, s.origin, { script: `import { test, expect } from '@playwright/test';\ntest('x', async ({ page }) => { await page.goto('http://example.invalid/'); await expect(page.locator('h1')).toBeVisible({ timeout: 500 }); });`, expected: [{ id: 't1', assertions: ['a1'] }] });
  assert.equal(((await out.daemon.tick()) as any).outcome, 'submitted');
  assert.equal(submission(out.server).evidence.status, 'failed');
});

test('a bundle with lib modules runs from its files', { skip, timeout: 60000 }, async t => {
  const s = await site(t);
  const entry = `import { test, expect } from '@playwright/test';\nimport { open } from '@lib/shop';\ntest('with module', async ({ page }) => { await open(page); await expect(page.locator('#t')).toBeVisible(); });`;
  const files = [{ path: 'tests/test.spec.ts', content: entry, origin: 'manual' }, { path: 'lib/shop.ts', content: `export async function open(page: any) { await page.goto('/'); }`, origin: 'manual' }];
  const x = setup(t, s.origin, { script: entry, files, expected: [{ id: 't1', assertions: ['a1'] }], bundleHash: 'a'.repeat(64) });
  assert.equal(((await x.daemon.tick()) as any).outcome, 'submitted');
  const ev = submission(x.server).evidence;
  assert.equal(ev.status, 'passed'); assert.equal(ev.bundleHash, 'sha256:' + 'a'.repeat(64));
});
