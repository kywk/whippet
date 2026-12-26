import { checkPage } from './check-layout.mjs';
// Browser regression with an intercepted API. Serve the built web app on port 5187.
import assert from 'node:assert/strict';

const { chromium } = await import(process.env.PLAYWRIGHT_MODULE ?? new URL('../../../runtimes/worker/node_modules/playwright/index.mjs', import.meta.url));
const browser = await chromium.launch({ headless: true, executablePath: process.env.CHROMIUM_EXECUTABLE });
const web = new URL(process.env.WEB_URL ?? 'http://127.0.0.1:5187');
assert.equal(web.hostname, '127.0.0.1');
const at = '2026-11-28T00:00:00Z';
const uuid = (number) => `00000000-0000-4000-8000-${String(number).padStart(12, '0')}`;
const workspaceId = uuid(1), testId = uuid(2), archivedId = uuid(3), sessionId = uuid(4);
const user = { id: 'dev-qa', name: 'QA', role: 'none', permissions: { createWorkspace: false, manageUsers: false, manageSuperAdmins: false } };
const workspace = { siteReadiness: [], management: { state: 'active', revision: 1, archiveMode: null, archiveStartedAt: null, archivedAt: null },
  id: workspaceId, name: '歷史測試 Workspace', revision: 1, authorizationRevision: 1, lifecycle: 'active', scopeStatus: 'confirmed',
  settings: null, conversationId: 'workspace-chat', activeRunId: null, currentProposal: null, sites: [], defaultTestUrl: '', timeoutMs: 60000,
  roles: [], secretsAvailable: false, permissions: { manageTests: true, manageSettings: false, manageMembers: false, manageWorkspaceAdmins: false, manageAgentTokens: false },
  capabilities: Object.fromEntries(['aiExploration', 'aiExecution', 'manualExecution', 'credentialLogin'].map((key) => [key, { available: true, reason: null }])),
};

function run(owner, number, age, fields = {}) {
  return { id: uuid(number), testId: owner, workspaceId, kind: 'run', authorEngine: 'builtin', status: 'succeeded',
    createdAt: new Date(Date.parse(at) - age * 1000).toISOString(), scriptOrigin: 'manual', ...fields };
}

const running = run(testId, 100, 1, { status: 'running' });
const recentRuns = Array.from({ length: 26 }, (_, index) => run(testId, index + 101, index + 2));
const [reportRun, partialReportRun, unavailableReportRun, disabledReportRun] = recentRuns;
const artifactPath = (id) => `/runs/${id}/artifacts`;
const reportPath = (id) => `/api${artifactPath(id)}/custom-report.html`;
Object.assign(reportRun, { customReportEnabled: true, customReportStatus: 'ready', customReportUrl: reportPath(reportRun.id), reportUrl: '/fixtures/playwright-report.html' });
Object.assign(partialReportRun, { status: 'failed', customReportEnabled: true, customReportStatus: 'partial', customReportUrl: reportPath(partialReportRun.id) });
Object.assign(unavailableReportRun, { customReportEnabled: true, customReportStatus: 'unavailable' });
Object.assign(disabledReportRun, { customReportEnabled: false, reportUrl: '/fixtures/playwright-report.html' });
const reportArtifact = (id) => ({ name: 'custom-report.html', kind: 'custom-report', size: 30, contentType: 'text/html; charset=utf-8', url: reportPath(id) });
const traceName = `data/${'a'.repeat(40)}.zip`;
const olderActive = Array.from({ length: 100 }, (_, index) => run(testId, index + 200, index + 50, { status: 'running' }));
const author = run(testId, 300, 151, { editingSessionId: sessionId, kind: 'author', authorMode: 'edit', authorEngine: 'builtin', status: 'running', draftRevision: 7,
  progressEvents: ['author:tool:1:read_draft:started'] });
