// Run with apps/web and runtimes/worker dependencies installed. No server required.
import assert from 'node:assert/strict';
import { build } from 'esbuild';
import { chromium } from '../../../runtimes/worker/node_modules/playwright/index.mjs';

const bundle = await build({
  stdin: {
    resolveDir: import.meta.dirname,
    contents: `
      import { createElement, act } from 'react';
      import { createRoot } from 'react-dom/client';
      import { WorkspaceCorgiLink } from '../src/CorgiLink';
      import { ApiError } from '../src/api';
      window.fixture = { createElement, act, createRoot, WorkspaceCorgiLink, ApiError };
    `,
  },
  bundle: true, write: false, jsx: 'automatic', define: { 'import.meta.env': '{}' },
});
const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_EXECUTABLE });
try {
  const page = await browser.newPage();
  await page.clock.install({ time: new Date('2026-01-01T00:00:00Z') });
  await page.clock.pauseAt(new Date('2026-01-01T00:00:01Z'));
  await page.addScriptTag({ content: bundle.outputFiles[0].text });
  await page.evaluate(() => {
    window.IS_REACT_ACT_ENVIRONMENT = true;
    const { createElement, act, createRoot, WorkspaceCorgiLink, ApiError } = window.fixture;
    const root = createRoot(document.body.appendChild(document.createElement('main')));
    const calls = [];
    const start = Date.now();
    // Deliberately settle even after abort to exercise stale completions.
    function request(method, workspace, signal, ...args) {
      return new Promise((resolve, reject) => {
        calls.push({ method, workspace, signal, args, resolve, reject, at: Date.now() - start });
      });
    }
    const api = {
      getCorgiLink: (id, signal) => request('get', id, signal),
      reconcileCorgiLink: id => request('reconcile', id),
      archiveCorgiLink: (id, project, reason) => request('archive', id, undefined, project, reason),
    };
    window.prompt = () => '  confirmed  ';
    window.render = props => act(async () => root.render(createElement(WorkspaceCorgiLink,
      { api, workspaceId: 'A', active: true, canManage: true, refreshKey: 0, ...props })));
    window.clickButton = label => act(async () =>
      [...document.querySelectorAll('button')].find(button => button.textContent === label).click());
    window.settle = ([index, status, projectId, aliases = []]) => act(async () => {
      const call = calls.at(index);
      if (typeof status === 'number') call.reject(new ApiError('failure', 'TEST', status));
      else call.resolve(status && { workspaceId: call.workspace, status, projectId, aliases });
    });
    window.visible = show => act(async () => {
      Object.defineProperty(document, 'visibilityState', { configurable: true, value: show ? 'visible' : 'hidden' });
      document.dispatchEvent(new Event('visibilitychange'));
    });
    window.unmount = () => act(async () => root.unmount());
    window.historyOfCalls = () => calls.map(({ method, workspace, at, signal, args }) =>
      ({ method, workspace, at, aborted: signal?.aborted, args }));
  });
  const calls = () => page.evaluate(() => historyOfCalls());
  const render = (workspaceId, props) => page.evaluate(options => render(options), { workspaceId, ...props });
  const settle = (status, project, index = -1) => page.evaluate(args => settle(args), [index, status, project]);
  const click = label => page.evaluate(text => clickButton(text), label);
  const text = () => page.locator('main').textContent();

  await render('A', { active: false });
  assert.equal((await calls()).length, 0);
  await render('A');
  await settle('available', 'original');
  assert.match(await text(), /original/);
  await click('重新核對');
  await settle('available', 'accepted');
  assert.match(await text(), /accepted/);
  await settle('available', 'checked');
  await click('永久封存子案');
  assert.deepEqual((await calls()).map(c => [c.method, c.workspace, ...c.args]), [
    ['get', 'A'], ['reconcile', 'A'], ['get', 'A'], ['archive', 'A', 'checked', 'confirmed'],
  ]);
  await settle('archived', 'checked');
  assert.match(await text(), /已封存/);

  const tick = ms => page.clock.runFor(ms);
  const visible = show => page.evaluate(value => visible(value), show);
  const count = async () => (await calls()).length;
  const last = async () => (await calls()).at(-1);

  assert.equal((await last()).method, 'get');
  await settle('archived', 'checked');

  await render('paused-alias');
  await page.evaluate(() => settle([-1, 'partial', 'same-child', [
    { name: 'workspace-setup', available: true },
    { name: 'qa-author', available: false, reason: 'alias_paused' },
  ]]));
  assert.match(await text(), /qa-author：不可用（別名暫停，請稍後重新核對）/);
  await click('重新核對');
  await settle('available', 'same-child');
  await page.evaluate(() => settle([-1, 'available', 'same-child', [{ name: 'qa-author', available: true }]]));
  assert.match(await text(), /qa-author：可用/);
  assert.doesNotMatch(await text(), /別名暫停/);

  // The pending poll spans two intervals before we switch B → A → B.
  const slow = await count();
  await render('B');
  await settle('creating', 'slow');
  await tick(5000);
  await tick(12000);
  const timeline = (await calls()).slice(slow).map(c => c.at);
  await render('A');
  await render('B');
  await settle('available', 'current');
  await settle('creating', 'obsolete', slow + 1);
  await settle(503, null, -2);
  console.log({ timeline, retainedCurrent: (await text()).includes('current') });
  assert.deepEqual(timeline, [0, 5000]);
  assert.match(await text(), /current/);
  assert.doesNotMatch(await text(), /failure|obsolete/);
  assert.ok((await calls()).slice(slow + 1, slow + 3).every(c => c.aborted));
  await tick(5000);
  assert.equal(await count(), slow + 4);

  // An initial error needs manual retry. A poll error retains the last link.
  const retry = await count();
  await render('C');
  assert.equal(await text(), '');
  await settle(503);
  await click('重試');
  await settle('creating', 'retrying');
  await tick(5000);
  const pollStart = (await last()).at;
  await tick(12000);
  await settle(503);
  assert.match(await text(), /failure.*retrying/);
  await tick(4999);
  assert.equal(await count(), retry + 3);
  await tick(1);
  assert.equal((await last()).at, pollStart + 12000 + 5000);
  await settle(403);
  assert.doesNotMatch(await text(), /retrying|重新核對/);
  await tick(10000);
  assert.equal(await count(), retry + 4);

  // Hide once during a request and once during the five-second delay.
  const refresh = await count();
  await render('C', { refreshKey: 1 });
  await visible(false);
  assert.ok((await last()).aborted);
  await settle('creating', 'hidden');
  await tick(10000);
  assert.equal(await count(), refresh + 1);
  await visible(true);
  await settle('creating', 'visible');
  await visible(false);
  await tick(10000);
  assert.equal(await count(), refresh + 2);
  await visible(true);
  assert.equal(await count(), refresh + 3);

  // Both writes interrupt a poll. Only a GET may follow an ambiguous result.
  const writes = await count();
  await settle('creating', 'writing');
  await tick(5000);
  await click('重新核對');
  assert.ok((await calls()).at(-2).aborted);
  await settle('available', 'old', -2);
  await tick(12000);
  assert.equal(await count(), writes + 2);
  assert.match(await text(), /writing/);
  await settle(503);
  assert.equal((await last()).method, 'get');
  await settle('creating', 'verified');
  await tick(5000);
  await click('永久封存子案');
  assert.ok((await calls()).at(-2).aborted);
  await settle(503, null, -2);
  assert.doesNotMatch(await text(), /failure/);
  await tick(12000);
  assert.equal(await count(), writes + 5);
  await render('D');
  await settle('creating', 'new');
  await settle('archived', 'verified', -2);
  assert.match(await text(), /new/);
  assert.doesNotMatch(await text(), /verified/);
  assert.deepEqual((await calls()).slice(writes).filter(c => c.method !== 'get').map(c => c.method),
    ['reconcile', 'archive']);

  // Returning to the writing workspace waits for completion, then fetches once.
  const returning = await count();
  await click('重新核對');
  await render('E');
  await render('D');
  await tick(12000);
  assert.equal(await count(), returning + 2);
  await settle('archived', 'stale-write', -2);
  assert.equal(await count(), returning + 3);
  assert.equal((await last()).workspace, 'D');
  assert.equal((await last()).method, 'get');
  assert.equal(await text(), '');
  await render('D', { refreshKey: 2 });
  assert.ok((await calls()).at(-2).aborted);
  await settle('creating', 'final');
  await render('D', { active: false });
  await tick(10000);
  assert.equal(await count(), returning + 4);
  await render('D');
  await settle('creating', 'unmounting');
  await tick(5000);
  await page.evaluate(() => unmount());
  assert.ok((await last()).aborted);
  await settle('creating', 'late');
  await tick(10000);
  assert.equal(await count(), returning + 6);
} finally {
  await browser.close();
}
