// Build the Web app and serve its preview on port 5187 before running this fixture.
import assert from 'node:assert/strict';

const { chromium } = await import(process.env.PLAYWRIGHT_MODULE ?? new URL('../../../runtimes/worker/node_modules/playwright/index.mjs', import.meta.url));
const browser = await chromium.launch({ headless: true, executablePath: process.env.CHROMIUM_EXECUTABLE });
const origin = process.env.WHIPPET_FIXTURE_ORIGIN ?? 'http://127.0.0.1:5187';
const at = '2026-12-01T00:00:00Z';
const uuid = (number) => `00000000-0000-4000-8000-${String(number).padStart(12, '0')}`;
const workspaceId = uuid(1), testId = uuid(2), sessionId = uuid(3), versionId = uuid(4);
const draftRevision = 7, conversationId = 'cr2-conversation';
const workspacePath = `/api/workspaces/${workspaceId}`, testPath = `/api/tests/${testId}`;
const sessionPath = `${testPath}/editing-sessions/${sessionId}`, reportPath = `${sessionPath}/custom-report`;
const user = { id: 'dev-qa', name: 'QA', role: 'none', permissions: { createWorkspace: false, manageUsers: false, manageSuperAdmins: false } };
const workspace = { siteReadiness: [], management: { state: 'active', revision: 1, archiveMode: null, archiveStartedAt: null, archivedAt: null },
  id: workspaceId, name: 'CR2 Fixture', revision: 1, authorizationRevision: 1, lifecycle: 'active', scopeStatus: 'confirmed',
  settings: null, conversationId: 'workspace-chat', activeRunId: null, currentProposal: null, sites: [], defaultTestUrl: '', timeoutMs: 60000,
  roles: [], secretsAvailable: false, permissions: { manageTests: true, manageSettings: false, manageMembers: false, manageWorkspaceAdmins: false, manageAgentTokens: false },
  capabilities: Object.fromEntries(['aiExploration', 'aiExecution', 'manualExecution', 'credentialLogin'].map((key) => [key, { available: true, reason: null }])),
};
const test = { id: testId, workspaceId, kind: 'test', name: '訂單提交驗證', description: '', tags: [], publishedVersionId: versionId,
  activeEditingSession: { id: sessionId, status: 'active', draftRevision, updatedAt: at } };
const script = '// Synthetic order scenario';
const version = { id: versionId, testId, revision: 6, script, createdAt: at, description: '訂單提交', backgroundSummary: '訂單驗證', summaryRunId: uuid(901), editingSessionId: sessionId, validationRunId: uuid(900), previousVersionId: null, scriptOrigin: 'manual' };
const state = { draftRevision, stateRevision: 0, validationReady: false, behaviorConfirmed: false, decision: 'undecided' };
const itemA = { id: 'before', stepId: 'submit-order', timing: 'before', title: '提交前的購物車', capture: 'page' };
const itemB = { id: 'after', stepId: 'submit-order', timing: 'after', title: '訂單總額', capture: 'element', target: '#receipt', highlight: '#order-total' };
let serial = 10;
const runs = [];
const receipts = new Map();
function addRun(fields) {
  const number = ++serial;
  const run = { id: uuid(number), testId, workspaceId, editingSessionId: sessionId, draftRevision,
    kind: 'validation', authorEngine: 'builtin', status: 'succeeded', createdAt: new Date(Date.parse(at) + number * 1000).toISOString(), scriptOrigin: 'manual', ...fields };
  runs.unshift(run);
  return run;
}
let validation = addRun({ status: 'failed' });
const messages = [], previews = new Map(), previewWrites = [], decisions = [];
const errors = [];
let signedIn = false, freshEvidenceCount = 0, loseNextPreviewResponse = false;

function draft() {
  return { testId, editingSessionId: sessionId, revision: draftRevision, script, updatedAt: at, scriptOrigin: 'manual',
    validationRunId: validation.id, validationStatus: validation.status, reportUrl: validation.reportUrl };
}