const validation = run(testId, 301, 152, { editingSessionId: sessionId, kind: 'validation', draftRevision: 7, reportUrl: '/fixtures/playwright-report.html' });
const failedValidation = run(testId, 303, 154, { editingSessionId: sessionId, kind: 'validation', draftRevision: 6,
  status: 'failed', reportUrl: '/fixtures/failed-validation.html' });
const summaryRun = run(testId, 302, 153, { editingSessionId: sessionId, kind: 'author', authorMode: 'summary', draftRevision: 7 });
const archivedPartial = run(archivedId, 400, 0, { kind: 'author', authorPartialReason: 'budget_exhausted' });
const archivedRuns = [archivedPartial, ...Array.from({ length: 26 }, (_, index) => run(archivedId, index + 401, index + 1))];
let testRuns = [running, ...recentRuns, ...olderActive, author, validation, summaryRun];
const draft = { testId, editingSessionId: sessionId, revision: 7, script: '// 已保存草稿', updatedAt: at, scriptOrigin: 'manual', validationRunId: validation.id, validationStatus: 'succeeded', reportUrl: validation.reportUrl };
const summary = { runId: summaryRun.id, status: 'succeeded', revision: draft.revision, validationRunId: validation.id,
  description: '合成驗收摘要', backgroundSummary: '合成驗收背景', validForCurrentDraft: true };

function versions(owner, start) {
  return Array.from({ length: 26 }, (_, index) => {
    const revision = 26 - index;
    return { id: uuid(start + index), testId: owner, revision, createdAt: at, validationRunId: owner === testId && revision === 2 ? validation.id : uuid(start + index + 2000),
      summaryRunId: summaryRun.id, editingSessionId: sessionId, scriptOrigin: 'manual', description: `## 版本 ${revision}\n\n覆寫後的完整說明 ${revision}`, backgroundSummary: `完整背景 ${revision}`,
      script: `共用內容\n版本 ${revision}`, previousVersionId: revision > 1 ? uuid(start + index + 1) : null,
      workspaceSettings: { revision, sites: [], defaultTestUrl: '', timeoutMs: 60000 } };
  });
}

const testVersions = versions(testId, 1000), archivedVersions = versions(archivedId, 1100);
const test = { id: testId, workspaceId, kind: 'test', name: '執行與稿件歷史', description: '', tags: [], publishedVersionId: testVersions[0].id,
  activeEditingSession: { id: sessionId, status: 'active', draftRevision: draft.revision, updatedAt: at } };
const archived = { ...test, id: archivedId, name: '唯讀封存案例', archived: true, publishedVersionId: archivedVersions[0].id, activeEditingSession: null };

function summaries(rows, query, include = () => true) {
  assert.equal(query.get('view'), 'summary');
  assert.equal(query.get('limit'), '25');
  const after = query.get('after');
  const offset = after ? rows.findIndex((entry) => `cursor:${entry.id}` === after) + 1 : 0;
  assert.ok(!after || offset > 0, 'expected the previous response cursor');
  const remaining = rows.slice(offset).filter(include);
  return { items: remaining.slice(0, 25), nextAfter: remaining.length > 25 ? `cursor:${remaining[24].id}` : null };
}

function gate() {
  const entered = Promise.withResolvers(), release = Promise.withResolvers();
  return { entered, release };
}

const page = await browser.newPage({ viewport: { width: 1440, height: 1000 } });
page.setDefaultTimeout(10_000);
const calls = [], errors = [];
let previousFails = true, runPageFails = true;
let signedIn = false;
let partialReportAccess = 'allowed';
let batchGate, headGate;
page.on('pageerror', (error) => errors.push(error.message));

