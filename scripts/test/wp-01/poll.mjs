// Run ConversationPlan's actual effect callback with a virtual foreground clock.
import { readFileSync } from 'node:fs';
import { stripTypeScriptTypes } from 'node:module';
import { runInNewContext } from 'node:vm';
import assert from 'node:assert/strict';
import * as plan from '../../../apps/web/src/plan.ts';
import { isActiveRun } from '../../../apps/web/src/types.ts';

const src = readFileSync(new URL('../../../apps/web/src/ConversationPlan.tsx', import.meta.url), 'utf8');
function section(from, to) {
  const start = src.indexOf(from), end = src.indexOf(to, start);
  assert.ok(start >= 0 && end > start && start === src.lastIndexOf(from) && end === src.lastIndexOf(to));
  return src.slice(start, end);
}
const code = section('async function readPlan(', 'type Action =') +
  section('async function poll()', 'void poll();') + 'poll';
const noop = () => {};
let now = 0, next, idle = 0, active = 0;
const poll = runInNewContext(stripTypeScriptTypes(code), {
  ...plan, isActiveRun, api: {
    async getPlan(testId, editingSessionId) {
      const running = now >= 300000;
      if (running) active++; else idle++;
      return { id: 'p', testId, editingSessionId, status: running ? 'running' : 'draft',
        stages: [], revision: 1, baseRevision: 1, contextRevision: 0 };
    },
  },
  testId: 't', id: 's', workspaceId: 'w', signal: new AbortController().signal,
  draft: { revision: 1 }, contextRevision: 0, last: {}, mutation: {}, refresh: { current: noop },
  setPrevious: noop, setChecked: noop, setSnapshot: noop, setFresh: noop,
  setProblem(error) { assert.equal(error, undefined); },
  setTimeout(fn, delay) { assert.ok(delay > 0); next = { fn, at: now + delay }; },
});
next = { fn: poll, at: 0 };
while (next.at < 600000) {
  now = next.at;
  const current = next;
  await current.fn();
  assert.notEqual(next, current);
}
console.log(JSON.stringify({ idle, active, repeatGets: idle + active - 1 }));