function createPreview(body) {
  previewWrites.push(body);
  assert.equal(body.revision, draftRevision);
  assert.match(body.requestId, /^[0-9a-f-]{36}$/);
  const recorded = [...previews.values()].find((entry) => entry.requestId === body.requestId);
  if (recorded) return recorded.preview;
  assert.equal(body.stateRevision, state.stateRevision);
  assert.ok(state.behaviorConfirmed && state.decision === 'configure' && state.candidate);
  const source = body.sourcePreviewId ? previews.get(body.sourcePreviewId) : undefined;
  if (body.sourcePreviewId) assert.ok(source, 'a presentation update must reference the previous preview');
  const run = source?.run ?? addRun({ status: 'queued', customReportEnabled: true });
  const id = uuid(200 + previews.size);
  const preview = { id, draftRevision, evidenceRunId: run.id, settings: structuredClone(state.candidate),
    status: source ? 'ready' : 'pending', runStatus: run.status, sourcePreviewId: body.sourcePreviewId };
  previews.set(id, { preview, run, requestId: body.requestId, pollCount: 0, evidenceNumber: source ? 0 : ++freshEvidenceCount });
  state.latestPreviewId = id;
  state.stateRevision++;
  return preview;
}

function readPreview(id) {
  const entry = previews.get(id);
  assert.ok(entry, `unknown preview ${id}`);
  const { preview, run, evidenceNumber } = entry;
  if (preview.status === 'pending' && ++entry.pollCount > 1) {
    preview.status = evidenceNumber === 2 ? 'partial' : 'ready';
    run.status = evidenceNumber === 2 ? 'failed' : 'succeeded';
    preview.runStatus = run.status;
  }
  if (preview.status !== 'pending') {
    const artifactDir = `/api/runs/${preview.evidenceRunId}/artifacts`;
    preview.indexUrl = `${artifactDir}/custom-report.json`;
    preview.reportUrl = `${artifactDir}/${preview.sourcePreviewId ? `custom-report-preview-${id}.html` : 'custom-report.html'}`;
    run.customReportStatus = preview.status;
  }
  return preview;
}