async function fixture(path, method, query, body) {
  const workspacePath = `/workspaces/${workspaceId}`;
  const testPath = `/tests/${testId}`;
  if (path === '/dev-login') { signedIn = true; return { user }; }
  if (path === '/me') return { user };
  if (path === '/workspaces') return { items: [workspace] };
  if (path === workspacePath + '/interactive-approvals') return { items: [], runProfiles: [] };
  if (path === workspacePath) return workspace;
  if (path === `${workspacePath}/tests`) return { items: [test] };
  if (path === `${workspacePath}/archived-tests`) return { items: [archived] };
  if (path === `${workspacePath}/run-activity`) {
    const view = query.get('view');
    if (view === 'summary') return { items: testRuns, testIds: [testId], cursor: 'baseline', nextAfter: null };
    if (view === 'changes') return {
      items: testRuns, testIds: [testId], cursor: 'baseline', completed: [], formalChanged: false, hasMore: false,
    };
    if (view === 'formal') return {
      items: testRuns.filter(run => run.kind === 'run').slice(0, 10).map(run => ({ ...run, testName: test.name })),
      nextAfter: null, weekly: { total: 0, passed: 0, unsuccessful: 0 },
    };
    return { items: testRuns };
  }
  if (path === `${testPath}/draft`) return draft;
  if (path === `${testPath}/editing-sessions/${sessionId}`) return { session: {
    id: sessionId, testId, workspaceId, status: 'active', sourceVersionId: test.publishedVersionId, sourceVersion: null,
    conversationId: 'chat', conversationSummary: null, contextRevision: 1, draft, summary,
    pendingRunIds: author.status === 'running' ? [author.id] : [], reclaimPending: false, publishedVersionId: null, createdAt: at, closedAt: null,
  } };
  if (path === `${testPath}/conversation`) {
    const message = { id: 'message', role: 'user', content: '保留本回合的草稿', createdAt: at, runId: author.id };
    const conversation = { id: 'chat', testId, editingSessionId: sessionId, activeRunId: author.status === 'running' ? author.id : null };
    if (query.get('view') === 'page') {
      return {
        ...conversation,
        messages: query.has('after') ? [] : [
          { id: 'previous', role: 'assistant', content: '上一輪驗證', createdAt: at, sequence: '1',
            hasProposedScript: false, validationRunId: failedValidation.id },
          { ...message, sequence: '2', hasProposedScript: false },
        ],
        nextCursor: null,
      };
    }
    return { ...conversation, messages: [message] };
  }
  if (path === `/runs/${running.id}/cancel` && method === 'POST') {
    running.status = 'cancelling';
    return running;
  }
  if (path === `/runs/${author.id}/continue` && method === 'POST') {
    assert.deepEqual(body, { editingSessionId: sessionId, revision: draft.revision });
    const created = run(testId, 501, -1, { kind: 'author', authorMode: 'edit', editingSessionId: sessionId, draftRevision: draft.revision, status: 'queued' });
    testRuns = [created, ...testRuns];
    return { run: created, conversationId: 'chat' };
  }
  if (path === `/runs/${validation.id}`) return validation;
  for (const runId of [validation.id, failedValidation.id]) {
    if (method === 'GET' && path === `/runs/${runId}/evidence`) {
      return { runId, delegated: false, artifacts: [], evidenceAllowsPublish: false };
    }
  }
  if (path === `/runs/${author.id}`) return { ...author, authorPartial: {
    reason: 'budget_exhausted', nextStep: '補齊剩餘斷言', appliedRevision: draft.revision, checkpoint: { scriptHash: 'a'.repeat(64), selfTestPassed: true },
  } };
  if (path === artifactPath(reportRun.id)) return { items: [
    { name: 'custom-report.json', kind: 'custom-report-index', size: 30, contentType: 'application/json', url: `/api${path}/custom-report.json` },
    reportArtifact(reportRun.id),
  ] };
  if (path === artifactPath(partialReportRun.id)) return { items: [
    partialReportAccess === 'wrong-mime' ? { ...reportArtifact(partialReportRun.id), contentType: 'application/json' }
      : reportArtifact(partialReportAccess === 'wrong-run' ? reportRun.id : partialReportRun.id),
    { name: traceName, size: 40, contentType: 'application/zip', url: `/api${path}/${traceName}` },
  ] };
  if (path === artifactPath(unavailableReportRun.id)) return { items: [] };

  const [, scope, owner, resource, recordId] = path.split('/');
  assert.ok(scope === 'tests' && (owner === testId || owner === archivedId), path);
  const live = owner === testId;
  if (!resource) return live ? test : archived;
  if (resource === 'versions') {
    const rows = live ? testVersions : archivedVersions;
    if (recordId) {
      const { previousVersionId, ...version } = rows.find(({ id }) => id === recordId);
      if (live && previousVersionId === null && previousFails) { previousFails = false; return null; }
      return version;
    }
    return summaries(rows.map(({ script, backgroundSummary, workspaceSettings, ...version }) => ({ ...version, description: version.description.split('\n', 1)[0] })), query);
  }
  if (resource === 'runs') {
    if (method === 'POST') {
      const created = run(testId, 500, 0, { status: 'queued' });
      testRuns = [created, ...testRuns];
      return created;
    }
    const rows = (live ? testRuns : archivedRuns).map(({ progressEvents, ...summary }) => summary);
    if (query.has('ids')) {
      assert.equal(query.toString().startsWith('view=summary&ids='), true);
      const ids = query.get('ids').split(',');
      assert.ok(ids.length <= 100 && !query.has('limit') && !query.has('active'));
      const response = { items: rows.filter(({ id }) => ids.includes(id)), nextAfter: null };
      if (batchGate && ids.includes(running.id)) {
        const current = batchGate; batchGate = undefined; current.entered.resolve(); await current.release.promise;
      }
      return response;
    }
    const active = query.get('active') === 'true';
    const scope = query.get('scope');
    const editing = query.get('editingSessionId');
    const response = summaries(rows, query, run => {
      if (active) return ['running', 'queued', 'cancelling'].includes(run.status);
      if (scope === 'formal') return run.kind === 'run';
      if (scope === 'editing') return run.kind !== 'run' && (!editing || run.editingSessionId === editing);
      return true;
    });
    if (live && scope === 'formal' && query.has('after') && runPageFails) { runPageFails = false; return null; }
    if (live && scope === 'formal' && !query.has('after') && headGate) {
      const current = headGate; headGate = undefined; current.entered.resolve(); await current.release.promise;
    }
    return response;
  }
  throw new Error(`Unhandled fixture request ${method} ${path}`);
}

