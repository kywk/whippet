import assert from 'node:assert/strict';
import { chmodSync, mkdirSync, mkdtempSync, readdirSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import { createServer, type Server } from 'node:http';
import type { AddressInfo } from 'node:net';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test, { type TestContext } from 'node:test';
import { workerDir } from '../resident.js';
import { launchBrowser, closeBrowser, loadChromium } from './chromium.js';
import { probeDirectory, validRelativePath } from './directory.js';
import { answerProbes, runProbe, type ProbeOptions } from './runner.js';
import type { ProbeChallenge } from './types.js';

const pw = loadChromium(workerDir());
const realBrowser = test('real chromium is available', { skip: pw ? false : 'playwright-core not installed' }, async () => {
  const { browser, facts } = await launchBrowser(pw!.launcher);
  assert.equal(facts.launched, true); assert.match(facts.version, /^\d+\./);
  await closeBrowser(browser, facts); assert.equal(facts.closed, true);
});
void realBrowser;

function tmp(t: TestContext) { const d = mkdtempSync(join(tmpdir(), 'probe-test-')); t.after(() => { try { chmodSync(join(d, 'locked'), 0o700); } catch { /* none */ } rmSync(d, { recursive: true, force: true }); }); return d; }
const dir = (over: object = {}) => ({ mode: 'existing' as const, rootId: 'qa', relativePath: 'shop', access: 'read' as const, ...over });

test('relative path validation mirrors the server', () => {
  for (const ok of ['', 'shop', 'a/b']) assert.equal(validRelativePath(ok), true, ok);
  for (const bad of ['/etc', '../x', 'a/../b', './a', 'a//b', 'a\\b', 'C:x', '~/x', 'a\u0000b']) assert.equal(validRelativePath(bad), false, bad);
});

test('directory: read-only is read without any write; read_write writes one test file and removes it', t => {
  const root = tmp(t), shop = join(root, 'shop'); mkdirSync(shop); writeFileSync(join(shop, 'keep.txt'), 'x');
  const ro = probeDirectory(dir(), { qa: root });
  assert.deepEqual([ro.rootRegistered, ro.exists, ro.readable, ro.writeAttempted, ro.writable, ro.escaped], [true, true, true, false, false, false]);
  assert.deepEqual(readdirSync(shop), ['keep.txt']);
  const rw = probeDirectory(dir({ access: 'read_write' }), { qa: root });
  assert.deepEqual([rw.writeAttempted, rw.writable, rw.cleaned], [true, true, true]);
  assert.deepEqual(readdirSync(shop), ['keep.txt']);        // test file recovered, existing content untouched
  assert.equal(JSON.stringify(rw).includes('keep.txt'), false);
});

test('directory: wrong root, traversal, link escape, missing and unwritable are all refused', t => {
  const root = tmp(t), outside = tmp(t); mkdirSync(join(root, 'shop')); writeFileSync(join(outside, 'secret.txt'), 's');
  symlinkSync(outside, join(root, 'link'));
  symlinkSync(outside, join(root, 'shop', 'inner-link'));
  assert.equal(probeDirectory(dir({ rootId: 'nope' }), { qa: root }).rootRegistered, false);
  const trav = probeDirectory(dir({ relativePath: '../' + outside.split('/').pop() }), { qa: root });
  assert.equal(trav.escaped, true); assert.equal(trav.readable, false); assert.equal(trav.writeAttempted, false);
  for (const rel of ['link', 'shop/inner-link']) {
    const f = probeDirectory(dir({ relativePath: rel, access: 'read_write' }), { qa: root });
    assert.equal(f.escaped, true, rel); assert.equal(f.writeAttempted, false, rel);
  }
  assert.deepEqual(readdirSync(outside), ['secret.txt']);   // nothing was written outside the root
  assert.equal(probeDirectory(dir({ relativePath: 'missing' }), { qa: root }).exists, false);
  const locked = join(root, 'locked'); mkdirSync(locked); chmodSync(locked, 0o500);
  t.after(() => { try { chmodSync(locked, 0o700); } catch { /* already removed */ } });
  if (process.getuid?.() !== 0) assert.equal(probeDirectory(dir({ relativePath: 'locked', access: 'read_write' }), { qa: root }).writable, false);
});

test('directory: isolated temp dir is writable and removed afterwards', t => {
  const base = tmp(t);
  const f = probeDirectory({ mode: 'isolated', access: 'read_write' }, {}, base);
  assert.deepEqual([f.exists, f.readable, f.writable, f.cleaned], [true, true, true, true]);
  assert.deepEqual(readdirSync(base), []);
});

// ---- real Chromium against local sites ----
async function listen(handler: Parameters<typeof createServer>[1]): Promise<{ server: Server; origin: string }> {
  const server = createServer(handler);
  await new Promise<void>(r => server.listen(0, '127.0.0.1', r));
  return { server, origin: `http://127.0.0.1:${(server.address() as AddressInfo).port}` };
}
const skip = pw ? false : 'playwright-core not installed';

test('runProbe with real Chromium: pass, marker, redirect out, unapproved reply', { skip }, async t => {
  const idp = await listen((_q, r) => { r.end('<title>IdP</title>idp login'); });
  const shop = await listen((q, r) => {
    if (q.url === '/health') { r.setHeader('content-type', 'text/html'); return void r.end('<title>Whippet Shop</title><body>ok <img src="' + idp.origin + '/pixel.png"></body>'); }
    if (q.url === '/same') { r.writeHead(302, { location: '/health' }); return void r.end(); }
    if (q.url === '/login') { r.writeHead(302, { location: idp.origin + '/sso' }); return void r.end(); }
    if (q.url === '/down') { r.writeHead(503); return void r.end('busy'); }
    r.end('<title>Home</title>home');
  });
  t.after(() => { shop.server.close(); idp.server.close(); });
  const root = tmp(t); mkdirSync(join(root, 'shop'));
  const base: ProbeOptions = { roots: { qa: root }, launcher: pw!.launcher, playwright: pw!.playwright, bridgeVersion: '0.2.0' };
  const mk = (sites: ProbeChallenge['sites'], over: Partial<ProbeChallenge> = {}): ProbeChallenge => ({ probeId: 'p1', workspaceId: 'w', challenge: 'c'.repeat(43), expiresAt: new Date(Date.now() + 60000).toISOString(),
    environmentHash: 'sha256:e1', scopeRevision: 3, policyRevision: 1, directory: dir(), sites, ...over });
  const site = (path: string, extra: object = {}) => ({ origin: shop.origin, path, loginDependent: false, ...extra });

  const ok = (await runProbe(mk([site('/health', { marker: 'Whippet Shop' }), site('/same', { marker: 'Whippet Shop' })].slice(0, 1)), 'sha256:e1', base))!;
  assert.equal(ok.browser.launched, true); assert.equal(ok.browser.closed, true);
  assert.equal(ok.sites[0]!.finalOrigin, shop.origin); assert.equal(ok.sites[0]!.status, 200);
  assert.equal(ok.sites[0]!.markerFound, true); assert.equal(ok.sites[0]!.redirectedOut, false);
  assert.deepEqual(Object.keys(ok).sort(), ['browser', 'challenge', 'directory', 'durationMs', 'environmentHash', 'scopeRevision', 'sites', 'versions']);
  assert.equal(JSON.stringify(ok).includes('Whippet Shop'), false);   // page text never leaves the host
  if (process.env.WRITE_PROBE_SAMPLE) writeFileSync(process.env.WRITE_PROBE_SAMPLE, JSON.stringify({ ...ok, durationMs: 1200, sites: [{ ...ok.sites[0]!, origin: 'https://shop.example.test', finalOrigin: 'https://shop.example.test' }], versions: { ...ok.versions, node: 'v22' } }, null, 1) + '\n');

  const same = (await runProbe(mk([site('/same', { marker: 'Whippet Shop' })]), 'sha256:e1', base))!;
  assert.equal(same.sites[0]!.redirectedOut, false); assert.equal(same.sites[0]!.markerFound, true);   // same-origin redirect is fine

  const out = (await runProbe(mk([site('/login', { loginDependent: true })]), 'sha256:e1', base))!;
  assert.equal(out.sites[0]!.redirectedOut, true); assert.equal(out.sites[0]!.finalOrigin, idp.origin);  // stopped at the border

  const miss = (await runProbe(mk([site('/health', { marker: 'Other Shop' })]), 'sha256:e1', base))!;
  assert.equal(miss.sites[0]!.markerChecked, true); assert.equal(miss.sites[0]!.markerFound, false);
  assert.equal((await runProbe(mk([site('/down')]), 'sha256:e1', base))!.sites[0]!.status, 503);
  const refused = (await runProbe(mk([{ origin: 'http://127.0.0.1:9', path: '/', loginDependent: false }]), 'sha256:e1', base))!;
  assert.equal(refused.sites[0]!.status, 0);

  // stale / drifted / foreign challenges are not answered at all
  assert.equal(await runProbe(mk([site('/health')]), 'sha256:CHANGED', base), undefined);
  assert.equal(await runProbe(mk([site('/health')], { expiresAt: new Date(Date.now() - 1000).toISOString() }), 'sha256:e1', base), undefined);
  // injected site descriptions that are not plain origin + path are rejected before any navigation
  const bad = (await runProbe(mk([{ origin: shop.origin, path: '//evil.test/x', loginDependent: false }]), 'sha256:e1', base))!;
  assert.equal(bad.sites[0]!.reason, 'invalid_site');
});

test('browser missing: launcher absent or Chromium not installed is reported by code only', async () => {
  const none = await launchBrowser(undefined);
  assert.deepEqual([none.facts.launched, none.facts.reason], [false, 'playwright_missing']);
  const missing = await launchBrowser({ launch: async () => { throw new Error("browserType.launch: Executable doesn't exist at /Users/me/secret/path"); } });
  assert.deepEqual([missing.facts.launched, missing.facts.reason], [false, 'chromium_not_installed']);
  assert.equal(JSON.stringify(missing.facts).includes('/Users'), false);
  const r = (await runProbe({ probeId: 'p', workspaceId: 'w', challenge: 'x', expiresAt: new Date(Date.now() + 5000).toISOString(), environmentHash: 'h', scopeRevision: 1, policyRevision: 1,
    directory: { mode: 'isolated', access: 'read_write' }, sites: [{ origin: 'http://127.0.0.1:1', path: '/', loginDependent: false }] }, 'h',
    { roots: {}, launcher: { launch: async () => { throw new Error('boom'); } }, playwright: '', bridgeVersion: '0' }))!;
  assert.equal(r.browser.launched, false); assert.equal(r.sites[0]!.reason, 'browser_unavailable');
});

test('answerProbes answers each challenge once and never throws on submit failure', async () => {
  const sent: string[] = [];
  const c = { probeId: 'p9', workspaceId: 'w', challenge: 'x', expiresAt: new Date(Date.now() + 5000).toISOString(), environmentHash: 'h', scopeRevision: 1, policyRevision: 1,
    directory: { mode: 'isolated', access: 'read_write' }, sites: [] };
  const o: ProbeOptions = { roots: {}, launcher: undefined, playwright: '', bridgeVersion: '0' };
  const done = new Set<string>();
  assert.equal(await answerProbes([c, 'junk', { probeId: 1 }], 'h', o, async id => { sent.push(id); }, done), 1);
  assert.equal(await answerProbes([c], 'h', o, async id => { sent.push(id); }, done), 0);   // same challenge is not answered twice
  assert.deepEqual(sent, ['p9']);
  assert.equal(await answerProbes([{ ...c, probeId: 'p10' }], 'h', o, async () => { throw new Error('network'); }, done), 0);
});
