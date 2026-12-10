// Synthetic rendering check for Run-derived author state.
import { mkdtemp, rm } from 'node:fs/promises';
import path from 'node:path';
import { pathToFileURL, fileURLToPath } from 'node:url';
import { build } from 'esbuild';

const scriptsDir = path.dirname(fileURLToPath(import.meta.url));
const buildDir = await mkdtemp('/private/tmp/whippet-m11-author-ui-');
const outfile = path.join(buildDir, 'check.cjs');
const source = `
  import assert from 'node:assert/strict';
  import React from 'react';
  import { renderToStaticMarkup } from 'react-dom/server';
  import { AuthorLiveStatus, trailFromRuns } from '../src/trail.tsx';
  import { RunHistory } from '../src/RunHistory.tsx';

  const waiting = renderToStaticMarkup(React.createElement(AuthorLiveStatus, {
    run: { id: 'run-fixture', testId: 'test-fixture', kind: 'author', status: 'queued', authorEngine: 'external', createdAt: '2026-11-14T00:00:00Z' },
  }));
  assert.match(waiting, /等待外部 Agent 接單/);
  assert.doesNotMatch(waiting, /Worker 啟動/);
  const working = renderToStaticMarkup(React.createElement(AuthorLiveStatus, {
    run: { id: 'run-fixture', testId: 'test-fixture', kind: 'author', status: 'running', authorEngine: 'external', progressEvents: ['author:tool:1:update_draft:succeeded'], createdAt: '2026-11-14T00:00:00Z' },
  }));
  assert.match(working, /外部 Agent 正在處理/);
  assert.doesNotMatch(working, /自我試跑/);

  const trail = trailFromRuns([{ id: 'run-fixture', testId: 'test-fixture', editingSessionId: 'session-fixture', kind: 'author', authorMode: 'edit', status: 'succeeded', authorEngine: 'external', createdAt: '2026-11-14T00:00:00Z' }], { id: 'session-fixture', draftRevision: 2, latestTurnChangedDraft: true });
  assert.match(trail.stages[0].detail, /外部 Agent 已完成/);
  assert.doesNotMatch(trail.stages[0].detail, /試跑完成/);

  const history = renderToStaticMarkup(React.createElement(RunHistory, {
    api: {}, apiBase: '/api', group: 'editing', loading: false, polling: false,
    runs: [{ id: 'run-fixture', testId: 'test-fixture', kind: 'author', authorMode: 'edit', status: 'succeeded', authorEngine: 'external', createdAt: '2026-11-14T00:00:00Z' }],
    onRefresh() {}, onRun() {}, onWatch() {},
  }));
  assert.match(history, /完成/);
  const pendingHistory = renderToStaticMarkup(React.createElement(RunHistory, {
    api: {}, apiBase: '/api', group: 'editing', loading: false, polling: true,
    runs: [{ id: 'run-fixture', testId: 'test-fixture', kind: 'author', authorMode: 'edit', status: 'queued', authorEngine: 'external', createdAt: '2026-11-14T00:00:00Z' }],
    onRefresh() {}, onRun() {}, onWatch() {},
  }));
  assert.doesNotMatch(pendingHistory, /開始監看/);
`;

try {
  await build({
    stdin: { contents: source, resolveDir: scriptsDir, sourcefile: 'check-m11-author-ui.tsx', loader: 'tsx' },
    bundle: true,
    platform: 'node',
    format: 'cjs',
    outfile,
    logLevel: 'silent',
  });
  await import(pathToFileURL(outfile).href);
  console.log('M11 author UI synthetic checks passed');
} finally {
  await rm(buildDir, { recursive: true, force: true });
}
