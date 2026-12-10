// Serve the production Web build on loopback. The browser intercepts the synthetic API.
import assert from 'node:assert/strict';

const { chromium } = await import(process.env.PLAYWRIGHT_MODULE ?? new URL('../../../runtimes/worker/node_modules/playwright/index.mjs', import.meta.url));
const web = new URL(process.env.WEB_URL ?? 'http://127.0.0.1:5197');
assert.equal(web.hostname, '127.0.0.1');
const at = '2026-12-01T00:00:00Z';
const uuid = (number) => `00000000-0000-4000-8000-${String(number).padStart(12, '0')}`;
const workspaceId = uuid(1);
const user = { id: 'dev-qa', name: 'QA User', role: 'none', permissions: { createWorkspace: false, manageUsers: false, manageSuperAdmins: false } };
const workspace = { siteReadiness: [], management: { state: 'active', revision: 1, archiveMode: null, archiveStartedAt: null, archivedAt: null },
  id: workspaceId, name: '合成對話及計畫', revision: 1, authorizationRevision: 1, lifecycle: 'active', scopeStatus: 'confirmed',
  settings: null, conversationId: uuid(2), activeRunId: null, currentProposal: null, sites: [], defaultTestUrl: '', timeoutMs: 60_000,
  roles: [], secretsAvailable: false, permissions: { manageTests: true, manageSettings: false, manageMembers: false, manageWorkspaceAdmins: false, manageAgentTokens: false },
  capabilities: Object.fromEntries(['aiExploration', 'aiExecution', 'manualExecution', 'credentialLogin'].map((key) => [key, { available: true, reason: null }])),
};

function editingTest(number, name, kind) {
  const id = uuid(number), sessionId = uuid(number + 1), conversationId = uuid(number + 2);
  return {
    id, sessionId, conversationId, name, kind,
    draft: { testId: id, editingSessionId: sessionId, revision: 7, script: '// 已保存 revision 7', updatedAt: at, scriptOrigin: 'ai' },
    messages: [],
    runs: [],
    resource() {
      return { id, workspaceId, kind, name, tags: [], publishedVersionId: null,
        activeEditingSession: { id: sessionId, status: 'active', draftRevision: this.draft.revision, updatedAt: at } };
    },
    session() {
      return { id: sessionId, testId: id, workspaceId, status: 'active', sourceVersionId: null, sourceVersion: null,
        conversationId, conversationSummary: null, contextRevision: 1, draft: this.draft, summary: null,
        pendingRunIds: this.runs.filter(isActive).map((run) => run.id), reclaimPending: false, publishedVersionId: null, createdAt: at, closedAt: null };
    },
  };
}

const chat = editingTest(100, '對話候選續接', 'test');
const useCase = editingTest(200, 'Plan 輪詢', 'usecase');
const reportUrl = '/fixture-report.html';
const authorRun = (id, fields = {}) => ({
  scriptOrigin: 'ai', id: uuid(id), testId: chat.id, workspaceId, kind: 'author', authorMode: 'edit',
  authorEngine: 'builtin', status: 'succeeded', createdAt: at, editingSessionId: chat.sessionId, draftRevision: 7, ...fields,
});
const candidate = authorRun(300, { createdAt: '2026-11-30T22:00:00Z' });
const validation = { ...authorRun(301), kind: 'validation', authorMode: undefined, reportUrl, createdAt: '2026-11-30T23:00:00Z' };
const partial = authorRun(302, { authorPartialReason: 'budget_exhausted',
  authorPartial: { reason: 'budget_exhausted', nextStep: '補上剩餘斷言', appliedRevision: 7, checkpoint: { scriptHash: 'a'.repeat(64), selfTestPassed: true } },
});
const continued = authorRun(303, { status: 'queued', createdAt: '2026-12-01T00:01:00Z' });
const isActive = (run) => ['queued', 'dispatched', 'running', 'collecting', 'cancelling'].includes(run.status);
chat.runs = [partial, validation, candidate];
function message(index, role, content, fields = {}) {
  return { id: uuid(1_000 + index), sequence: String(9007199254740993n + BigInt(index) * 2n), role, content, createdAt: at, hasProposedScript: false, ...fields };
}
const fullReply = `這是完整回覆。${'合成長文🧪'.repeat(600)}最後一段`;
chat.messages = Array.from({ length: 42 }, (_, index) => message(index, index % 2 ? 'assistant' : 'user', `合成訊息 ${index + 1}`));
chat.messages[1] = message(1, 'assistant', '較早的候選結果', { baseRevision: 3, hasProposedScript: true, runId: candidate.id, validationRunId: validation.id });
chat.messages[41] = message(41, 'assistant', fullReply, { runId: partial.id, baseRevision: 6, appliedRevision: 7 });
const planId = uuid(400), planPath = `/tests/${useCase.id}/plan`, summaryPath = `/plans/${planId}/summary`;
const stage = { id: 'check', title: '合成 Stage', action: 'create', status: 'pending', args: {},
  module: { slug: 'fixture-stage', moduleKind: 'step', description: '合成驗證' } };