async function useFixture(route) {
  const { pathname: path, searchParams: query } = new URL(route.request().url());
  const method = route.request().method();
  const body = route.request().postDataJSON();
  const respond = (data, status = 200) => route.fulfill({ status, json: data });
  const items = (rows) => respond({ items: rows });
  const history = (rows) => respond({ items: rows, nextAfter: null });
  if (path === '/api/me') return signedIn ? respond({ user }) : respond({ error: { message: '請先登入' } }, 401);
  if (path === '/api/dev-login') { signedIn = true; return respond({ user }); }
  if (path === '/api/users') return items([user]);
  if (path === '/api/workspaces') return items([workspace]);
  if (path === workspacePath + '/interactive-approvals') return respond({ items: [], runProfiles: [] });
  if (path === workspacePath) return respond(workspace);
  if (path === `${workspacePath}/tests`) return items([test]);
  if (path === `${workspacePath}/run-activity`) {
    if (query.get('view') === 'formal') return respond({ items: [], nextAfter: null, weekly: { total: 0, passed: 0, unsuccessful: 0 } });
    return respond({ items: [], testIds: [testId], cursor: 'fixture', nextAfter: null, completed: [], formalChanged: false, hasMore: false });
  }
  if (method === 'GET' && path.endsWith('/events')) {
    const receipt = receipts.get(path.slice(0, -'/events'.length));
    assert.ok(receipt && receipt.sequence > Number(query.get('after')));
    return respond({ type: 'receipt', id: receipt.requestId, sequence: receipt.sequence });
  }
  if (receipts.has(path)) return respond(receipts.get(path));
  if (runs.some(run => path === `/api/runs/${run.id}`)) return respond(runs.find(run => path === `/api/runs/${run.id}`));
  if (path === testPath) return respond(test);
  if (path === `${testPath}/versions`) return history([version]);
  if (path === `${testPath}/versions/${versionId}`) return respond(version);
  if (path === `${testPath}/runs`) {
    if (query.has('ids')) return history(runs.filter(({ id }) => query.get('ids').split(',').includes(id)));
    if (query.has('active')) return history(runs.filter(({ status }) => status === 'queued'));
    return history(query.get('scope') === 'formal' ? [] : runs);
  }
  if (path === sessionPath) return respond({ session: {
    id: sessionId, testId, workspaceId, status: 'active', sourceVersionId: versionId, sourceVersion: null, conversationId,
    conversationSummary: null, contextRevision: 1, draft: draft(), pendingRunIds: [], reclaimPending: false,
    summary: state.validationReady ? { runId: uuid(150 + messages.length), status: 'succeeded', revision: draftRevision,
      validationRunId: validation.id, description: '驗收摘要', backgroundSummary: '背景', validForCurrentDraft: true } : null,
    publishedVersionId: null, createdAt: at, closedAt: null,
  } });
  if (path === `${testPath}/draft`) return respond(draft());
  if (path === `${testPath}/draft/validate` && method === 'POST') {
    assert.deepEqual(body, { editingSessionId: sessionId, revision: draftRevision });
    validation = addRun({ reportUrl: '/fixtures/playwright-report.html' });
    state.validationReady = true;
    return respond(validation, 202);
  }
  if (path === `${testPath}/conversation`) {
    const since = Number(query.get('after') ?? 0);
    return respond({ id: conversationId, testId, editingSessionId: sessionId, nextCursor: null, messages: messages.filter(({ sequence }) => Number(sequence) > since) });
  }
  if (path === `${testPath}/messages` && method === 'POST') {
    assert.equal(body.revision, draftRevision);
    assert.ok(state.behaviorConfirmed && state.decision === 'configure');
    const options = new Map([
      ['提交前後各拍一張，框出訂單總額', [itemA, itemB]],
      ['把訂單總額移到第一項，標題改成應付金額', [{ ...itemB, title: '應付金額' }, itemA]],
      ['把應付金額改成提交前取證', [{ ...itemB, title: '應付金額', timing: 'before' }, itemA]],
      ['只保留測試摘要', []],
    ]);
    assert.ok(options.has(body.content), body.content);
    const run = addRun({ kind: 'author', authorMode: 'edit', authorRepliedOnly: true });
    for (const [role, content] of [['user', body.content], ['assistant', '已保存這次客製報告設定。']]) {
      const sequence = String(messages.length + 1);
      messages.push({ id: `message-${sequence}`, sequence, role, content, createdAt: at, runId: run.id, hasProposedScript: false });
    }
    state.candidate = { schemaVersion: 1, items: options.get(body.content) };
    state.stateRevision++;
    const requestId = route.request().headers()['idempotency-key'];
    assert.match(requestId, /^[0-9a-f-]{36}$/);
    receipts.set(`${workspacePath}/message-requests/${requestId}`, { requestId, state: 'dispatched', sequence: 3, conversationId, runId: run.id });
    return respond({ requestId, state: 'accepted', sequence: 1, actions: ['cancel'] }, 202);
  }
  if (path === reportPath && method === 'GET') return respond(state);
  if (path === `${reportPath}/decision` && method === 'POST') {
    assert.deepEqual(body, { revision: draftRevision, stateRevision: state.stateRevision, action: body.action });
    assert.ok(state.validationReady);
    decisions.push(body.action);
    if (body.action === 'confirm_behavior') state.behaviorConfirmed = true;
    else {
      assert.ok(state.behaviorConfirmed);
      if (body.action === 'configure') state.decision = 'configure';
      else {
        assert.ok(['skip', 'discard'].includes(body.action));
        state.decision = 'skip'; delete state.candidate; delete state.latestPreviewId;
      }
    }
    state.stateRevision++;
    return respond(state);
  }
  if (path === `${reportPath}/previews` && method === 'POST') {
    const preview = createPreview(body);
    if (loseNextPreviewResponse) {
      loseNextPreviewResponse = false;
      return respond({ error: { message: '暫時讀不到已接受的結果' } }, 503);
    }
    return respond(preview, 202);
  }
  if (path.startsWith(`${reportPath}/previews/`)) return respond(readPreview(path.split('/').at(-1)));
  const saved = [...previews.values()].find(({ preview }) => preview.reportUrl === path)?.preview;
  if (saved) return route.fulfill({ contentType: 'text/html; charset=utf-8', body: '<!doctype html><html lang="zh-Hant"><title>客製報告預覽</title><h1>客製報告預覽</h1><p>合成報告內容</p></html>' });
  throw new Error(`Unhandled fixture endpoint ${method} ${path}`);
}

