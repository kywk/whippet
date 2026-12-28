// Pure Web helpers. No browser or Server is needed.
import assert from 'node:assert/strict';
import test from 'node:test';
import { loadModule } from './load-module.mjs';

process.env.TZ = 'Asia/Taipei';
const { readWorkspaceRoute, workspaceHref } = await loadModule('../src/navigation.ts');
const { formatClock, formatDate, formatMinute, formatShortDate } = await loadModule('../src/time.ts');

// ICU separates the date and time with a locale-specific space.
const plain = value => value.replace(/\s/g, ' ');

test('workspace links round-trip and never read a site administration URL', () => {
  for (const route of [{ workspaceId: 'w1' }, { workspaceId: 'w1', view: 'archive' }, { workspaceId: 'w1', view: 'tests', testId: 't/1&x' }]) {
    const href = workspaceHref('/whippet/', '', route);
    assert.deepEqual(readWorkspaceRoute(new URL(href, 'http://localhost').search), route);
  }
  assert.equal(readWorkspaceRoute(''), undefined);
  assert.equal(readWorkspaceRoute('?admin=members&workspace=w1'), undefined);
  assert.deepEqual(readWorkspaceRoute('?workspace=w1&view=unknown'), { workspaceId: 'w1' });
  assert.deepEqual(readWorkspaceRoute('?workspace=w1&view=tests'), { workspaceId: 'w1' });
});

test('workspace links replace only their own parameters', () => {
  assert.equal(workspaceHref('/', '?embed=1&workspace=a&test=b', { workspaceId: 'c', view: 'members' }), '/?embed=1&workspace=c&view=members');
  assert.equal(workspaceHref('/', '?workspace=a&test=b&admin=roles'), '/');
});

test('all timestamps use one 24-hour clock, including midnight', () => {
  const midnight = '2026-12-21T16:05:09Z';
  assert.equal(plain(formatDate(midnight)), '2026/12/22 00:05:09');
  assert.equal(plain(formatMinute(midnight)), '2026/12/22 00:05');
  assert.equal(plain(formatShortDate(midnight)), '12/22 00:05');
  assert.equal(formatClock(midnight), '00:05:09');
  assert.equal(formatDate('not a date'), '時間未知');
  assert.equal(formatMinute(''), '時間未知');
  assert.equal(formatClock(), '');
});