await page.context().route('**/fixtures/playwright-report.html', route => route.fulfill({ contentType: 'text/html', body: '<title>Playwright report</title>' }));
await page.context().route('**/api/**', async (route) => {
  const { pathname, searchParams: query } = new URL(route.request().url());
  const method = route.request().method(), path = pathname.slice(4);
  calls.push({ path, method, query });
  if (path === '/me' && !signedIn) {
    await route.fulfill({ status: 401, json: { error: { message: '請先登入' } } });
    return;
  }
  if (pathname === reportPath(partialReportRun.id) && partialReportAccess === 'allowed') {
    await route.fulfill({ contentType: 'text/html; charset=utf-8',
      body: '<!doctype html><html lang="zh-Hant"><title>客製報告</title><h1>客製報告</h1><p>已保存送出前的證據</p><p>後續步驟未執行</p></html>' });
    return;
  }
  if (path === artifactPath(partialReportRun.id) && partialReportAccess === 'denied') {
    await route.fulfill({ status: 404, json: { error: { message: '查無此 Run' } } });
    return;
  }
  if (path === `/tests/${testId}/editing-sessions/${sessionId}/custom-report`) {
    await route.fulfill({ status: 404, json: { error: { message: '尚未提供客製報告設定' } } });
    return;
  }
  let data;
  try { data = await fixture(path, method, query, route.request().postDataJSON()); } catch (error) { errors.push(error.message); }
  await route.fulfill(data ? { json: data, status: method === 'POST' && path.endsWith('/runs') ? 202 : 200 }
    : { status: 503, json: { error: { message: '合成讀取失敗' } } });
});