let plan = { id: planId, testId: useCase.id, editingSessionId: useCase.sessionId, revision: 1, baseRevision: 7, contextRevision: 1, status: 'draft', stages: [stage] };
let signedIn = false;
let planReadGate;
const calls = [], errors = [];

function serve(path, method, query, body) {
  if (path === '/dev-login') { signedIn = true; return { user }; }
  if (path === '/me') return { user };
  if (path === '/workspaces') return { items: [workspace] };
  const workspacePath = `/workspaces/${workspaceId}`;
  if (path === workspacePath || path === `${workspacePath}/settings`) return workspace;
  if (path === `${workspacePath}/tests`) return { items: [chat.resource(), useCase.resource()] };
  if (path === `${workspacePath}/archived-tests`) return { items: [] };
  if (path === `${workspacePath}/run-activity`) {
    const view = query.get('view');
    if (view === 'summary') return { items: chat.runs, testIds: [chat.id, useCase.id], cursor: 'baseline', nextAfter: null };
    if (view === 'changes') return { items: chat.runs, testIds: [chat.id], cursor: 'baseline', completed: [], formalChanged: false, hasMore: false };
    if (view === 'formal') return { items: [], nextAfter: null, weekly: { total: 0, passed: 0, unsuccessful: 0 } };
    const ids = query.getAll('testId');
    return { items: ids.length && !ids.includes(chat.id) ? [] : chat.runs };
  }
  if (path === summaryPath) return { summary: null };
  if (path === planPath) {
    if (method === 'PUT') {
      assert.equal(body.planRevision, plan.revision);
      assert.equal(body.revision, useCase.draft.revision);
      assert.equal(body.editingSessionId, useCase.sessionId);
      const receipt = { ...plan, revision: plan.revision + 1, stages: body.stages.map((item) => ({ ...item, status: 'pending' })) };
      plan = { ...receipt, stages: [{ ...receipt.stages[0], title: 'Server 讀回的 Stage' }] };
      return { plan: receipt };
    }
    assert.equal(query.get('editingSessionId'), useCase.sessionId);
    return { plan };
  }
  if (path === `/runs/${partial.id}/continue` && method === 'POST') {
    assert.deepEqual(body, { editingSessionId: chat.sessionId, revision: 7 });
    chat.runs = [continued, ...chat.runs];
    chat.messages.push(message(42, 'user', '繼續先前的候選', { runId: continued.id }));
    return { run: continued, conversationId: chat.conversationId };
  }
  if (path === `/runs/${partial.id}`) return partial;
  if (path.endsWith('/artifacts')) return { items: [] };

  const [, domain, testId, resource, resourceId] = path.split('/');
  const current = [chat, useCase].find(({ id }) => id === testId);
  assert.ok(domain === 'tests' && current, `Unhandled ${method} ${path}`);
  if (!resource) return current.resource();
  if (resource === 'draft') return current.draft;
  if (resource === 'editing-session' || resource === 'editing-sessions' && resourceId === current.sessionId) return { session: current.session() };
  if (resource === 'versions') return { items: [], nextAfter: null };
  if (resource === 'runs') {
    const ids = query.get('ids')?.split(',');
    const editingSession = query.get('editingSessionId');
    const items = current.runs.filter((run) => query.get('scope') !== 'formal' &&
      (!editingSession || run.editingSessionId === editingSession) && (!ids || ids.includes(run.id)) &&
      (query.get('active') !== 'true' || isActive(run)));
    return { items: items.map(({ authorPartial, ...run }) => run), nextAfter: null };
  }
  if (resource === 'conversation') {
    assert.equal(query.get('editingSessionId'), current.sessionId);
    if (query.get('view') === 'script') {
      assert.equal(query.get('messageId'), chat.messages[1].id);
      return { testId, editingSessionId: chat.sessionId, conversationId: chat.conversationId, messageId: chat.messages[1].id,
        baseScript: '// 固定 revision 3 原稿', resultScript: '// 歷史候選腳本' };
    }
    assert.equal(query.get('view'), 'page', 'the Web should never request the full conversation');
    const after = query.get('after'), before = query.get('before');
    const scoped = current.messages.filter(({ sequence }) => (!after || BigInt(sequence) > BigInt(after)) && (!before || BigInt(sequence) < BigInt(before)));
    const messages = after ? scoped.slice(0, 40) : scoped.slice(-40);
    const nextCursor = scoped.length > 40 ? (after ? messages.at(-1).sequence : messages[0].sequence) : null;
    return { id: current.conversationId, testId, editingSessionId: current.sessionId, messages, nextCursor,
      activeRunId: !before ? current.runs.find(isActive)?.id : undefined };
  }
  throw new Error(`Unhandled ${method} ${path}`);
}

