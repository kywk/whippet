// Serve the production Web build on loopback. The browser intercepts the synthetic API.
import assert from 'node:assert/strict';

const { chromium, webkit } = await import(process.env.PLAYWRIGHT_MODULE ?? new URL('../../../runtimes/worker/node_modules/playwright/index.mjs', import.meta.url));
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
      return { id, workspaceId, kind, name, tags: ['購物車'], publishedVersionId: null,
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
const useCase = editingTest(200, '購物車金額', 'usecase');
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
let sequence = 0;
function projected(value, override) {
  if (!value) return null;
  const stage = value.stages.find(item => item.status !== 'ready');
  const [phase, actions] = {
    draft: ['awaiting_confirmation', ['confirm_plan', 'edit_plan']],
    running: ['running', ['cancel', 'view_progress']],
    composed: ['ready_to_publish', ['review', 'publish']],
    stopped: ['blocked', []],
  }[value.status];
  return { ...value, workflow: { testId: value.testId, editingSessionId: value.editingSessionId,
    planId: value.id, planRevision: value.revision, contextRevision: value.contextRevision, revision: value.baseRevision,
    sequence: ++sequence, lastProgressAt: at, delayed: false, phase, actions, stageId: stage?.id,
    completedStages: stage ? value.stages.indexOf(stage) : value.stages.length,
    runId: value.status === 'composed' ? uuid(502) : value.validationRunId, ...override } };
}
let signedIn = false;
let planReadGate;
const calls = [], errors = [];

function serve(path, method, query, body) {
  if (path === '/dev-login') { signedIn = true; return { user }; }
  if (path === '/me') return { user };
  if (path === '/workspaces') return { items: [workspace] };
  const workspacePath = `/workspaces/${workspaceId}`;
  if (path === workspacePath + '/interactive-approvals') return { items: [], runProfiles: [] };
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
  if (path === '/plans/' + planId + '/confirm') {
    assert.deepEqual(body, { confirmed: true, planRevision: 8, throughStageId: stage.id });
    plan = { ...plan, status: 'running' };
    return { plan: projected(plan) };
  }
  if (path === '/plans/' + planId + '/cancel') {
    assert.deepEqual(body, { planRevision: 8 });
    plan = { ...plan, status: 'stopped' };
    return { plan: projected(plan) };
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
    return { plan: projected(plan) };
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
  if (process.argv.includes('--workspace') || process.argv.includes('--review')) {
    for (const width of [1280, 390]) await checkReview(browser, width);
  }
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
    if (path === `/workspaces/${workspaceId}/interactive-reviews`) return route.fulfill({ status: 404, json: {} });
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
  await stored.getByText(fullReply, { exact: true }).waitFor().catch(async error => { console.error(errors, (await page.locator('body').innerText()).slice(-650)); throw error; });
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
  assert.equal(await old.getByRole('button', { name: '將候選帶入編輯器' }).isDisabled(), true);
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
  await page.getByRole('tab', { name: '腳本', exact: true }).click();
  await page.locator('#side-panel-script').getByText('// 續接完成 revision 8', { exact: false }).first().waitFor();
  assert.equal(calls.filter(({ path }) => path === `/runs/${partial.id}/continue`).length, 1);

  const delayed = { started: Promise.withResolvers(), release: Promise.withResolvers() };
  planReadGate = delayed;
  await select(useCase);
  await delayed.started.promise;
  await page.locator('#author-message').fill('只留在計畫案例');
  await select(chat);
  delayed.release.resolve();
  await stored.getByText('續接已完成').waitFor();
  assert.equal(await page.locator('#author-message').inputValue(), '');
  assert.equal(await page.locator('.conversation-plan').count(), 0);
  await select(useCase);
  await page.locator('#author-message').waitFor();
  assert.equal(await page.locator('#author-message').inputValue(), '只留在計畫案例');
  await page.locator('#author-message').fill('');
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
  await page.getByRole('button', { name: '開始製作測試' }).waitFor();
  await page.getByRole('button', { name: '進階資訊' }).click();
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
  await publishTab.press('End');
  assert.equal(await page.getByRole('tab', { name: '背景', exact: true }).getAttribute('aria-selected'), 'true');
  await page.keyboard.press('ArrowRight');
  assert.ok(await scriptTab.evaluate(tab => tab === document.activeElement && tab.ariaSelected === 'true'));
  await page.keyboard.press('ArrowLeft');
  await page.keyboard.press('Home');
  assert.equal(await scriptTab.getAttribute('aria-selected'), 'true');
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
    await page.getByText('正在製作測試', { exact: true }).waitFor();
    await page.clock.runFor(3100);
    await page.getByText(/測試計畫 5 ·/).waitFor();
    await page.getByRole('button', { name: '進階資訊' }).click();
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
  await panel.getByRole('heading', { name: /Server 讀回的 Stage/ }).waitFor();
  assert.equal(calls.filter(({ path, method }) => path === planPath && method === 'PUT').length, 1);
  await page.getByRole('button', { name: '收合右側面板' }).click();
  await page.getByText(/測試計畫 8 ·/).waitFor();
  await page.getByRole('button', { name: '只執行下一步' }).click();
  await page.getByText('正在製作測試', { exact: true }).waitFor();
  await page.getByRole('button', { name: '取消計畫' }).click();
  await page.getByText('已停止', { exact: true }).first().waitFor();
  assert.deepEqual(errors, []);
  console.log('PASS production Web: 40 recent + 2 older, full text, lazy fixed diff and report, one continuation, draft r8, Plan idle/active cadence, four hidden surfaces, stale CAS/editor preservation, and immediate post-write GET.');
} finally {
  await browser.close();
}

// W2-02 exercises the production HTTP adapter, including receipt recovery.
if (process.argv.includes('--workspace')) {
  for (const engine of [chromium, webkit]) {
    const instance = await engine.launch({ executablePath: engine === webkit ? process.env.WEBKIT_EXECUTABLE : process.env.CHROMIUM_EXECUTABLE });
    try {
      for (const width of [1280, 390]) await checkWorkspace(instance, engine.name(), width);
    } finally { await instance.close(); }
  }
}

async function checkWorkspace(instance, engine, width) {
  const page = await instance.newPage({ viewport: { width, height: 860 }, reducedMotion: 'reduce' });
  page.setDefaultTimeout(12000);
  const tag = engine + '-' + width;
  const screenshot = async name => {
    if (process.env.EVIDENCE) await page.screenshot({ path: process.env.EVIDENCE + '/' + tag + '-' + name + '.png' });
  };
  const posts = [], faults = [];
  const test = '/tests/' + useCase.id;
  const author = authorRun(500, { testId: useCase.id, editingSessionId: useCase.sessionId });
  const result = { ...author, id: uuid(501), kind: 'validation', authorMode: undefined, reportUrl: '/reports/501/index.html' };
  const summary = { runId: uuid(502), planId, planRevision: 1, batchHash: 'a'.repeat(64), stale: false,
    publishReady: true, status: 'succeeded', name: '購物車數量', description: '三組數量與金額', backgroundSummary: '訪客購物車', message: null, candidates: [] };
  const version = { ...useCase.draft, id: uuid(503), createdAt: at, summaryRunId: summary.runId, validationRunId: result.id,
    description: summary.description, backgroundSummary: summary.backgroundSummary };
  const former = { ...version, id: uuid(600), revision: 4, editingSessionId: uuid(601), validationRunId: uuid(602), script: '// 原腳本' };
  const priorRun = { ...result, id: former.validationRunId, editingSessionId: former.editingSessionId, draftRevision: 4, reportUrl: '/reports/602/index.html' };
  const failed = { ...result, id: uuid(525), status: 'failed', reportUrl: '/reports/525/index.html', error: '預期 120 元，實際 100 元。' };
  let loggedIn = false, allowed = true;
  let compare = false, workflow, deny = false;
  const expired = { ...result, id: uuid(526), status: 'cancelled', reportUrl: undefined };
  const saved = { ...author, id: uuid(527), testId: uuid(528), editingSessionId: uuid(529),
    authorPartial: { reason: 'checkpoint_saved', appliedRevision: 4, nextStep: '補上檢查',
      checkpoint: { moduleHash: 'b'.repeat(64), scriptHash: 'c'.repeat(64), selfTestPassed: true } } };
  const step = { ...stage, title: '加入兩瓶氣泡飲，預期合計 120 元', action: 'reuse', module: undefined, moduleVersionId: uuid(510) };
  const proposal = { ...plan, revision: 1, status: 'draft', stages: [step] };
  const moduleRun = { ...expired, id: uuid(533), testId: saved.testId, editingSessionId: saved.editingSessionId, draftRevision: 4 };
  let current = null, receipt, published = false, outcome = 'needs_input', created = false;
  useCase.messages = []; useCase.runs = [];
  useCase.draft = { ...useCase.draft, validationRunId: undefined, validationStatus: undefined };
  const requestPath = '/workspaces/' + workspaceId + '/message-requests/';
  function dispatch(content) {
    useCase.messages = [message(0, 'user', content), message(1, 'assistant', '請核對數量與合計。', { runId: author.id })];
    useCase.runs = [author];
    current = proposal;
  }
  page.on('pageerror', error => faults.push(error.message));
  await page.route('**/*', async route => {
    const request = route.request(), url = new URL(request.url());
    if (url.origin !== web.origin) { faults.push(url.origin); return route.abort(); }
    if (!url.pathname.startsWith('/api/')) return route.continue();
    const path = url.pathname.slice(4), method = request.method(), body = request.postDataJSON();
    const reply = (json, status = 200) => route.fulfill({ json, status }).catch(() => {});
    if (method === 'POST') posts.push(path);
    try {
      if (path === '/me' && !loggedIn) return reply({}, 401);
      if (path === '/dev-login') {
        loggedIn = true;
        return reply({ user });
      }
      if (path === '/workspaces/' + workspaceId + '/interactive-reviews') return reply({}, 404);
      if (path === '/workspaces') return reply({ items: [{ ...workspace, permissions: { ...workspace.permissions, manageTests: allowed, manageSettings: true } }] });
      if (path === '/workspaces/' + workspaceId + '/agent-assignments' && method === 'GET') return reply({ revision: 1, assignments: [] });
      if (path === '/workspaces/' + workspaceId + '/agent-sources' && method === 'GET') return reply({ items: [] });
      if (path === '/workspaces/' + workspaceId + '/conversation') return reply({ id: workspace.conversationId, workspaceId, ownerType: 'workspace',
        contextRevision: 0, conversationSummary: null, messages: [], activeRunId: null, messageRequest: receipt });
      if (path === '/workspaces/' + workspaceId + '/messages') {
        assert.deepEqual(body, { content: '設定驗測目的', revision: 1, contextRevision: 0 });
        receipt = { requestId: request.headers()['idempotency-key'], sequence: 1, state: 'accepted' };
        return reply(receipt, 202);
      }
      if (path.endsWith('/tests') && method === 'POST') {
        assert.deepEqual(body, { kind: 'usecase' });
        created = true;
        return reply(useCase.resource(), 201);
      }
      if (path.endsWith('/tests') && !created) return reply({ items: [] });
      if (published && path.endsWith('/tests')) {
        return reply({ items: [{ ...useCase.resource(), activeEditingSession: null, publishedVersionId: version.id }] });
      }
      if (path === test + '/messages') {
        const requestId = request.headers()['idempotency-key'];
        assert.match(requestId, /^[a-f0-9-]{36}$/);
        assert.equal(body.editingSessionId, useCase.sessionId);
        receipt = { requestId, sequence: 1, state: 'accepted' };
        return reply(receipt, 202);
      }
      if (path.startsWith(requestPath)) {
        assert.ok(path.startsWith(requestPath + receipt.requestId));
        if (path.endsWith('/events')) {
          const id = receipt.requestId;
          assert.equal(method, 'GET');
          assert.equal(url.searchParams.get('after'), '1');
          await new Promise(resolve => setTimeout(resolve, 50));
          if (outcome === 'accepted' || receipt?.requestId !== id) return route.fulfill({ status: 204 }).catch(() => {});
          return reply({ type: 'receipt', id, sequence: 2 });
        }
        if (path.endsWith('/cancel')) outcome = 'cancelled';
        if (outcome === 'accepted') return reply(receipt);
        receipt = { ...receipt, state: outcome, sequence: 2, conversationId: useCase.conversationId };
        if (outcome === 'needs_input') Object.assign(receipt, { reasonCode: 'author_clarification_required', message: '請補充預期金額。' });
        if (outcome === 'similar') receipt.similarTest = { id: uuid(505), name: '原購物車', testId: chat.id, content: '兩瓶合計 120 元', createdAt: at };
        if (outcome === 'dispatched') { dispatch('兩瓶合計 120 元'); receipt.runId = author.id; }
        return reply(receipt);
      }
      if (path.endsWith('/similar-test')) {
        assert.equal(body.choice, 'continue');
        dispatch(receipt.similarTest.content); receipt = undefined;
        return reply({ run: author }, 202);
      }
      if (path === planPath && deny) return reply({ error: { code: 'forbidden', message: '禁止讀取' } }, 403);
      if (path === planPath && workflow) return reply({ plan: projected(current, workflow) });
      if (path === planPath) return reply({ plan: projected(current, current?.validationRunId === failed.id
        ? { reasonCode: 'assertion_failed', actions: ['view_difference'] } : undefined) });
      if (path === '/plans/' + planId + '/confirm') {
        assert.deepEqual(body, { planRevision: 1, confirmed: true });
        current = { ...proposal, status: 'running' };
        return reply({ plan: current });
      }
      const evidenceRun = [moduleRun, expired, priorRun, failed, result].find(run => path === '/runs/' + run.id + '/evidence');
      if (method === 'GET' && evidenceRun) return reply({ runId: evidenceRun.id, delegated: false, artifacts: [], evidenceAllowsPublish: false });
      if (path === '/runs/' + moduleRun.id) return reply(moduleRun);
      if (path === '/runs/' + expired.id) return reply(expired);
      if (path === '/runs/' + saved.id) return reply(saved);
      if (path === '/plans/' + planId + '/stages/check/continue') {
        assert.deepEqual(body, { planRevision: 1, sourceRunId: saved.id, moduleRevision: 4, confirmed: true });
        workflow = { phase: 'running', actions: ['view_progress'] };
        current = { ...proposal, status: 'running' };
        return reply({ plan: current });
      }
      if (path === summaryPath && method === 'POST') {
        assert.deepEqual(body, { planRevision: 1, validationRunId: result.id });
        workflow = { phase: 'running', actions: ['view_progress'] };
        return reply({ run: { ...author, id: uuid(531), authorMode: 'summary', status: 'queued' } }, 202);
      }
      if (path === summaryPath) return reply({ summary });
      if (path === '/runs/' + failed.id) return reply(failed);
      if (path === '/runs/' + priorRun.id) return reply(priorRun);
      if (path === test + '/versions/' + former.id) return reply(former);
      if (compare && !published && path === test) return reply({ ...useCase.resource(), publishedVersionId: former.id });
      if (path === '/runs/' + result.id) return reply(result);
      if (path === '/runs/' + author.id) return reply(author);
      if (path === '/plans/' + planId + '/publish') {
        assert.deepEqual(body, { planRevision: 1, confirmed: true, summaryRunId: summary.runId });
        published = true;
        return reply({ usecaseVersion: version, moduleVersions: [] });
      }
      if (published && path === test) return reply({ ...useCase.resource(), activeEditingSession: null, publishedVersionId: version.id });
      if (path === test + '/versions/' + version.id) return reply(version);
      const data = serve(path, method, url.searchParams, body);
      if (path === test + '/conversation' && receipt) data.messageRequest = receipt;
      return reply(data);
    } catch (error) { faults.push(error.message); return reply({}, 500); }
  });
  const button = name => page.getByRole('button', { name, exact: true });
  const input = page.locator('#author-message');
  const checkbox = page.locator('.conversation-plan input');
  const messages = () => posts.filter(path => path === test + '/messages').length;
  try {
    await page.addInitScript(() => Object.defineProperty(navigator, 'clipboard', {
      value: { writeText: async text => { window.copied = text; } }
    }));
    await page.goto(web.href);
    await button('登入').waitFor();
    assert.equal(await page.locator('[href*="preview"]').count(), 0);
    const measure = selector => page.locator(selector).evaluateAll(elements => elements.map(el => el.getBoundingClientRect().height));
    const login = await measure('.login-form select, #login-key, .login-button');
    assert.deepEqual(login, [48, 48, 48]);
    await screenshot('login');
    await button('登入').press('Enter');
    if (width < 600) await button('測試列表').first().click();
    await button('新增測試').first().click();
    await page.waitForSelector('#author-message:focus');
    await button('使用範例').click();
    assert.match(await input.inputValue(), /氣泡飲/);
    await input.dispatchEvent('keydown', { key: 'Enter', isComposing: true });
    await input.press('Shift+Enter');
    assert.ok((await input.inputValue()).includes('\n'));
    assert.equal(messages(), 0);
    await input.fill('兩瓶合計 120 元');
    if (width === 1280) {
      await input.press('Enter');
      await page.getByText(/請補充預期金額/).first().waitFor();
      assert.equal(await input.inputValue(), '兩瓶合計 120 元');
      outcome = 'accepted';
      await input.press('Enter');
      await button('取消訊息').click();
      await page.getByText(/訊息已取消/).first().waitFor();
      assert.equal(await input.inputValue(), '兩瓶合計 120 元');
      outcome = 'similar';
      await input.press('Enter');
      await button('調整既有腳本').waitFor();
      await button('繼續新增').click();
    } else {
      outcome = 'accepted';
      await input.press('Enter');
      await button('取消訊息').waitFor();
      await page.reload();
      await button('取消訊息').waitFor();
      outcome = 'dispatched';
    }
    const start = button('開始製作測試');
    await start.waitFor();
    if (width < 600) await button('測試列表').first().click();
    await page.locator('.rail-tag-select select').waitFor({ state: 'attached' });
    const filters = await measure('.rail-filters .search-label, .rail-filters select, .rail-refresh');
    assert.deepEqual(filters, [44, 44, 44]);
    if (width < 600) await button('關閉測試選單').click();
    assert.equal(await page.locator('.conversation-plan [aria-live="polite"]').count(), 1);
    assert.equal(await page.locator('.conversation-plan .advanced-info[open]').count(), 0);
    assert.doesNotMatch(await page.locator('body').innerText(), /Use Case|Module|Stage|Plan|revision|合成預覽/);
    await page.waitForSelector('.conversation-plan button.primary:enabled');
    const heights = await page.locator('.conversation-plan .action-row:first-of-type button').evaluateAll(items => items.map(item => item.getBoundingClientRect().height));
    assert.deepEqual(heights, [44, 44]);
    await screenshot('plan');
    assert.equal(messages(), width === 1280 ? 3 : 1);
    await start.press('Enter');
    await page.getByText('正在製作測試', { exact: true }).waitFor();
    await screenshot('progress');
    current = { ...proposal, status: 'composed', validationRunId: result.id, stages: [{ ...step, status: 'ready' }] };
    useCase.runs = [result, author];
    Object.assign(useCase.draft, { validationRunId: result.id, validationStatus: 'succeeded' });
    await checkbox.check();
    if (width === 1280) {
      const card = page.locator('.conversation-plan');
      const query = () => button('查詢進度').click();
      const before = posts.length;
      await page.context().setOffline(true);
      await card.getByText(/重新連線中/).first().waitFor();
      assert.equal(await checkbox.isChecked(), false);
      await page.context().setOffline(false);
      await checkbox.check();
      const completed = current;
      workflow = { phase: 'preparing', actions: ['view_progress'], runId: result.id };
      await query();
      await card.getByText('正在整理摘要').waitFor();
      assert.equal(await card.getByRole('button', { name: /產生摘要|確認發佈/ }).count(), 0);
      workflow = { phase: 'ready_to_publish', actions: ['review'] };
      await query();
      await card.getByText('請核對摘要與發佈資格').waitFor();
      assert.equal(await checkbox.count(), 0);
      workflow = { phase: 'ready_to_publish', actions: ['publish'], reasonCode: 'future_reason' };
      await query();
      await card.getByText(/無法辨識目前進度/).waitFor();
      assert.equal(await checkbox.count(), 0);
      workflow = { phase: 'future_phase', actions: ['publish'] };
      await query();
      await card.getByText(/無法辨識進度/).waitFor();
      assert.equal(await card.locator('button.primary:enabled').count(), 0);
      current = { ...completed, status: 'stopped', validationRunId: expired.id };
      workflow = { phase: 'reconciling', actions: ['refresh', 'view_evidence'], reasonCode: 'user_cancelled', delayed: true, taskId: 'E11' };
      await query();
      await card.getByText(/取消中，正在等待回收/).waitFor();
      assert.equal(await button('重新驗證').count(), 0);
      await screenshot('reclaim');
      workflow = { phase: 'blocked', actions: [], reasonCode: 'user_cancelled' };
      await query();
      await card.getByText(/已依要求停止/).waitFor();
      // Older servers can still advertise the retired plan or stage action.
      // Do not offer a confirmation or post to either obsolete endpoint.
      workflow = { phase: 'blocked', actions: ['revalidate'], reasonCode: 'lease_expired', bundleHash: 'e'.repeat(64) };
      await query();
      await card.getByText(/無法辨識目前進度/).waitFor();
      assert.equal(await button('重新驗證').count(), 0);
      await screenshot('expired');
      workflow = { phase: 'reconciling', actions: ['refresh'], reasonCode: 'result_unknown' };
      await query();
      await card.getByText(/正在核對這次執行結果/).waitFor();
      current = { ...proposal, status: 'stopped', stages: [{ ...stage, status: 'failed', moduleTestId: saved.testId,
        draftRevision: 4, authorRunId: saved.id, candidateVersionId: uuid(534), validationRunId: moduleRun.id }] };
      workflow = { phase: 'blocked', actions: ['revalidate'], reasonCode: 'lease_expired', runId: moduleRun.id, candidateVersionId: uuid(534) };
      await query();
      await card.getByText(/無法辨識目前進度/).waitFor();
      assert.equal(await button('重新驗證').count(), 0);
      assert.equal(posts.length, before);
      workflow = { phase: 'blocked', actions: ['continue'], runId: saved.id };
      current = { ...proposal, status: 'stopped', stages: [{ ...stage, status: 'authoring', moduleTestId: saved.testId, draftRevision: 4, authorRunId: saved.id }] };
      await query();
      await button('繼續未完成工作').click();
      await card.getByText('正在製作測試', { exact: true }).waitFor();
      current = completed;
      workflow = { phase: 'blocked', actions: ['retry_summary'], reasonCode: 'invalid_output' };
      Object.assign(summary, { status: 'failed', publishReady: false });
      await query();
      await button('重新產生摘要').click();
      await card.getByText('正在整理摘要').waitFor();
      assert.deepEqual(posts.slice(before), ['/plans/' + planId + '/stages/check/continue', summaryPath]);
      workflow = undefined;
      Object.assign(summary, { status: 'succeeded', publishReady: true });
      await query();
      await checkbox.check();
      deny = true;
      await query();
      await page.getByText(/無權讀取計畫/).waitFor();
      assert.equal(await checkbox.count(), 0);
      assert.equal(await page.locator('.conversation-plan .advanced-info').count(), 0);
      deny = false;
      await query();
      await checkbox.check();
      summary.batchHash = 'c'.repeat(64);
      summary.stale = true;
      await button('重新整理對話').click();
      await page.getByText('摘要已過期。').waitFor();
      assert.equal(await button('確認發佈').count(), 0);
      summary.stale = false;
      await button('重新整理對話').click();
      await checkbox.waitFor();
      assert.equal(await checkbox.isChecked(), false);
      await checkbox.check();
    }
    compare = width === 1280;
    await page.reload();
    await checkbox.waitFor();
    const advanced = page.locator('.conversation-plan .advanced-info');
    await advanced.locator('summary').first().press('Enter');
    assert.match(await advanced.innerText(), /Plan .*revision/);
    await advanced.getByRole('button', { name: '複製問題摘要' }).press('Enter');
    assert.equal(await page.evaluate(() => window.copied), 'Whippet · 測試步驟完成 1/1 · 驗證結果：通過 · 有報告');
    await screenshot('advanced');
    if (compare) {
      await page.getByText('正式版本 4 與目前草稿版本 7 的差異').click();
      assert.equal(await page.getByRole('link', { name: /正式版本驗證報告/ }).getAttribute('href'), new URL(priorRun.reportUrl, web).href);
      assert.match(await page.locator('.conversation-plan pre.diff').innerText(), /原腳本/);
      await screenshot('versions');
    }
    assert.equal(await checkbox.isChecked(), false);
    assert.equal(await button('確認發佈').isDisabled(), true);
    await button('查看驗證報告').press('Enter');
    await page.getByRole('dialog').getByText('未提供逐項結果').waitFor();
    assert.equal(await page.getByRole('dialog').getByRole('link').getAttribute('href'), new URL(result.reportUrl, web).href);
    await page.keyboard.press('Escape');
    assert.equal(await button('查看驗證報告').evaluate(el => el === document.activeElement), true);
    await checkbox.press('Space');
    await page.waitForSelector('.conversation-plan button.primary:enabled');
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
    await screenshot('review');
    if (width === 390) {
      current = { ...current, status: 'stopped', validationRunId: failed.id, error: 'Cookie: session=fixture-private' };
      await button('重新整理對話').click();
      await page.locator('.plan-result').getByText(failed.error, { exact: true }).waitFor();
      assert.equal(await button('確認發佈').count(), 0);
      await advanced.locator('summary').first().press('Enter');
      await advanced.getByText(/診斷內容已遮蔽/).waitFor();
      assert.doesNotMatch(await advanced.textContent(), /fixture-private/);
      await advanced.getByRole('button', { name: '複製問題摘要' }).press('Enter');
      assert.equal(await page.evaluate(() => window.copied), 'Whippet · 測試步驟完成 1/1 · 驗證結果：失敗 · 有報告');
      await page.locator('.conversation-plan summary').filter({ hasText: '查看差異' }).click();
      assert.equal(await page.getByRole('link', { name: '查看原始報告' }).getAttribute('href'), new URL(failed.reportUrl, web).href);
      assert.equal(await button('請 AI 修正').count(), 0);
      await screenshot('failure-report');
      current = { ...current, status: 'composed', validationRunId: result.id };
      await button('重新整理對話').click();
      await checkbox.check();
    }
    await button('確認發佈').press('Enter');
    await button('執行測試').waitFor();
    assert.equal(published, true);
    assert.equal(posts.filter(path => path.endsWith('/confirm')).length, 1);
    assert.equal(posts.filter(path => path.endsWith('/publish')).length, 1);
    assert.equal(posts.filter(path => path.endsWith('/runs')).length, 0);
    if (width === 1280) {
      receipt = undefined;
      outcome = 'accepted';
      await button('更多功能').click();
      await button('工作區設定').click();
      const workspaceInput = page.locator('#workspace-message');
      await workspaceInput.fill('設定驗測目的');
      await workspaceInput.press('Enter');
      await button('取消訊息').waitFor();
      await page.reload();
      await button('取消訊息').click();
      await page.getByText('已取消訊息。').first().waitFor();
      assert.equal(posts.filter(path => path === '/workspaces/' + workspaceId + '/messages').length, 1);
    }
    if (width === 1280) await page.locator('.test-item').filter({ hasText: useCase.name }).click();
    await button('執行測試').waitFor();
    const edit = page.getByRole('tab', { name: '調整測試' });
    // Arrow keys only move focus here, because opening the editor asks for confirmation.
    await page.getByRole('tab', { name: '概覽' }).press('ArrowRight');
    assert.ok(await edit.evaluate(tab => tab === document.activeElement && tab.ariaSelected === 'false'));
    assert.equal(await page.getByRole('dialog').count(), 0);
    await edit.press('Enter');
    await page.getByRole('dialog').waitFor();
    await page.keyboard.press('Escape');
    assert.equal(await edit.evaluate(el => el === document.activeElement), true);
    allowed = false;
    await page.evaluate(() => window.dispatchEvent(new Event('focus')));
    await page.getByText(/沒有測試與報告的存取權限/).waitFor();
    assert.equal(await page.locator('.test-item, .test-view:not(.workspace-view), #author-message, .advanced-info button, .overview-code, .conversation-plan').count(), 0);
    await screenshot('revoked');
    assert.deepEqual(faults, []);
    console.log('PASS', tag, instance.version(), { login, filters, heights }, posts);
  } catch (error) {
    await screenshot('failure');
    console.error(tag, faults, posts, (await page.locator('body').innerText()).slice(-850));
    throw error;
  } finally { await page.close(); }
}

// XA-05 uses the normal test, session and Plan resources after resolving the link.
async function checkReview(browser, width) {
  const page = await browser.newPage({ viewport: { width, height: 820 } });
  page.setDefaultTimeout(6500);
  const reviewId = uuid(880);
  const link = new URL(`/?workspaceId=${workspaceId}&interactiveReviewId=${reviewId}`, web);
  const root = `/workspaces/${workspaceId}/interactive-reviews`;
  const base = { workspaceId, reviewId, userId: user.id, profileId: '企業助理', name: '購物車金額', description: '核對總額',
    status: 'review_required', similarName: '原購物車', similarTestId: chat.id, sources: [], effects: [], missing: [] };
  const draft = { ...base, status: 'draft', testId: useCase.id, editingSessionId: useCase.sessionId,
    revision: 7, contextRevision: 1, planRevision: 0 };
  const writes = [], faults = [];
  const execution = root + '/' + uuid(881) + '/execution';
  const approvals = '/workspaces/' + workspaceId + '/interactive-approvals';
  const expiresAt = new Date(Date.now() + 900000).toISOString();
  const release = { ...useCase.draft, id: uuid(889), validationRunId: uuid(886), summaryRunId: uuid(887),
    createdAt: at, description: '正式版', backgroundSummary: '合成' };
  const items = [];
  let review = base, current = null, signed = false, published = false;
  page.on('pageerror', error => faults.push(error.message));
  await page.route('**/*', async route => {
    const req = route.request(), url = new URL(req.url());
    if (url.origin !== web.origin) return route.abort();
    if (!url.pathname.startsWith('/api/')) return route.continue();
    const path = url.pathname.slice(4), method = req.method(), body = req.postDataJSON();
    const reply = (json, status = 200) => route.fulfill({ json, status }).catch(() => {});
    try {
      if (path === '/me' && !signed) return reply({}, 401);
      if (path === '/dev-login') { signed = true; return reply({ user }); }
      if (method !== 'GET') writes.push([path, body]);
      if (path === execution) {
        if (body.action === 'approve_validation' && !writes.slice(0, -1).some(([, b]) => b.action === 'approve_validation')) {
          return reply({ error: { code: 'stale_revision' } }, 409);
        }
        review = { ...review, reviewId: uuid(881), ...({
          confirm: { externalStatus: 'waiting_module', stageId: stage.id, expiresAt, externalActions: ['cancel', 'background'] },
          approve_validation: { approvalId: uuid(888), approvalExpiresAt: expiresAt, externalActions: ['cancel'] },
          background: { externalStatus: undefined, externalActions: [] },
          cancel: { externalStatus: 'cancelled', externalActions: ['confirm'], approvalId: undefined },
        })[body.action] };
        return reply(review);
      }
      if (path === approvals) {
        if (method === 'GET') return reply({ items, runProfiles: [base.profileId] });
        const approval = { approvalId: uuid(891), approvalExpiresAt: expiresAt };
        items.push({ ...body, ...approval, tool: 'run_request' });
        return reply(approval);
      }
      if (path === '/runs/' + release.validationRunId) return reply({ ...validation, id: release.validationRunId,
        testId: useCase.id, editingSessionId: useCase.sessionId });
      if (published && path === '/tests/' + useCase.id) return reply({ ...useCase.resource(), publishedVersionId: release.id });
      if (path === '/tests/' + useCase.id + '/versions/' + release.id) return reply(release);
      if (path === root + '/' + reviewId) {
        if (method === 'POST') review = body.choice === 'reuse' ? { ...base, status: 'reused', testId: chat.id } : draft;
        return reply(review);
      }
      if (path === root) {
        assert.equal(url.searchParams.get('editingSessionId'), useCase.sessionId);
        return reply({ ...review, reviewId: uuid(881) });
      }
      if (path === planPath) return reply({ plan: projected(current) });
      if (path === '/plans/' + planId + '/confirm') {
        current = { ...current, status: 'stopped', stages: [{ ...stage, status: 'failed', error: '核對總額失敗' }] };
        return reply({ plan: projected(current) });
      }
      return reply(serve(path, method, url.searchParams, body));
    } catch (error) { faults.push(error.message); return reply({}, 500); }
  });
  const button = name => page.getByRole('button', { name, exact: true });
  const card = page.locator('.conversation-plan');
  try {
    await page.goto(link.href);
    await button('登入').click();
    await page.getByText(/原購物車/).waitFor();
    await button('沿用既有案例').click();
    await button('開啟既有案例').waitFor();
    review = base;
    await page.goto(link.href);
    await button('繼續新增草稿').click();
    await page.getByText(/尚未取得計畫/).waitFor();
    current = { ...plan, stages: [{ ...stage, action: 'reuse', module: undefined, moduleVersionId: uuid(890) }] };
    review = { ...draft, planId, planRevision: 1, effects: ['e2e', 'acceptance-summary'],
      sources: [{ role: 'qa-author', sourceId: uuid(882), name: '測試撰稿服務', kind: 'builtin' }] };
    await page.goto(link.href);
    await card.getByText(/全部沿用/).waitFor();
    assert.match(await card.innerText(), /測試撰稿服務/);
    assert.match(await card.innerText(), /額外 AI 費用/);
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
    current = plan;
    review = { ...review, sources: [], missing: ['qa-author'], effects: ['module-authoring','module-validation','e2e','acceptance-summary'] };
    await page.reload();
    await card.getByText(/未設定測試撰稿來源/).waitFor();
    assert.equal(await button('開始製作測試').isDisabled(), true);
    assert.match(await card.innerText(), /撰寫共用步驟、驗證共用步驟/);
    assert.deepEqual(writes, [[root + '/' + reviewId, { choice: 'reuse' }], [root + '/' + reviewId, { choice: 'continue' }]]);
    if (width === 1280) {
      await button('進階資訊').click();
      await page.getByRole('tab', { name: '驗證與發佈' }).click();
      const panel = page.locator('.plan-panel');
      await panel.getByText(/未設定測試撰稿來源/).waitFor();
      assert.equal(await panel.getByRole('button', { name: '確認 Plan 並開始' }).isDisabled(), true);
      assert.equal(await panel.getByRole('button', { name: '修訂 Stage' }).isEnabled(), true);
      await button('收合右側面板').click();
    }
    review = { ...review, missing: [], planRevision: 2 };
    await button('重新檢查來源').click();
    await card.getByText(/版本不同/).waitFor();
    assert.equal(await button('開始製作測試').isDisabled(), true);
    review = { ...review, planRevision: 1 };
    await page.reload();
    await button('開始製作測試').click();
    await card.getByText(/核對總額失敗/).first().waitFor();
    await page.reload();
    await card.getByText(/核對總額失敗/).first().waitFor();
    assert.deepEqual(writes.slice(2), [['/plans/' + planId + '/confirm', { planRevision: 1, confirmed: true }]]);
    current = plan;
    published = true;
    review = { ...review, externalActions: ['confirm'], missing: ['qa-author'] };
    await page.goto(link.href);
    await button('確認外部撰稿與摘要').click();
    await card.getByRole('heading', { name: '等待外部撰稿' }).waitFor();
    current = { ...plan, status: 'running', stages: [{ ...stage, status: 'pending', candidateVersionId: uuid(885) }] };
    review = { ...review, externalStatus: 'waiting_approval', candidateId: uuid(885), externalActions: ['approve_validation', 'cancel'] };
    await button('查看待辦').click();
    await card.getByText(/待核准驗證/).first().waitFor();
    await button('核准此稿驗證').click();
    await card.getByText(/不會自動重送/).waitFor();
    assert.equal(writes.length, 5);
    await button('查看待辦').click();
    await button('核准此稿驗證').click();
    await button('顯示核准 ID').waitFor();
    assert.ok(!(await page.content()).includes(uuid(888)));
    await button('顯示核准 ID').click();
    await card.getByText(uuid(888)).waitFor();
    await button('取消外部收件').click();
    await card.getByText(/已取消/).first().waitFor();
    const snapshot = { planId, planRevision: 1, revision: 7, contextRevision: 1 };
    review = { ...review, missing: [], externalStatus: 'waiting_summary', externalActions: ['background'] };
    await button('查看待辦').click();
    await button('切回背景來源').click();
    await card.getByText(/切回背景來源會作廢/).waitFor({ state: 'hidden' });
    assert.deepEqual(writes.slice(3), [
      [execution, { ...snapshot, action: 'confirm' }],
      [execution, { ...snapshot, action: 'approve_validation', candidateId: uuid(885) }],
      [execution, { ...snapshot, action: 'approve_validation', candidateId: uuid(885) }],
      [execution, { ...snapshot, action: 'cancel' }],
      [execution, { ...snapshot, action: 'background' }],
    ]);
    await page.getByRole('tab', { name: '概覽', exact: true }).click();
    await page.getByText('外部 AI 執行核准與待辦').click();
    assert.ok(await button('核准單次執行').isDisabled());
    await page.getByLabel('外部 AI 入口').selectOption(base.profileId);
    await button('核准單次執行').click();
    await button('顯示核准 ID').waitFor();
    await button('查看待辦').click();
    await button('顯示核准 ID').click();
    await page.getByText(uuid(891)).waitFor();
    assert.deepEqual(writes.slice(8), [[approvals, { profileId: base.profileId, testId: useCase.id, versionId: release.id }]]);
    assert.equal(await page.evaluate(id => [location.href, JSON.stringify(localStorage), JSON.stringify(sessionStorage)].some(s => s.includes(id)), uuid(891)), false);
    review = { ...review, userId: 'other' };
    await page.goto(link.href);
    await page.getByText(/審查資料與目前身分/).waitFor();
    assert.doesNotMatch(await page.locator('body').innerText(), /核對總額/);
    assert.deepEqual(faults, []);
    console.log('PASS XA-05/07', width);
  } catch (error) {
    console.error(faults, (await page.locator('body').innerText()).slice(-700));
    throw error;
  } finally { await page.close(); }
}
