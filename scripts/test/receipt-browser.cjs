// TestWebReceiptLatency supplies an isolated loopback fixture over stdin.
const { chromium } = require('../../runtimes/worker/node_modules/playwright');
const { buildSync } = require('../../apps/web/node_modules/esbuild');
const assert = require('node:assert/strict');
const { origin, token, targets } = JSON.parse(require('node:fs').readFileSync(0, 'utf8'));

async function measure(page) {
  const slow = targets.pop();
  const samples = await page.evaluate(async targets => {
    const api = whippet.createHttpApi('/api');
    const results = [];
    const completed = [];
    for (const t of targets) {
      for (const kind of ['tests', 'workspaces']) {
        const test = kind === 'tests';
        const target = test ? t.Session : t.Workspace;
        let notify;
        const accepted = new Promise(resolve => { notify = resolve; });
        const stop = api.watchMessage(target, progress => {
          if (progress?.cancel) notify(performance.now());
        });
        const start = performance.now();
        const sent = test ? api.sendMessage(t.Test, t.Session, '請驗證購物車金額', t.Draft)
          : api.sendWorkspaceMessage(t.Workspace, { revision: t.Revision, contextRevision: 0, content: '請設定測試網站' });
        completed.push(sent);
        const end = await Promise.race([accepted, sent.then(() => { throw Error('no pending receipt'); })]);
        results.push({ kind, ms: end - start });
        stop();
      }
    }
    const runs = await Promise.all(completed);
    if (new Set(runs.map(r => r.run.id)).size !== 60) throw Error('Run count mismatch');
    return results;
  }, targets);
  for (const kind of ['tests', 'workspaces']) {
    const times = samples.filter(x => x.kind === kind).map(x => x.ms).sort((a,b) => a-b);
    assert.equal(times.length, 30);
    const p95 = times[Math.ceil(times.length * .95) - 1];
    console.log(JSON.stringify({ kind, times, p95 }));
    assert.ok(p95 <= 2000);
  }

  // The server commits the POST, but the client sees a lost reply and a
  // transient lookup miss. It must replay the same key and body only once.
  const post = origin + '/api/tests/' + slow.Test + '/messages';
  const keys = [], bodies = [];
  const lookup = origin + '/api/workspaces/' + slow.Workspace + '/message-requests/*';
  await page.route(lookup, route => route.fulfill({ status: 404, json: { error: { code: 'not_found' } } }), { times: 1 });
  await page.route(post, async route => {
    keys.push(route.request().headers()['idempotency-key']);
    bodies.push(route.request().postData());
    if (keys.length === 1) {
      const response = await route.fetch();
      assert.equal(response.status(), 202);
      return route.abort();
    }
    return route.continue();
  });
  const start = Date.now();
  await page.evaluate(async t => {
    const api = whippet.createHttpApi('/api');
    await new Promise((resolve, reject) => {
      api.watchMessage(t.Session, progress => { if (progress?.cancel) resolve(); });
      api.sendMessage(t.Test, t.Session, '請驗證慢速判定', t.Draft).catch(reject);
    });
  }, slow);
  assert.ok(keys[0]);
  assert.deepEqual(keys, [keys[0], keys[0]]);
  assert.equal(bodies[0], bodies[1]);
  await page.reload();
  const progress = await page.evaluate(async t => {
    const api = whippet.createHttpApi('/api');
    return new Promise((resolve, reject) => {
      api.watchMessage(t.Session, progress => { if (progress?.refresh) resolve(progress.text); });
      api.getConversationPage(t.Test, t.Session).catch(reject);
    });
  }, slow);
  assert.ok(progress.includes(keys[0]));
  assert.equal(keys.length, 2);
  const receipt = await page.evaluate(async path => (await fetch(path)).json(), lookup.replace('*', keys[0]));
  assert.equal(receipt.state, 'failed');
  assert.equal(receipt.runId, null);
  assert.ok(Date.now() - start >= 15000);
  console.log(JSON.stringify({ elapsedMs: Date.now() - start, reloaded: true, replayed: true, receipt }));
}

(async () => {
  const bundle = buildSync({ entryPoints: [require.resolve('../../apps/web/src/api.ts')],
    bundle: true, write: false, globalName: 'whippet', format: 'iife' });
  const browser = await chromium.launch();
  try {
    const page = await browser.newPage({ extraHTTPHeaders: { 'X-Whippet-Admin-Token': token } });
    await page.addInitScript({ content: bundle.outputFiles[0].text + "\nglobalThis.whippet = whippet;" });
    await page.goto(origin);
    await measure(page);
  } finally { await browser.close(); }
})().catch(err => { console.error(err); process.exitCode = 1; });
