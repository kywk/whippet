// W2-06 · docs/requirements/qa-workflow/{acceptance.md E01,E10–E12,qa-experience.md §W2-06}
// Build apps/web and set PLAYWRIGHT_MODULE=/absolute/index.mjs
// node apps/web/scripts/check-qa-w206.mjs /absolute/apps/web/dist [scenario]
// Synthetic Web rehearsal only. No listener, proxy, live mode or external credentials.
import assert from 'node:assert/strict';
import { mkdir, mkdtemp, readFile, writeFile } from 'node:fs/promises';
import { homedir } from 'node:os';
import { resolve } from 'node:path';
import { createHash } from 'node:crypto';

const pw = await import(process.env.PLAYWRIGHT_MODULE ?? 'playwright');
const dist = resolve(process.argv[2] ?? new URL('../dist', import.meta.url).pathname);
const index = await readFile(resolve(dist, 'index.html'));
const root = resolve(process.env.WHIPPET_QA_LOCAL ?? resolve(homedir(), 'workspace/tests/whippet/qa-workflow'));
await mkdir(root, { recursive: true });
const out = await mkdtemp(resolve(root, 'whippet-w206-round-'));
console.log(out);
const origin = 'https://w206.invalid';
const prompt = '訪客開啟晴日小舖，確認購物車是空的。柳橙氣泡飲一罐 60 元，加入一罐再增加一罐，每一步都檢查數量和合計。';
const titles = ['訪客空車 0 罐 NT$0', '加入柳橙氣泡飲 1 罐 NT$60', '增加至 2 罐 NT$120'];
const id = n => '00000000-0000-4000-8000-' + String(n).padStart(12, '0');
const workspaceId = id(1), testId = id(2), editingSessionId = id(3), planId = id(4), conversationId = id(5);
const ws = '/workspaces/' + workspaceId, test = '/tests/' + testId, planPath = '/plans/' + planId;
const name = '晴日小舖購物車';
const batch = 'b'.repeat(64);
const save = (file, data) => writeFile(out + '/' + file, JSON.stringify(data, null, 2));
const scenarios = ['E01', 'E10', 'E11-before', 'E11-after', 'E11-report', 'E12-before', 'E12-accepted',
  'E12-unsettled', 'E12-expired', 'E12-cancel', 'summary', 'missing', 'revoked', 'no-publish', 'other-tab', 'lost'];
// UI projections at the boundaries in acceptance.md. No scheduler or lease is emulated.
const interruptions = {
  'E11-before': { status: 'queued' },
  'E11-after': { status: 'running' },
  'E11-report': { status: 'collecting' },
  'E12-before': { status: 'queued', remote: true },
  'E12-accepted': { status: 'dispatched', taskId: id(20) },
  'E12-unsettled': { status: 'collecting', taskId: id(21) },
  'E12-expired': { status: 'cancelling', taskId: id(22) },
};
const selected = process.argv[3];
assert.ok(!selected || scenarios.includes(selected));

function reportHTML(run) {
  const quantities = [0, 1, 2], totals = [0, 60, run.status === 'failed' ? 100 : 120];
  const rows = quantities.flatMap((q, i) => [
    '數量 預期 ' + i + ' 實際 ' + q,
    '合計 預期 NT$' + i * 60 + ' 實際 NT$' + totals[i],
  ]);
  return '<meta charset="utf-8"><h1>合成報告 ' + run.id + ' ' + run.status +
    '</h1><details><summary>展開斷言</summary><ol>' + rows.map(r => '<li>' + r + '</li>').join('') + '</ol></details>';
}

