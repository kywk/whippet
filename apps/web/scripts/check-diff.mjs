import assert from 'node:assert/strict';
import { loadModule } from './load-module.mjs';

const { diffLines, collapseDiff, diffStat } = await loadModule('../src/diff.ts');

function verify(before, after, added, removed) {
  const result = diffLines(before, after);
  assert.ok(result);
  assert.deepEqual(diffStat(result), { added, removed });
  for (const [side, source] of [['before', before], ['after', after]]) {
    const rows = result.filter(line => line[side] !== undefined);
    assert.deepEqual(rows.map(line => line[side]), rows.map((_, i) => i + 1));
    assert.equal(rows.map(line => line.text).join('\n'), source);
  }
  return result;
}

verify('', '', 0, 0);
verify('a\nb', 'x\na\nb', 1, 0);
verify('a\nb\n', 'a\nb', 0, 1);
verify('a\na\nb', 'a\nb\nb', 1, 1);
verify('a\nb\nc\na', 'a\nc\nb\na', 1, 1);
verify('登入\n確認\n登出', '登入\n登出', 0, 1);
const rows = Array.from({ length: 3000 }, (_, i) => String(i));
const source = rows.join('\n');
rows[1500] = '替換';
const patch = verify(source, rows.join('\n'), 1, 1);
assert.equal(collapseDiff(patch).length, 8);
assert.equal(diffLines('a\nb', 'c\nd', 3), undefined);
assert.equal(diffLines('\n'.repeat(20000), ''), undefined);
console.log('PASS line numbers, reconstruction, insertion, deletion, duplicates, long scripts and fallback');
