// Pure Web helpers. No browser or Server is needed.
import assert from 'node:assert/strict';
import { readFile, readdir } from 'node:fs/promises';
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

test('seeded versions without a validation, summary or editing session can be read', async () => {
  const { createHistoryApi } = await loadModule('../src/api/history.ts');
  const seed = { id: 'v1', testId: 't1', revision: 1, script: '// seed', createdAt: '2026-12-21T16:05:09Z', scriptOrigin: 'manual',
    description: '說明', backgroundSummary: '背景', validationRunId: null, summaryRunId: null, editingSessionId: null };
  const api = createHistoryApi(async path => path.includes('/versions?') ? { items: [{ ...seed, previousVersionId: null }], nextAfter: null } : seed);
  const version = await api.getVersion('t1', 'v1');
  assert.deepEqual([version.validationRunId, version.summaryRunId, version.editingSessionId], [null, null, null]);
  assert.equal((await api.listVersionSummaries('t1')).items[0].validationRunId, null);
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

test('language packs match the code and hold no leftover Chinese', async () => {
  const locales = new URL('../src/locales/', import.meta.url);
  const pack = async tag => Object.fromEntries(await Promise.all((await readdir(new URL(`${tag}/`, locales)))
    .map(async file => [file.slice(0, -5), JSON.parse(await readFile(new URL(`${tag}/${file}`, locales), 'utf8'))])));
  const manifest = JSON.parse(await readFile(new URL('manifest.json', locales), 'utf8'));
  const { i18n } = await loadModule('../src/i18n/index.ts');
  const root = new URL('../src/', import.meta.url);
  const sources = (await Promise.all((await readdir(root, { recursive: true })).filter(name => /\.tsx?$/.test(name) && !name.startsWith('i18n'))
    .map(name => readFile(new URL(name, root), 'utf8')))).join('\n');
  // The default language is in the main bundle: every file of it, readable without a download.
  assert.equal(i18n.locale, manifest.default);
  const source = await pack(manifest.source);
  for (const [section, entries] of Object.entries(source)) for (const key of Object.keys(entries)) {
    assert.ok(i18n.has(`${section}.${key}`), `${section}.${key} is not in the main bundle`);
    assert.ok(sources.includes(`'${section}.${key}'`), `${section}.${key} is unused`);
  }
  for (const [section, entries] of Object.entries(await pack('en'))) for (const [key, message] of Object.entries(entries)) {
    assert.doesNotMatch(JSON.stringify(message), /[\u3000-\u9fff\uff00-\uffef]/, `${section}.${key}`);
  }
});

test('server sentences follow the interface language and fall back to the original', async () => {
  const { i18n, sentence, noticed, defaultName } = await loadModule('./notices-fixture.ts');
  const saved = '編輯背景已變更，建議未自動套用或驗證；請先檢視差異。';
  const reply = `已調整。\n\n${saved}`;
  const notices = [{ code: 'editing_context_changed', message: saved }];
  const worker = [
    { code: 'worker_model_requests_used', params: { used: 3, limit: 20 }, message: '本輪模型請求 3/20。' },
    { code: 'worker_budget_reached', message: '已達預算上限，' },
    { code: 'worker_remaining_work', message: '剩餘工作：' },
  ];
  const partial = '本輪模型請求 3/20。已達預算上限，剩餘工作：檢查「已達預算上限，」頁面';
  assert.equal(noticed(reply, notices), reply);
  assert.equal(noticed(partial, worker), partial);
  assert.equal(defaultName('x'), undefined);
  const files = new URL('../src/locales/en/', import.meta.url);
  const fetched = globalThis.fetch;
  globalThis.fetch = async url => ({ ok: true, json: async () => JSON.parse(await readFile(new URL(String(url).match(/([a-z]+)[^/]*\.json/)?.[0].replace(/-[^.]*\./, '.') ?? 'server.json', files), 'utf8')) });
  try { await i18n.set('en'); } finally { globalThis.fetch = fetched; }
  assert.equal(noticed(reply, notices), '已調整。\n\nThe editing background changed, so the suggestion was not applied or validated automatically. Review the differences first.');
  assert.equal(noticed(partial, worker), 'This round used 3 of 20 model requests. The budget limit was reached. Remaining work: 檢查「已達預算上限，」頁面');
  // Rows from before the codes, unknown codes and sentences that no longer match.
  assert.equal(noticed(reply), reply);
  assert.equal(sentence('新的原因', 'from_a_newer_server'), '新的原因');
  assert.equal(noticed('改寫過的內文', notices), '改寫過的內文');
  assert.equal(defaultName('Untitled test'), 'Untitled test');
});

test('repair prompts are the ones the Server and Worker classify', async () => {
  const shared = JSON.parse(await readFile(new URL('../../../contracts/testdata/repair-prompts.json', import.meta.url), 'utf8'));
  const { locales } = JSON.parse(await readFile(new URL('../src/locales/manifest.json', import.meta.url), 'utf8'));
  const prompts = Object.fromEntries(await Promise.all(locales.map(async ({ tag }) => {
    const pack = JSON.parse(await readFile(new URL(`../src/locales/${tag}/editor.json`, import.meta.url), 'utf8'));
    return [tag, { validation: pack.investigateValidationFailurePrompt, plan: pack.suggestPlanChangesPrompt }];
  })));
  assert.deepEqual(prompts, shared);
});