// Respond only to the SPA. Every write must come from a browser action.
async function fixture(context, identity, log) {
  const admin = identity === 'dev-workspace-admin';
  const createdAt = new Date().toISOString();
  const user = { id: identity, role: 'none', name: admin ? 'Workspace Admin' : 'QA User',
    permissions: { createWorkspace: false, manageUsers: false, manageSuperAdmins: false } };
  const workspace = { id: workspaceId, name: 'W2-06 合成演練', revision: 1, authorizationRevision: 1,
    lifecycle: 'active', scopeStatus: 'confirmed', management: { state: 'active', revision: 1, archiveMode: null,
      archiveStartedAt: null, archivedAt: null }, settings: null, sites: [], siteReadiness: [], conversationId: id(6),
    activeRunId: null, currentProposal: null, defaultTestUrl: '', timeoutMs: 60000, roles: [], secretsAvailable: false,
    permissions: { manageTests: true, manageSettings: admin, manageMembers: admin, manageWorkspaceAdmins: false, manageAgentTokens: false },
    capabilities: Object.fromEntries(['aiExploration','aiExecution','manualExecution','credentialLogin'].map(k => [k, { available: true, reason: null }])) };
  const s = { phase: 'empty', writes: [], published: false, created: false, runs: [], messages: [] };
  const draft = { testId, editingSessionId, revision: 1, script: '', scriptOrigin: 'ai', updatedAt: createdAt };
  const base = { workspaceId, testId, editingSessionId, createdAt, draftRevision: 1, authorEngine: 'builtin', scriptOrigin: 'ai' };
  const author = { ...base, id: id(7), kind: 'author', authorMode: 'edit', status: 'succeeded' };
  const summary = { planId, planRevision: 1, runId: id(8), batchHash: batch, status: 'succeeded', stale: false,
    publishReady: true, message: null, name, description: '核對三組數量及合計', backgroundSummary: '訪客購物車', candidates: [] };
  const version = { ...draft, id: id(9), script: '// synthetic', validationRunId: id(10), summaryRunId: summary.runId,
    description: summary.description, backgroundSummary: summary.backgroundSummary, previousVersionId: null, createdAt };
  let signedIn = false, sequence = 0;
  function resource() {
    return { id: testId, workspaceId, kind: 'usecase', name, tags: [], publishedVersionId: s.published ? version.id : null,
      activeEditingSession: s.published ? null : { id: editingSessionId, draftRevision: 1, status: 'active', updatedAt: createdAt } };
  }
  const states = {
    plan: ['draft','awaiting_confirmation',['confirm_plan','edit_plan']],
    running: ['running','running',['cancel','view_progress']],
    waiting: ['running','reconciling',['refresh'],'result_unknown'],
    cancelling: ['running','reconciling',['refresh'],'user_cancelled'],
    cancelled: ['stopped','blocked',[],'user_cancelled'],
    expired: ['stopped','blocked',['revalidate'],'lease_expired'],
    E10: ['stopped','blocked',['view_difference'],'assertion_failed'],
    summary: ['composed','blocked',['retry_summary'],'invalid_output'],
    preparing: ['composed','preparing',['view_progress']],
    missing: ['composed','blocked',[],'missing_report'],
    restricted: ['composed','ready_to_publish',['review']],
    ready: ['composed','ready_to_publish',['review','publish']],
    changed: ['composed','blocked',[],'snapshot_mismatch'],
    done: ['done','published',['run_version','edit']],
  };
  function plan() {
    if (!states[s.phase]) return null;
    const [status, phase, actions, reasonCode] = states[s.phase];
    const pending = !s.validation;
    const taskId = interruptions[log.scenario]?.taskId;
    const stages = titles.map((title, i) => ({ id: 'cart' + i, title, action: 'reuse', moduleVersionId: id(30+i),
      status: pending ? 'pending' : 'ready', args: {} }));
    return { id: planId, testId, editingSessionId, revision: 1, baseRevision: 1, contextRevision: 1, stages, status,
      validationRunId: s.validation?.id, workflow: { planId, testId, editingSessionId, revision: 1, planRevision: 1,
        contextRevision: 1, sequence: ++sequence, phase, actions, reasonCode, lastProgressAt: createdAt, delayed: phase === 'reconciling',
        completedStages: pending ? 0 : 3, stageId: pending ? 'cart0' : undefined, bundleHash: batch, taskId,
        runId: status === 'composed' ? summary.runId : s.validation?.id ?? author.id } };
  }
  s.summaryAccess = allowed => { summary.publishReady = allowed; };
  s.interrupt = point => {
    s.phase = 'waiting';
    s.validation = { ...base, id: id(10), kind: 'validation', status: point.status };
    s.runs.unshift(s.validation);
    log.events.push({ phase: s.phase, point, run: s.validation, at: Date.now() });
  };
  s.complete = phase => {
    const status = phase === 'E10' ? 'failed' : phase === 'expired' ? 'cancelled' : 'succeeded';
    const run = { ...base, id: id(10), kind: 'validation', status, finishedAt: createdAt };
    if (!['missing','expired'].includes(phase)) run.reportUrl = '/reports/' + run.id + '/index.html';
    if (phase === 'E10') run.error = '預期 120 元，實際 100 元。';
    if (phase === 'summary') Object.assign(summary, { status: 'failed', publishReady: false });
    s.phase = phase;
    s.validation = run;
    s.runs = [run, ...s.runs.filter(item => item.id !== run.id)];
    Object.assign(draft, { validationRunId: run.id, validationStatus: status, script: version.script });
    log.events.push({ phase, run, at: Date.now() });
  };
  async function respond(route) {
    const req = route.request(), url = new URL(req.url()), path = url.pathname, q = url.searchParams;
    assert.equal(url.origin, origin);
    if (path === '/') return route.fulfill({ body: index, contentType: 'text/html' });
    if (/^\/(?:assets\/[\w.-]+|theme\.js)$/.test(path)) return route.fulfill({ path: dist + path });
    const report = s.runs.find(r => r.reportUrl === path);
    if (report) return route.fulfill({ body: reportHTML(report), contentType: 'text/html' });
    assert.ok(path.startsWith('/api/'), path);
    const p = path.slice(4), method = req.method();
    const reply = (json, status = 200) => route.fulfill({ json, status });
    const event = { method, p, phase: s.phase, at: Date.now() };
    log.requests.push(event);
    if (p === '/dev-login' && method === 'POST') {
      assert.equal(req.postDataJSON().userId, identity);
      signedIn = true;
      return reply({ user });
    }
    if (!signedIn) return reply({ error: { message: '請登入' } }, 401);
    if (method === 'POST') {
      assert.ok(!admin);
      const body = req.postDataJSON();
      s.writes.push(p);
      if (p === ws + '/tests') {
        assert.deepEqual(body, { kind: 'usecase' });
        assert.ok(!s.created);
        s.created = true;
        return reply(resource(), 201);
      }
      assert.ok(s.created);
      if (p === test + '/messages') {
        assert.equal(body.editingSessionId, editingSessionId);
        assert.equal(body.content, s.receipt ? '保留原預期，補充訪客身分' : prompt);
        event.requestId = req.headers()['idempotency-key'];
        assert.match(event.requestId, /^[a-f0-9-]{36}$/);
        s.receipt = { requestId: event.requestId, sequence: 1, state: 'accepted' };
        s.messages.push({ id: id(40+s.messages.length), sequence: String(s.messages.length+1), role: 'user',
          content: body.content, createdAt, hasProposedScript: false });
        if (s.messages.length > 1) { s.phase = 'changed'; summary.stale = true; summary.publishReady = false; }
        if (log.scenario === 'lost') return route.abort('failed');
        return reply(s.receipt, 202);
      }
      if (p === planPath + '/confirm') {
        assert.equal(s.phase, 'plan');
        assert.deepEqual(body, { confirmed: true, planRevision: 1 });
        s.phase = 'running';
        return reply({ plan: plan() });
      }
      if (p === planPath + '/cancel') {
        assert.equal(s.phase, 'running');
        s.phase = 'cancelling';
        return reply({ plan: plan() });
      }
      if (p === planPath + '/summary') {
        assert.equal(s.phase, 'summary');
        assert.deepEqual(body, { planRevision: 1, validationRunId: id(10) });
        s.phase = 'preparing';
        return reply({ run: { ...author, id: id(12), authorMode: 'summary', status: 'queued' } }, 202);
      }
      if (p === planPath + '/publish') {
        assert.equal(s.phase, 'ready');
        assert.deepEqual(body, { confirmed: true, planRevision: 1, summaryRunId: summary.runId });
        s.phase = 'done';
        s.published = true;
        return reply({ usecaseVersion: version, moduleVersions: [] });
      }
      if (p === test + '/runs') {
        assert.ok(s.published);
        assert.equal(body.versionId, version.id);
        const run = { ...base, editingSessionId: null, draftRevision: undefined, versionId: version.id,
          id: id(13), kind: 'run', status: 'succeeded', finishedAt: createdAt, reportUrl: '/reports/' + id(13) + '/index.html' };
        s.runs.unshift(run);
        log.events.push({ run, at: Date.now() });
        return reply(run, 202);
      }
    }
    assert.equal(method, 'GET', p);
    if (p === '/me') return reply({ user });
    if (p === ws + '/interactive-reviews' || p === ws + '/interactive-approvals') return reply({}, 404);
    if (p === '/workspaces') return reply({ items: [workspace] });
    if ([ws, ws + '/settings'].includes(p)) return reply(workspace);
    if (p === ws + '/tests') return reply({ items: s.created ? [resource()] : [] });
    if (p === ws + '/run-activity') return reply({ items: [], cursor: '1', testIds: s.created ? [testId] : [],
      completed: [], formalChanged: false, hasMore: false, nextAfter: null, weekly: { total: 0, passed: 0, unsuccessful: 0 } });
    if (s.receipt && p === ws + '/message-requests/' + s.receipt.requestId + '/events') {
      assert.equal(q.get('after'), '1');
      await new Promise(resolve => setTimeout(resolve, 50));
      if (!s.dispatch) return route.fulfill({ status: 204 }).catch(() => {});
      return reply({ type: 'receipt', id: s.receipt.requestId, sequence: 2 });
    }
    if (s.receipt && p === ws + '/message-requests/' + s.receipt.requestId) {
      if (s.dispatch && s.phase === 'empty') {
        s.phase = 'plan';
        s.runs.push(author);
        Object.assign(s.receipt, { state: 'dispatched', sequence: 2, conversationId, runId: author.id });
      }
      return reply(s.receipt);
    }
    if (p === test) return reply(resource());
    if (p === test + '/draft') return reply(draft);
    if ([test + '/editing-session', test + '/editing-sessions/' + editingSessionId].includes(p))
      return reply({ session: { id: editingSessionId, workspaceId, testId, status: 'active', contextRevision: 1, draft,
        sourceVersionId: null, sourceVersion: null, conversationId, conversationSummary: null, summary: null,
        pendingRunIds: [], reclaimPending: false, publishedVersionId: null, createdAt, closedAt: null } });
    if (p === test + '/conversation') return reply({ id: conversationId, testId, editingSessionId, nextCursor: null,
      messages: s.messages.filter(m => Number(m.sequence) > Number(q.get('after'))), messageRequest: s.receipt });
    if (p === test + '/plan') return s.revoked ? reply({ error: { code: 'forbidden', message: '權限已移除' } }, 403) : reply({ plan: plan() });
    if (p === planPath + '/summary') return reply({ summary });
    if (p === test + '/versions') return reply({ items: s.published ? [version] : [], nextAfter: null });
    if (s.published && p === test + '/versions/' + version.id) return reply(version);
    if (p === test + '/runs') return reply({ nextAfter: null, items: s.runs.filter(r =>
      (!q.has('ids') || q.get('ids').split(',').includes(r.id)) && (!q.has('editingSessionId') || r.editingSessionId === editingSessionId) &&
      (q.get('scope') !== 'formal' || r.kind === 'run') && (q.get('active') !== 'true' || r.status === 'queued')) });
    if (p.endsWith('/artifacts')) return reply({ items: [] });
    if (s.validation && p === '/runs/' + s.validation.id + '/evidence') {
      return reply({ runId: s.validation.id, delegated: false, artifacts: [], evidenceAllowsPublish: false, blockedReason: '' });
    }
    const run = s.runs.find(r => p === '/runs/' + r.id);
    if (run) return reply(run);
    throw Error(method + ' ' + p);
  }
  await context.routeWebSocket('**/*', socket => { log.errors.push('unexpected socket'); return socket.close(); });
  await context.route('**/*', route => respond(route).catch(error => {
    log.errors.push(error.message);
    return route.abort().catch(() => {});
  }));
  return s;
}