try {
  await page.goto(web.href);
  await checkPage(page, 'login');
  await page.route('**/api/dev-login', route => route.fulfill({ status: 401, json: { error: { message: '登入失敗' } } }), { times: 1 });
  await page.locator('.login-button').click();
  await page.locator('#login-error').waitFor();
  await checkPage(page, 'error');
  await page.getByRole('button', { name: '登入', exact: true }).click();
  await page.locator('.test-item').filter({ hasText: test.name }).click();
  await page.getByText('覆寫後的完整說明 26', { exact: true }).waitFor();
  await checkPage(page, 'detail');
  const versionsPath = `/tests/${testId}/versions`;
  assert.deepEqual(calls.filter(({ path }) => path.startsWith(`${versionsPath}/`)).map(({ path }) => path), [`${versionsPath}/${test.publishedVersionId}`]);
  const history = page.locator('.versions-section');
  await history.getByRole('button', { name: '檢視版本 2', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: '版本詳情 · 版本 2' });
  await dialog.getByText('覆寫後的完整說明 2').waitFor();
  assert.equal(await dialog.getByText('這是第一個已發佈版本。').count(), 0);
  await dialog.getByRole('button', { name: '重新載入前一版' }).click();
  await dialog.getByText('revision 1 → revision 2 · 設定有變更').waitFor();
  assert.match(await dialog.getByLabel('腳本逐行差異').innerText(), /版本 1[\s\S]+版本 2/);
  await dialog.press('Escape');
  await history.getByRole('button', { name: '載入更多版本' }).click();
  await history.getByRole('button', { name: '檢視版本 1', exact: true }).waitFor();
  assert.equal(await history.locator('li[data-version-id]').count(), 26);
  const report = history.locator(`[data-version-id="${testVersions[24].id}"]`);
  await report.getByRole('button', { name: '載入驗證報告' }).click();
  assert.equal(await report.getByRole('link', { name: /查看版本驗證報告/ }).getAttribute('href'), new URL('/fixtures/playwright-report.html', web).href);

  const formal = page.locator('section[aria-labelledby="formal-history-title"]');
  const row = (id) => formal.locator(`[data-run-id="${id}"]`);
  await row(olderActive.at(-1).id).waitFor();
  assert.ok(calls.some(({ query }) => query.get('active') === 'true' && query.has('after')));
  const loadMore = formal.getByRole('button', { name: '載入更多執行紀錄' });
  await loadMore.click();
  await formal.getByText(/合成讀取失敗/).waitFor();
  await loadMore.click();
  await row(recentRuns.at(-1).id).waitFor();
  assert.equal(await row(olderActive[0].id).count(), 1);

  const delayedStatus = batchGate = gate();
  const authorBatch = page.waitForRequest((request) => new URL(request.url()).searchParams.get('ids')?.split(',').includes(author.id));
  await Promise.all([delayedStatus.entered.promise, authorBatch]);
  const firstBatch = calls.find(({ query }) => query.get('ids')?.split(',').includes(running.id));
  assert.equal(firstBatch.query.get('ids').split(',').length, 100);
  assert.equal(new URL((await authorBatch).url()).searchParams.get('ids').split(',').length, 2);
  await row(running.id).getByRole('button', { name: `取消執行任務 ${running.id}` }).click();
  await row(running.id).getByText('取消中', { exact: true }).waitFor();
  const statusResponse = page.waitForResponse((response) => new URL(response.url()).searchParams.get('ids')?.split(',').includes(running.id));
  delayedStatus.release.resolve();
  await (await statusResponse).finished();
  await page.evaluate(() => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve))));
  assert.equal(await row(running.id).getByText('取消中', { exact: true }).count(), 1);

  async function setHidden(hidden) {
    await page.evaluate((value) => {
      Object.defineProperty(document, 'hidden', { configurable: true, value });
      document.dispatchEvent(new Event('visibilitychange'));
    }, hidden);
  }
  await setHidden(true);
  const beforeHidden = calls.filter(({ path }) => path === `/tests/${testId}/runs`).length;
  const finishing = olderActive[0];
  Object.assign(finishing, { status: 'succeeded', reportUrl: '/fixtures/playwright-report.html' });
  running.status = 'cancelled';
  await page.waitForTimeout(2250);
  assert.equal(calls.filter(({ path }) => path === `/tests/${testId}/runs`).length, beforeHidden);
  await setHidden(false);
  await row(finishing.id).getByRole('link', { name: /開啟報告/ }).waitFor({ timeout: 1800 });
  await row(running.id).getByText('已取消', { exact: true }).waitFor();
  await row(recentRuns.at(-1).id).waitFor();

  const delayedHead = headGate = gate();
  await formal.getByRole('button', { name: '重新整理紀錄' }).click();
  await delayedHead.entered.promise;
  await page.getByRole('button', { name: '執行正式版本' }).click();
  await row(uuid(500)).waitFor();
  const headResponse = page.waitForResponse((response) => new URL(response.url()).pathname.endsWith(`/tests/${testId}/runs`) && !new URL(response.url()).searchParams.has('ids') && !new URL(response.url()).searchParams.has('active'));
  delayedHead.release.resolve();
  await headResponse;
  await formal.getByRole('button', { name: '重新整理紀錄' }).waitFor();
  await row(uuid(500)).waitFor();
  assert.deepEqual(calls.filter(({ path }) => path.startsWith('/runs/') && !path.endsWith('/cancel')).map(({ path }) => path), [`/runs/${validation.id}`]);

  const reportToggle = row(reportRun.id).getByRole('button', { name: '查看客製報告' });
  await reportToggle.press('Enter');
  assert.equal(await reportToggle.getAttribute('aria-expanded'), 'true');
  const customLink = row(reportRun.id).getByRole('link', { name: '開啟客製報告（新分頁）' });
  assert.equal(await customLink.getAttribute('href'), `${web.origin}${reportPath(reportRun.id)}`);
  assert.equal(await customLink.getAttribute('rel'), 'noopener noreferrer');
  await row(reportRun.id).getByRole('link', { name: '開啟報告（新分頁）' }).waitFor();

  await page.setViewportSize({ width: 390, height: 844 });
  const partialRow = row(partialReportRun.id);
  await partialRow.getByRole('button', { name: '查看報告與附件' }).click();
  await partialRow.getByText('客製報告的證據不完整。').waitFor();
  const popup = page.waitForEvent('popup');
  await partialRow.getByRole('link', { name: '開啟客製報告（新分頁）' }).click();
  const openedReport = await popup;
  await openedReport.getByText('已保存送出前的證據').waitFor();
  await openedReport.getByText('後續步驟未執行').waitFor();
  await openedReport.close();
  await page.setViewportSize({ width: 1440, height: 1000 });
  await partialRow.getByRole('link', { name: `下載 ${traceName.slice(5)}` }).waitFor();
  for (const badMetadata of ['wrong-run', 'wrong-mime']) {
    partialReportAccess = badMetadata;
    await partialRow.getByRole('button', { name: '重新載入附件' }).click();
    await partialRow.getByText('客製報告附件無法開啟。').waitFor();
    assert.equal(await partialRow.getByRole('link', { name: /開啟客製報告/ }).count(), 0);
  }
  partialReportAccess = 'denied';
  await partialRow.getByRole('button', { name: '重新載入附件' }).click();
  await partialRow.getByText(/查無此 Run/).waitFor();
  assert.equal(await partialRow.getByRole('link', { name: /開啟客製報告|下載 / }).count(), 0);

  const unavailableRow = row(unavailableReportRun.id);
  await unavailableRow.getByRole('button', { name: '查看客製報告' }).click();
  await unavailableRow.getByText('客製報告未能產生。').waitFor();
  await unavailableRow.getByText('通過', { exact: true }).waitFor();
  const disabledRow = row(disabledReportRun.id);
  await disabledRow.getByRole('link', { name: '開啟報告（新分頁）' }).waitFor();
  assert.equal(await disabledRow.getByRole('button', { name: '查看客製報告' }).count(), 0);

  await page.getByRole('tab', { name: /調整測試/ }).click();
  await page.getByRole('button', { name: '繼續調整', exact: true }).click();
  await page.getByRole('list', { name: 'AI 執行與分析步驟' }).getByText('正在讀取目前草稿內容…', { exact: true }).waitFor();
  const evidenceRow = page.locator(`#side-panel-runs [data-run-id="${validation.id}"]`);
  const toggle = evidenceRow.getByText('驗證方式與證據');
  const evidenceReads = () => calls.filter(({ path }) => path === `/runs/${validation.id}/evidence`).length;
  await toggle.waitFor();
  assert.equal(evidenceReads(), 0);
  await toggle.press('Enter');
  await evidenceRow.getByText(/此驗證未委派/).waitFor();
  assert.equal(evidenceReads(), 1);
  await toggle.press('Enter');
  const previous = page.getByRole('region', { name: '續接驗證' });
  const refresh = previous.getByRole('button', { name: '重新整理驗證紀錄' });
  await refresh.waitFor();
  testRuns.push(failedValidation);
  await refresh.click();
  await previous.getByText(/驗證未通過，可請 AI/).waitFor();
  assert.equal(await previous.getByRole('link', { name: /查看續接驗證報告/ }).getAttribute('href'),
    new URL(failedValidation.reportUrl, web).href);
  Object.assign(author, { status: 'succeeded', authorPartialReason: 'budget_exhausted', progressEvents: undefined });
  const partial = page.getByRole('region', { name: '部分完成與繼續' });
  await partial.getByText('下一步：補齊剩餘斷言').waitFor();
  await partial.getByText(/保留最後自我試跑通過的候選結果/).waitFor();
  assert.equal(calls.filter(({ path }) => path === `/runs/${author.id}`).length, 1);
  await partial.getByRole('button', { name: '繼續', exact: true }).click();
  await partial.waitFor({ state: 'hidden' });
  assert.equal(calls.filter(({ path, method }) => path === `/runs/${author.id}/continue` && method === 'POST').length, 1);

  await page.getByRole('button', { name: '更多功能' }).click();
  await page.getByRole('button', { name: '已封存測試', exact: true }).click();
  await page.getByRole('button', { name: new RegExp(archived.name) }).click();
  await page.getByText('覆寫後的完整說明 26', { exact: true }).waitFor();
  await checkPage(page, 'archive');
  await page.locator(`[data-run-id="${archivedPartial.id}"]`).getByText('部分完成 · 預算耗盡').waitFor();
  await formal.getByRole('button', { name: '載入更多執行紀錄' }).click();
  await row(archivedRuns.at(-1).id).waitFor();
  await history.getByRole('button', { name: '載入更多版本' }).click();
  await history.getByRole('button', { name: '檢視版本 1', exact: true }).click();
  await page.getByRole('dialog').getByText('這是第一個已發佈版本。').waitFor();
  assert.deepEqual(errors, []);
  console.log('PASS test history: cursor retries, cross-page diff, scoped custom reports and partial artifacts, 100-ID batches, hide/resume, stale reads, draft progress/continuation, archived history.');
} catch (error) {
  if (errors.length) console.error('Fixture errors:', errors);
  throw error;
} finally {
  await browser.close();
}