const page = await browser.newPage({ viewport: { width: 1440, height: 1000 } });
page.setDefaultTimeout(12_000);
page.on('pageerror', (error) => errors.push(error.message));
await page.context().route('**/fixtures/playwright-report.html', route => route.fulfill({ contentType: 'text/html', body: '<title>Playwright report</title>' }));
await page.context().route('**/api/**', async (route) => {
  try { await useFixture(route); }
  catch (error) { errors.push(error.message); await route.fulfill({ status: 500, json: { error: { message: error.message } } }); }
});

async function openEditor() {
  await page.getByRole('list', { name: '測試案例' }).getByRole('button', { name: new RegExp(`^${test.name}`) }).click();
  await page.getByRole('tab', { name: /調整測試/ }).click();
  await page.getByRole('button', { name: '繼續調整', exact: true }).click();
  await page.getByRole('textbox', { name: '測試需求或修改訊息' }).waitFor();
}

async function discuss(content) {
  await page.getByRole('textbox', { name: '測試需求或修改訊息' }).fill(content);
  await page.getByRole('button', { name: '送出訊息', exact: true }).click();
  await page.getByRole('log').getByText(content, { exact: true }).waitFor();
}

try {
  await page.goto(origin);
  await page.getByRole('button', { name: '登入', exact: true }).click();
  const more = page.getByRole('button', { name: '更多功能', exact: true });
  await more.click();
  const workspaceOption = page.getByRole('group', { name: '切換工作區' }).getByRole('button', { name: workspace.name, exact: true });
  assert.equal(await workspaceOption.getAttribute('aria-current'), 'true');
  await more.click();
  await openEditor();
  await page.getByRole('tab', { name: '驗證與發佈' }).click();
  const validationPanel = page.getByRole('region', { name: '驗證', exact: true });
  await validationPanel.getByText('失敗', { exact: true }).waitFor();
  assert.equal(await page.getByRole('button', { name: '確認腳本行為正確' }).count(), 0);
  assert.equal(await page.getByRole('button', { name: '略過', exact: true }).count(), 0);
  await validationPanel.getByRole('button', { name: '驗證此 revision' }).click();
  const confirm = page.getByRole('button', { name: '確認腳本行為正確' });
  await confirm.waitFor();
  assert.equal(await page.getByText('要為這份測試設定客製報告嗎？').count(), 0);
  await confirm.press('Enter');
  const reportHeading = page.getByRole('heading', { name: '客製報告', exact: true });
  await reportHeading.waitFor();
  assert.equal(await reportHeading.evaluate((node) => node === document.activeElement), true);
  await page.getByRole('button', { name: '略過', exact: true }).click();
  await page.getByText('已略過客製報告。可照常檢視發佈資格。').waitFor();
  await page.getByRole('checkbox', { name: /確認發佈 revision 7/ }).check();
  assert.equal(await page.getByRole('button', { name: '確認發佈 revision 7' }).isEnabled(), true);

  await page.reload();
  await page.getByRole('textbox', { name: '測試需求或修改訊息' }).waitFor();
  await page.getByText('已略過客製報告。可照常檢視發佈資格。').waitFor();
  assert.equal(await page.getByText('要為這份測試設定客製報告嗎？').count(), 0);
  assert.deepEqual(decisions, ['confirm_behavior', 'skip']);
  await page.getByRole('button', { name: '改為設定客製報告' }).click();

  const report = page.getByRole('region', { name: '客製報告', exact: true });
  await discuss('提交前後各拍一張，框出訂單總額');
  const evidence = report.getByRole('list', { name: '取證清單' });
  await evidence.getByText('#order-total', { exact: true }).waitFor();
  assert.match(await evidence.innerText(), /提交前的購物車[\s\S]+訂單總額/);
  loseNextPreviewResponse = true;
  await report.getByRole('button', { name: '試跑預覽', exact: true }).click();
  await report.getByText('正在試跑並準備預覽…').waitFor();
  const original = [...previews.values()][0].preview;
  const previewLink = report.getByRole('link', { name: '開啟客製報告預覽（新分頁）' });
  const popup = page.waitForEvent('popup');
  await previewLink.click();
  const reportDocument = await popup;
  await reportDocument.getByRole('heading', { name: '客製報告預覽' }).waitFor();
  await reportDocument.close();
  assert.equal(previewWrites.length, 1, 'a lost response must recover from GET without issuing another POST');

  await discuss('把訂單總額移到第一項，標題改成應付金額');
  await report.getByRole('button', { name: '更新預覽' }).waitFor();
  assert.equal(await previewLink.count(), 0);
  assert.match(await evidence.innerText(), /應付金額[\s\S]+提交前的購物車/);
  await report.getByRole('button', { name: '更新預覽' }).click();
  await report.getByText('沿用先前的試跑證據').waitFor();
  assert.equal(previewWrites[1].sourcePreviewId, original.id);
  assert.equal(freshEvidenceCount, 1);
  assert.match(await previewLink.getAttribute('href'), new RegExp(`${original.evidenceRunId}/artifacts/custom-report-preview-`));
  await page.reload();
  await page.getByRole('textbox', { name: '測試需求或修改訊息' }).waitFor();
  await report.getByText('沿用先前的試跑證據').waitFor();
  await previewLink.waitFor();
  assert.equal(previewWrites.length, 2, 'opening the conversation must restore the saved preview');

  await discuss('把應付金額改成提交前取證');
  await report.getByRole('button', { name: '試跑預覽', exact: true }).click();
  await report.getByText(/部分取證缺漏/).waitFor();
  assert.equal(previewWrites[2].sourcePreviewId, undefined);
  assert.equal(freshEvidenceCount, 2);
  await report.getByText('失敗', { exact: true }).waitFor();
  await previewLink.waitFor();
  await page.getByRole('tab', { name: '驗證與發佈' }).click();
  await validationPanel.getByText('通過', { exact: true }).waitFor();
  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole('button', { name: '收合右側面板', exact: true }).click();

  await discuss('只保留測試摘要');
  await report.getByText('此報告只呈現測試摘要。').waitFor();
  assert.equal(await previewLink.count(), 0);
  await report.getByRole('button', { name: '試跑預覽', exact: true }).click();
  await previewLink.waitFor();
  assert.equal(freshEvidenceCount, 3);
  await report.getByRole('button', { name: '放棄客製報告' }).click();
  await report.getByText('已略過客製報告。可照常檢視發佈資格。').waitFor();
  assert.equal(await previewLink.count(), 0);
  await page.setViewportSize({ width: 1440, height: 1000 });
  await page.reload();
  await page.getByRole('textbox', { name: '測試需求或修改訊息' }).waitFor();
  await report.getByText('已略過客製報告。可照常檢視發佈資格。').waitFor();
  assert.deepEqual(errors, []);
  console.log('PASS CR2 custom report: QA gating, skip/reopen, conversation, real-run and reuse requests, lost-response recovery, partial and summary-only previews, discard.');
} catch (error) {
  if (errors.length) console.error('Fixture errors:', errors);
  throw error;
} finally {
  await browser.close();
}