async function walk(browser, engine, width, scenario) {
  const tag = [engine, width, scenario].join('-');
  const started = Date.now(), identity = scenario === 'admin' ? 'dev-workspace-admin' : 'dev-qa';
  const log = { tag, scenario, identity, synthetic: true, workspaceId, testId, editingSessionId, planId, started, events: [], requests: [], actions: [], errors: [], decisions: 0 };
  const context = await browser.newContext({ viewport: { width, height: 860 }, serviceWorkers: 'block', reducedMotion: 'reduce' });
  context.setDefaultTimeout(6500);
  context.on('page', tab => tab.on('pageerror', error => log.errors.push(error.message)));
  const s = await fixture(context, identity, log);
  let page = await context.newPage();
  const button = name => page.getByRole('button', { name, exact: true }).first();
  const card = () => page.locator('.conversation-plan');
  const box = () => card().getByRole('checkbox');
  const see = text => card().getByText(text).first().waitFor();
  const snap = async (label, tab = page) => {
    log.events.push({ label, at: Date.now(), text: await tab.locator('body').innerText() });
    await tab.screenshot({ path: out + '/' + tag + '-' + label + '.png', animations: 'disabled' });
  };
  async function act(label, target = button(label), key) {
    const at = Date.now();
    if (key) await target.press(key);
    else await target.click();
    log.actions.push({ label, key: key ?? 'click', at, ms: Date.now()-at });
  }
  async function reload(label) {
    log.actions.push({ label, key: 'reload', at: Date.now() });
    await page.reload();
  }
  async function openReport(link, number, failed = false) {
    const [tab] = await Promise.all([context.waitForEvent('page'), act('開啟完整報告', link)]);
    await tab.waitForURL(origin + '/reports/' + id(number) + '/index.html');
    await act('展開斷言', tab.locator('summary'));
    await tab.locator('li').last().waitFor();
    await snap('report-' + number, tab);
    assert.deepEqual(await tab.locator('li').allInnerTexts(), [
      '數量 預期 0 實際 0', '合計 預期 NT$0 實際 NT$0', '數量 預期 1 實際 1', '合計 預期 NT$60 實際 NT$60',
      '數量 預期 2 實際 2', failed ? '合計 預期 NT$120 實際 NT$100' : '合計 預期 NT$120 實際 NT$120',
    ]);
    await tab.close();
    log.actions.push({ label: '關閉報告分頁', key: 'close', at: Date.now() });
  }
  const expected = [ws + '/tests', test + '/messages', planPath + '/confirm'];
  async function blocked(label) {
    await snap(label);
    assert.equal(await card().getByRole('button', { name: /確認發佈|開始製作測試|請 AI 修正/ }).count(), 0);
    assert.equal(await box().count(), 0);
    assert.deepEqual(s.writes, expected);
  }
  async function exercise() {
    await page.goto(origin);
    await page.locator('#dev-identity').selectOption(identity);
    log.actions.push({ label: identity, key: 'select', at: Date.now() });
    await act('登入');
    if (width < 600) await act('測試列表');
    await button('新增測試').waitFor();
    assert.equal(await page.locator('.test-item').count(), 0);
    await snap('empty');
    if (scenario === 'admin') return;
    await act('新增測試');
    const input = page.locator('#author-message:focus');
    await input.fill(prompt);
    log.actions.push({ label: '輸入需求', key: 'fill', at: Date.now() });
    const sent = Date.now();
    await act('送出需求', page.locator('#author-message'), 'Enter');
    if (scenario === 'lost') {
      await button('取消訊息').waitFor();
      assert.ok(log.requests.some(r => r.p === ws + '/message-requests/' + s.receipt.requestId));
      await snap('lost');
      await reload('回應遺失後重整');
    }
    await button('取消訊息').waitFor();
    log.receiptVisibleMs = Date.now() - sent;
    if (scenario === 'E01') {
      await reload('受理後重整');
      await button('取消訊息').waitFor();
    }
    s.dispatch = true;
    await button('開始製作測試').waitFor();
    assert.deepEqual(await card().locator('li strong').allInnerTexts(), titles);
    await snap('plan');
    await act('開始製作測試', button('開始製作測試'), 'Enter');
    await see('正在製作測試');
    log.decisions++;
    assert.deepEqual(s.writes, expected);
    if (scenario === 'lost') return;
    if (scenario === 'E01') {
      const url = page.url();
      await page.close();
      page = await context.newPage();
      await page.goto(url);
      if (width < 600) await act('測試列表');
      await act('重開原案例', page.locator('.test-item').filter({ hasText: name }));
      log.actions.push({ label: '離開後重開原案例', key: 'reopen', at: Date.now() });
      await see('正在製作測試');
      await reload('製作中重整');
      await see('正在製作測試');
      await snap('resumed');
    }
    if (scenario === 'E12-cancel') {
      await act('取消計畫');
      expected.push(planPath + '/cancel');
      await see(/取消中，正在等待回收/);
      await blocked('cancelling');
      s.phase = 'cancelled';
      await act('查詢進度');
      await see(/已依要求停止/);
      await reload('取消後重整');
      await see(/不會自動續跑/);
      return blocked('cancelled');
    }
    if (interruptions[scenario]) {
      await context.setOffline(true);
      await see(/重新連線中/);
      await snap('offline');
      s.interrupt(interruptions[scenario]);
      await context.setOffline(false);
      await see(/正在核對這次執行結果/);
      assert.equal(await card().getByRole('button', { name: /重新驗證|繼續|重試/ }).count(), 0);
      await blocked('unknown');
      assert.ok(log.requests.some(r => r.phase === 'waiting' && r.p === '/runs/' + id(10)));
      const reads = log.requests.length;
      await Promise.all([page.waitForResponse(r => r.url().includes(test + '/plan')), act('查詢進度')]);
      await see(/正在核對這次執行結果/);
      assert.ok(log.requests.slice(reads).some(r => r.p === test + '/plan'));
      if (scenario === 'E12-expired') {
        // A stale server can advertise the removed revalidate action.
        // Preserve the cancelled run and reject the unknown action even after reload.
        s.complete('expired');
        await act('查詢進度');
        await see(/無法辨識目前進度/);
        assert.equal(await button('重新驗證').count(), 0);
        await blocked('expired');
        await reload('重整過期驗證');
        await see(/無法辨識目前進度/);
        assert.equal(await button('重新驗證').count(), 0);
        assert.equal(s.runs.find(r => r.id === id(10)).status, 'cancelled');
        assert.equal(s.runs.filter(r => r.kind === 'validation').length, 1);
        return blocked('expired-reload');
      }
    }
    s.complete(['E10','missing','summary'].includes(scenario) ? scenario : 'ready');
    if (scenario === 'E10') {
      await card().locator('.plan-result').getByText('預期 120 元，實際 100 元。').waitFor();
      await act('查看差異', card().locator('summary').filter({ hasText: '查看差異' }));
      await blocked('difference');
      return openReport(card().getByRole('link', { name: /查看原始報告/ }), 10, true);
    }
    if (scenario === 'summary') {
      await see(/只重新整理摘要/);
      await blocked('summary-failed');
      await act('重新產生摘要');
      expected.push(planPath + '/summary');
      await see('正在整理摘要');
      return blocked('summary-retry');
    }
    if (scenario === 'missing') {
      await see(/缺少驗證報告/);
      await act('查詢進度');
      await see(/尚未取得報告/);
      return blocked('missing');
    }
    await box().waitFor();
    await see('核對三組數量及合計');
    assert.deepEqual(s.writes, expected);
    if (scenario === 'no-publish') {
      await act('核對', box(), 'Space');
      assert.ok(await box().isChecked());
      s.phase = 'restricted';
      s.summaryAccess(false);
      await act('查詢進度');
      await see('請核對摘要與發佈資格');
      await blocked('publish-removed');
      s.phase = 'ready';
      s.summaryAccess(true);
      await act('查詢進度');
      await box().waitFor();
      assert.equal(await box().isChecked(), false);
      assert.ok(await button('確認發佈').isDisabled());
      return snap('restored');
    }
    if (scenario === 'revoked' || scenario === 'other-tab') {
      await act('核對', box(), 'Space');
      assert.ok(await box().isChecked());
      if (scenario === 'revoked') s.revoked = true;
      else {
        const other = await context.newPage();
        await other.goto(page.url());
        await act('第二分頁開啟原案例', other.locator('.test-item').filter({ hasText: name }));
        await other.locator('.conversation-plan input').waitFor();
        const edit = other.locator('#author-message');
        await edit.fill('保留原預期，補充訪客身分');
        await act('另一分頁送出修改', edit, 'Enter');
        await other.getByRole('button', { name: '取消訊息' }).waitFor();
        expected.push(test + '/messages');
      }
      await act('查詢進度');
      await page.getByText(s.revoked ? /無權讀取計畫/ : /摘要已過期/).first().waitFor();
      return blocked('invalidated');
    }
    if (scenario !== 'E01') return snap('recovered');
    await reload('待發佈重整');
    await box().waitFor();
    assert.ok(await button('確認發佈').isDisabled());
    await act('查看驗證報告', button('查看驗證報告'), 'Enter');
    await openReport(page.getByRole('dialog').getByRole('link'), 10);
    await act('關閉報告', page.keyboard, 'Escape');
    await act('核對', box(), 'Space');
    assert.ok(await box().isChecked());
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    await snap('review');
    await act('確認發佈', button('確認發佈'), 'Enter');
    await button('執行測試').waitFor();
    log.decisions++;
    expected.push(planPath + '/publish');
    assert.deepEqual(s.writes, expected);
    await snap('published');
    await act('執行測試');
    expected.push(test + '/runs');
    const link = page.locator('a[href*="' + id(13) + '"]').first();
    await link.waitFor();
    await snap('formal');
    await openReport(link, 13);
    assert.equal(log.decisions, 2);
  }
  try {
    await exercise();
    if (scenario !== 'admin') assert.deepEqual(s.writes, expected);
    if (scenario === 'E01') {
      assert.ok(log.requests.some(r => r.method === 'GET' && r.p === '/runs/' + id(10) + '/evidence'),
        '應讀取原驗證 Run 的證據');
    }
    assert.deepEqual(log.errors, []);
    log.ui = 'PASS';
  } catch (error) {
    log.ui = 'FAIL';
    log.failure = error.stack;
    process.exitCode = 1;
    await snap('failure').catch(() => {});
  } finally {
    await context.close();
    log.durationMs = Date.now()-started;
    log.clicks = log.actions.filter(a => a.key === 'click').length;
    log.writes = s.writes;
    log.keys = log.actions.filter(a => ['Enter','Space','Escape'].includes(a.key)).length;
    log.operations = log.actions.length;
    await save(tag + '.json', log);
    console.log(tag, log.ui, log.failure?.split('\n')[0] ?? '', log.errors.slice(0,2));
  }
}

await save('scope.json', { candidate: process.env.WHIPPET_QA_CANDIDATE ?? 'local', indexSHA256: createHash('sha256').update(index).digest('hex'),
  started: new Date().toLocaleString('zh-TW', { timeZone: 'Asia/Taipei' }), mode: 'synthetic UI only',
  human: 'UNVERIFIED', assistance: 'UNVERIFIED', realModel: 'BLOCKED', worker: 'UNVERIFIED', corgi: 'UNVERIFIED' });
for (const engine of ['chromium','webkit']) {
  const browser = await pw[engine].launch({ executablePath: engine === 'webkit' ? process.env.WEBKIT_EXECUTABLE : process.env.CHROMIUM_EXECUTABLE });
  try {
    await save(engine + '.json', { version: browser.version() });
    if (!selected) await walk(browser, engine, 1280, 'admin');
    const queue = (selected ? [selected] : scenarios).filter(key => engine === 'chromium' || key === 'E01')
      .flatMap(key => (key === 'E01' ? [1280,390] : [1280]).map(width => [width, key]));
    async function consume() {
      while (queue.length) await walk(browser, engine, ...queue.shift());
    }
    await Promise.all([consume(), consume(), consume()]);
  } finally { await browser.close(); }
}