const browser = await chromium.launch({ headless: true, executablePath: process.env.CHROMIUM_EXECUTABLE });
try {
  const page = await browser.newPage({ viewport: { width: 1440, height: 960 }, reducedMotion: 'reduce' });
  page.setDefaultTimeout(10_000);
  page.on('pageerror', (error) => errors.push(error.message));
  await page.clock.install();
  await page.route('**/*', async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    if (url.origin !== web.origin) {
      errors.push(`Unexpected network request to ${url.origin}`);
      return route.abort();
    }
    if (!url.pathname.startsWith('/api/')) return route.continue();
    const path = url.pathname.slice(4), method = request.method(), query = url.searchParams;
    calls.push({ path, method, query });
    if (path === '/me' && !signedIn) return route.fulfill({ status: 401, json: { error: { message: '請先登入' } } });
    let json;
    try { json = serve(path, method, query, request.postDataJSON()); }
    catch (error) { errors.push(error.message); return route.fulfill({ status: 503, json: { error: { message: error.message } } }); }
    if (path === planPath && method === 'GET' && planReadGate) {
      const gate = planReadGate;
      planReadGate = undefined;
      gate.started.resolve(request);
      await gate.release.promise;
      await route.fulfill({ json }).catch(() => undefined);
      return;
    }
    return route.fulfill({ status: method === 'POST' && path.endsWith('/continue') ? 202 : 200, json });
  });

  await page.goto(web.href);
  await page.getByRole('button', { name: '登入', exact: true }).click();
  const select = (test) => page.locator('.test-item').filter({ hasText: test.name }).click();
  await select(chat);
  const stored = page.getByRole('list', { name: '已儲存的對話訊息' });
  await stored.getByText(fullReply, { exact: true }).waitFor();
  assert.equal(await stored.locator(':scope > li:not(.pending)').count(), 40);
  const chatCalls = () => calls.filter(({ path }) => path === `/tests/${chat.id}/conversation`);
  assert.ok(chatCalls().every(({ query }) => query.get('view') === 'page'));
  await page.getByRole('button', { name: '載入較早訊息' }).click();
  await stored.getByText('較早的候選結果').waitFor();
  assert.equal(chatCalls().find(({ query }) => query.has('before'))?.query.get('before'), chat.messages[2].sequence);
  assert.equal(await stored.locator(':scope > li:not(.pending)').count(), 42);
  const old = stored.locator('.turn').filter({ hasText: '較早的候選結果' });
  assert.equal(await old.getByRole('link', { name: '查看續接驗證報告' }).getAttribute('href'), new URL(reportUrl, web).href);
  assert.equal(chatCalls().filter(({ query }) => query.get('view') === 'script').length, 0);
  const diff = old.locator('summary').filter({ hasText: '查看腳本差異' });
  await diff.click();
  await old.locator('pre.diff').waitFor();
  assert.match(await old.locator('pre.diff').innerText(), /固定 revision 3 原稿[\s\S]+歷史候選腳本/);
  assert.equal(await old.getByRole('button', { name: '將候選帶入編輯器' }).isEnabled(), true);
  await diff.click();
  await diff.click();
  assert.equal(chatCalls().filter(({ query }) => query.get('view') === 'script').length, 1);

  await page.getByRole('button', { name: '繼續', exact: true }).click();
  await stored.getByText('繼續先前的候選').waitFor();
  assert.ok(chatCalls().some(({ query }) => query.get('after') === chat.messages[41].sequence));
  const unchanged = page.waitForRequest((request) => new URL(request.url()).searchParams.get('after') === chat.messages[42].sequence);
  await page.clock.runFor(2_100);
  await unchanged;
  continued.status = 'succeeded';
  chat.draft = { ...chat.draft, revision: 8, script: '// 續接完成 revision 8' };
  chat.messages.push(message(43, 'assistant', '續接已完成', { runId: continued.id, baseRevision: 7, appliedRevision: 8 }));
  await page.clock.runFor(2_100);
  await stored.getByText('續接已完成').waitFor();
  await page.locator('#side-panel-script').getByText('// 續接完成 revision 8', { exact: false }).first().waitFor();
  assert.equal(calls.filter(({ path }) => path === `/runs/${partial.id}/continue`).length, 1);

  await select(useCase);
  await page.getByRole('textbox', { name: '測試需求或修改訊息' }).waitFor();
  const publishTab = page.getByRole('tab', { name: '驗證與發佈' });
  const scriptTab = page.getByRole('tab', { name: '腳本', exact: true });
  const panel = page.getByRole('region', { name: 'Use Case Plan 與整批發佈' });
  const revision = (number) => panel.getByText(new RegExp(`Plan r${number} ·`)).waitFor();
  const planReads = () => calls.filter(({ path, method }) => method === 'GET' && (path === planPath || path === summaryPath)).length;
  const assertQuiet = async (reason) => {
    const before = planReads();
    await page.clock.runFor(6_100);
    assert.equal(planReads(), before, reason);
  };
  assert.equal(planReads(), 0);
  await assertQuiet('the Plan should stay quiet before opening its panel');
  await publishTab.click();
  await revision(1);
  await assertQuiet('an idle visible Plan should not poll every three seconds');
  plan = { ...plan, revision: 2 };
  await page.clock.fastForward(30_100);
  await revision(2);

  await panel.getByRole('button', { name: '修訂 Stage', exact: true }).click();
  const editor = panel.getByRole('textbox', { name: 'Stage JSON（未儲存）' });
  await editor.fill('保留尚未儲存的編輯');
  await scriptTab.click();
  plan = { ...plan, revision: 3, status: 'running' };
  await assertQuiet('a Plan on a hidden side tab should not poll');
  await publishTab.click();
  await revision(3);
  await panel.getByText('任務會在背景繼續，返回時會同步目前進度。', { exact: true }).waitFor();
  assert.equal(await editor.inputValue(), '保留尚未儲存的編輯');
  assert.equal(await panel.getByRole('button', { name: '儲存 Plan', exact: true }).isDisabled(), true);
  await panel.getByRole('button', { name: '放棄本機 Plan 編輯' }).click();
  plan = { ...plan, revision: 4 };
  await page.clock.runFor(3_100);
  await revision(4);

  const gate = { started: Promise.withResolvers(), release: Promise.withResolvers() };
  planReadGate = gate;
  await panel.getByRole('button', { name: '重新載入', exact: true }).click();
  const staleRequest = await gate.started.promise;
  const staleCancelled = page.waitForEvent('requestfailed', (request) => request === staleRequest);
  try {
    await page.getByRole('button', { name: '收合右側面板' }).click();
    await staleCancelled;
    plan = { ...plan, revision: 5 };
    await assertQuiet('the collapsed panel should pause an active Plan');
    await page.getByRole('button', { name: '展開右側欄' }).click();
    await revision(5);
  } finally { gate.release.resolve(); }
  await page.getByRole('tab', { name: '概覽', exact: true }).click();
  plan = { ...plan, revision: 6 };
  await assertQuiet('the hidden editing mode should pause an active Plan');
  await page.getByRole('tab', { name: /^對話編輯/ }).click();
  await revision(6);

  async function setDocumentHidden(hidden) {
    await page.evaluate((hidden) => {
      Object.defineProperty(document, 'hidden', { configurable: true, value: hidden });
      document.dispatchEvent(new Event('visibilitychange'));
    }, hidden);
  }
  await setDocumentHidden(true);
  plan = { ...plan, revision: 7, status: 'draft' };
  await assertQuiet('a background browser tab should pause an active Plan');
  await setDocumentHidden(false);
  await revision(7);
  await panel.getByRole('button', { name: '修訂 Stage', exact: true }).click();
  await panel.getByRole('button', { name: '儲存 Plan', exact: true }).click();
  await revision(8);
  await panel.getByText(/Server 讀回的 Stage/).waitFor();
  assert.equal(calls.filter(({ path, method }) => path === planPath && method === 'PUT').length, 1);
  assert.deepEqual(errors, []);
  console.log('PASS production Web: 40 recent + 2 older, full text, lazy fixed diff and report, one continuation, draft r8, Plan idle/active cadence, four hidden surfaces, stale CAS/editor preservation, and immediate post-write GET.');
} finally {
  await browser.close();
}
