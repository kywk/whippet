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
    window.settle = ([index, status, projectId]) => act(async () => {
      const call = calls.at(index);
      if (typeof status === 'number') call.reject(new ApiError('failure', 'TEST', status));
      else call.resolve(status && { workspaceId: call.workspace, status, projectId, aliases: [] });
    });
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
  await settle('available', 'checked');
  await click('永久封存子案');
  assert.deepEqual((await calls()).map(c => [c.method, c.workspace, ...c.args]), [
    ['get', 'A'], ['reconcile', 'A'], ['archive', 'A', 'checked', 'confirmed'],
  ]);
  await settle('archived', 'checked');
  assert.match(await text(), /已封存/);
} finally {
  await browser.close();
}
