import { as, step, expect, eq, rid, uuid, psql, result, sleep, log, api, st } from './e2e-lib.mjs';

const TERMINAL = new Set(['succeeded', 'failed', 'cancelled', 'canceled', 'timed_out', 'rejected', 'expired']);

export async function waitRun(U, runId, label, ms = 240000) {
  const end = Date.now() + ms; let last;
  while (Date.now() < end) {
    const r = await U.get(`/api/runs/${runId}`);
    last = r.json?.status;
    if (TERMINAL.has(last)) return r.json;
    await sleep(1500);
  }
  throw new Error(`${label}: run ${runId} not terminal, last=${last}`);
}

export async function sectionB(ctx) {
  const AA = ctx.users['aa-a-admin'];
  if ((process.env.QA_W1_WORKAROUND || '').includes('d1')) {
    await step('B0', 'WORKAROUND D1 (obsolete after 32dd062): placeholder gateway row', 'workaround', async () => {
      psql(`INSERT INTO workspace_gateway_configs(workspace_id,corgi_workspace_id,corgi_project_id,key_nonce,key_ciphertext) VALUES('${ctx.wsA}','qa-w1-placeholder','qa-w1-placeholder','\\x00','\\x00')`);
    });
  }
  const interview = async content => {
    const ws = (await AA.get(`/api/workspaces/${ctx.wsA}`)).json;
    const conv = (await AA.get(`/api/workspaces/${ctx.wsA}/conversation`)).json;
    const m = await AA.post(`/api/workspaces/${ctx.wsA}/messages`, { content, revision: ws.revision, contextRevision: conv.contextRevision }, { headers: { 'Idempotency-Key': uuid() } });
    eq(m.status, 202, 'accept ' + m.text);
    let runId;
    for (let i = 0; i < 60 && !runId; i++) {
      await sleep(1000);
      runId = (await AA.get(`/api/workspaces/${ctx.wsA}/message-requests/${m.json.requestId}`)).json?.runId;
    }
    expect(runId, 'interview run id');
    const run = await waitRun(AA, runId, 'interview');
    return { runId, run };
  };
  await step('B1', 'interview turn 1: ask scope (workspace-author via managed Responses source)', 'sim', async () => {
    const { runId, run } = await interview(`我想測試晴日小舖購物站：${st.shops.ok.origin} （另有 ${st.shops.bad.origin} 為錯價對照站）。`);
    ctx.interviewRun1 = runId; result.ids.interviewRun1 = runId;
    eq(run.status, 'succeeded', 'run status ' + JSON.stringify(run).slice(0, 300));
    const conv = (await AA.get(`/api/workspaces/${ctx.wsA}/conversation`)).json;
    expect(JSON.stringify(conv.messages).includes('請問每個站要測訪客'), 'assistant question present');
    return { runId, status: run.status };
  });
  await step('B2', 'interview turn 2: answer scope -> proposal', 'sim', async () => {
    const { runId, run } = await interview('兩個站都只測訪客，不需要登入。');
    result.ids.interviewRun2 = runId;
    eq(run.status, 'succeeded', 'run status ' + JSON.stringify(run).slice(0, 300));
    const ws = (await AA.get(`/api/workspaces/${ctx.wsA}`)).json;
    expect(ws.currentProposal, 'currentProposal: ' + JSON.stringify(ws).slice(0, 600));
    ctx.proposal = ws.currentProposal;
    return { runId, proposal: JSON.stringify(ws.currentProposal).slice(0, 500) };
  });
}

export async function sectionB3(ctx) {
  const AA = ctx.users['aa-a-admin'];
  await step('B3', 'human confirms proposal and scope (sites become workspace scope)', 'real', async () => {
    const p = ctx.proposal;
    const r = await AA.post(`/api/workspaces/${ctx.wsA}/proposals/${p.id}/confirm`, { baseRevision: p.baseRevision, confirmed: true });
    eq(r.status, 200, 'confirm ' + r.text.slice(0, 400));
    let ws = (await AA.get(`/api/workspaces/${ctx.wsA}`)).json;
    const out = { afterConfirm: { scopeStatus: ws.scopeStatus, lifecycle: ws.lifecycle, sites: ws.sites } };
    if (ws.scopeStatus !== 'confirmed') {
      const c = await AA.post(`/api/workspaces/${ctx.wsA}/proposals/${p.id}/confirm-scope`, { baseRevision: ws.revision, confirmed: true });
      out.confirmScope = { status: c.status, body: c.text.slice(0, 300) };
      ws = (await AA.get(`/api/workspaces/${ctx.wsA}`)).json;
      out.afterScope = { scopeStatus: ws.scopeStatus, lifecycle: ws.lifecycle, sites: ws.sites };
    }
    return out;
  });
}

export async function sectionC(ctx) {
  const Q = ctx.users['aa-a-qa'];
  ctx.T = {};
  const mkTest = async (key, name) => {
    const r = await Q.post(`/api/workspaces/${ctx.wsA}/tests`, { name, description: name });
    eq(r.status, 201, 'create test ' + r.text.slice(0, 300));
    const es = await Q.post(`/api/tests/${r.json.id}/editing-session`, {});
    expect(es.status === 200 || es.status === 201, 'editing session ' + es.text.slice(0, 300));
    ctx.T[key] = { id: r.json.id, session: es.json.session.id };
    return ctx.T[key];
  };
  await step('C1', 'QA creates test T1 and asks the author (test-author via managed Chat source)', 'sim', async () => {
    const t = await mkTest('t1', 'T1 兩罐合計（正常站）');
    const d = (await Q.get(`/api/tests/${t.id}/draft`)).json;
    const m = await Q.post(`/api/tests/${t.id}/messages`, { editingSessionId: t.session, content: `請建立測試：開啟 ${st.shops.ok.origin} ，加入兩罐柳橙氣泡飲，數量應為 2、合計應為 NT$120。完成後請求驗證。`, revision: d.revision }, { headers: { 'Idempotency-Key': uuid() } });
    eq(m.status, 202, 'message ' + m.text.slice(0, 300));
    let runId;
    for (let i = 0; i < 60 && !runId; i++) { await sleep(1000); runId = (await Q.get(`/api/workspaces/${ctx.wsA}/message-requests/${m.json.requestId}`)).json?.runId; }
    expect(runId, 'author run id');
    ctx.T.t1.authorRun = runId; result.ids.t1AuthorRun = runId;
    const run = await waitRun(Q, runId, 'T1 author');
    const draft = (await Q.get(`/api/tests/${t.id}/draft`)).json;
    return { runId, status: run.status, draft: JSON.stringify(draft).slice(0, 1500) };
  });
}

export async function sectionC2(ctx) {
  const Q = ctx.users['aa-a-qa'];
  const T1 = ctx.T.t1;
  const reportOf = async (runId) => {
    const arts = (await Q.get(`/api/runs/${runId}/artifacts`)).json;
    const names = (arts.items || arts.artifacts || arts).map?.(a => a.name || a) || [];
    return { names };
  };
  await step('C2', 'T1 validation (real worker run, local Manager) succeeds; report available', 'real', async () => {
    const d = (await Q.get(`/api/tests/${T1.id}/draft`)).json;
    T1.validationRun = d.validationRunId; result.ids.t1ValidationRun = d.validationRunId;
    const run = await waitRun(Q, d.validationRunId, 'T1 validation');
    eq(run.status, 'succeeded', 'validation ' + JSON.stringify(run).slice(0, 500));
    const rep = await reportOf(d.validationRunId);
    return { runId: d.validationRunId, status: run.status, artifacts: rep.names, run: JSON.stringify(run).slice(0, 600) };
  });

  await step('C3', 'T2 (manual script vs. wrong-price shop): validation fails on the assertion; report shows 120 vs 100', 'real', async () => {
    const r = await Q.post(`/api/workspaces/${ctx.wsA}/tests`, { name: 'T2 兩罐合計（錯價站）', description: 'wrong price fixture' });
    eq(r.status, 201, 'create T2');
    const es = await Q.post(`/api/tests/${r.json.id}/editing-session`, {});
    const t = ctx.T.t2 = { id: r.json.id, session: es.json.session.id };
    const { spec } = await import('./brain.mjs');
    const d = (await Q.get(`/api/tests/${t.id}/draft`)).json;
    const put = await Q.put(`/api/tests/${t.id}/draft`, { editingSessionId: t.session, revision: d.revision, script: spec(st.shops.bad.origin, '晴日小舖（錯價站）：兩罐合計 NT$120') });
    expect(put.status === 200 || put.status === 201, 'put draft ' + put.status + put.text.slice(0, 300));
    const d2 = (await Q.get(`/api/tests/${t.id}/draft`)).json;
    const v = await Q.post(`/api/tests/${t.id}/draft/validate`, { editingSessionId: t.session, revision: d2.revision });
    eq(v.status, 202, 'validate ' + v.text.slice(0, 300));
    const runId = v.json.id || v.json.runId; t.validationRun = runId; result.ids.t2ValidationRun = runId;
    const run = await waitRun(Q, runId, 'T2 validation');
    eq(run.status, 'failed', 'expected failed: ' + JSON.stringify(run).slice(0, 500));
    const arts = (await Q.get(`/api/runs/${runId}/artifacts`)).json;
    const text = JSON.stringify(run) + JSON.stringify(arts);
    return { runId, status: run.status, run: JSON.stringify(run).slice(0, 800), artifacts: JSON.stringify(arts).slice(0, 600), mentions120and100: /120/.test(text) && /100/.test(text) };
  });
}

export async function sectionD(ctx) {
  const Q = ctx.users['aa-a-qa'];
  const { t1, t2 } = ctx.T;
  const text = async (runId, name) => (await Q.get(`/api/runs/${runId}/artifacts/${name}`)).text;
  await step('D1', 'failed report inspected: expected NT$120 vs actual NT$100', 'real', async () => {
    const items = (await Q.get(`/api/runs/${t2.validationRun}/artifacts`)).json.items;
    const md = items.find(i => i.name.endsWith('.md'));
    const body = md ? await text(t2.validationRun, md.name) : '';
    expect(/120/.test(body) && /100/.test(body), 'report mentions 120 and 100: ' + body.slice(0, 400));
    return { artifact: md?.name, excerpt: body.slice(0, 500) };
  });
  await step('D2', 'T2 (failed validation) cannot be summarised/published', 'real', async () => {
    const d = (await Q.get(`/api/tests/${t2.id}/draft`)).json;
    const s = await Q.post(`/api/tests/${t2.id}/draft/summary`, { editingSessionId: t2.session, revision: d.revision, validationRunId: t2.validationRun });
    expect(s.status >= 400, 'summary for failed validation must be refused, got ' + s.status + s.text.slice(0, 200));
    const p = await Q.post(`/api/tests/${t2.id}/publish`, { editingSessionId: t2.session, revision: d.revision, summaryRunId: t1.validationRun, confirmed: true });
    expect(p.status >= 400, 'publish must be refused, got ' + p.status);
    const tst = (await Q.get(`/api/tests/${t2.id}`)).json;
    expect(!tst.publishedVersionId, 'T2 has no published version');
    return { summary: s.status + ' ' + s.text.slice(0, 200), publish: p.status + ' ' + p.text.slice(0, 200) };
  });
  await step('D3', 'T1: acceptance summary (qa-author, zero tools) then human publish', 'sim', async () => {
    const d = (await Q.get(`/api/tests/${t1.id}/draft`)).json;
    const s = await Q.post(`/api/tests/${t1.id}/draft/summary`, { editingSessionId: t1.session, revision: d.revision, validationRunId: t1.validationRun });
    expect(s.status === 202 || s.status === 201 || s.status === 200, 'summary ' + s.status + s.text.slice(0, 300));
    const sid = s.json.run.id; result.ids.t1SummaryRun = sid;
    const run = await waitRun(Q, sid, 'T1 summary');
    eq(run.status, 'succeeded', 'summary run');
    const p = await Q.post(`/api/tests/${t1.id}/publish`, { editingSessionId: t1.session, revision: d.revision, summaryRunId: sid, confirmed: true });
    eq(p.status, 201, 'publish ' + p.text.slice(0, 300));
    const tst = (await Q.get(`/api/tests/${t1.id}`)).json;
    expect(tst.publishedVersionId || tst.published, 'published version present: ' + JSON.stringify(tst).slice(0, 300));
    return { summaryRun: sid, version: JSON.stringify(p.json).slice(0, 300) };
  });
  await step('D4', 'official Run of the published T1 (no model involved)', 'real', async () => {
    const before = (await fetch(`http://127.0.0.1:${st.ports.fakeHttp}/__stats`).then(r => r.json())).upstreamRequests;
    const r = await Q.post(`/api/tests/${t1.id}/runs`, {});
    eq(r.status, 202, 'run ' + r.text.slice(0, 300));
    result.ids.t1OfficialRun = r.json.id;
    const run = await waitRun(Q, r.json.id, 'T1 official');
    eq(run.status, 'succeeded', 'official run ' + run.status);
    const after = (await fetch(`http://127.0.0.1:${st.ports.fakeHttp}/__stats`).then(r => r.json())).upstreamRequests;
    eq(after, before, 'official Run must not call a model');
    return { runId: r.json.id, status: run.status };
  });
}

export async function sectionE(ctx, workers) {
  const Q = ctx.users['aa-a-qa'], S = ctx.users['aa-super'];
  const BQ = ctx.users['aa-b-qa'], BA = ctx.users['aa-b-admin'];
  const fstats = () => fetch(`http://127.0.0.1:${st.ports.fakeHttp}/__stats`).then(r => r.json());
  const mkT = async (name) => {
    const r = await Q.post(`/api/workspaces/${ctx.wsA}/tests`, { name, description: name });
    const es = await Q.post(`/api/tests/${r.json.id}/editing-session`, {});
    return { id: r.json.id, session: es.json.session.id };
  };
  const ask = async (t, content, U = Q) => {
    const d = (await U.get(`/api/tests/${t.id}/draft`)).json;
    const m = await U.post(`/api/tests/${t.id}/messages`, { editingSessionId: t.session, content, revision: d.revision }, { headers: { 'Idempotency-Key': uuid() } });
    if (m.status !== 202) return { m };
    let runId;
    for (let i = 0; i < 40 && !runId; i++) { await sleep(500); runId = (await U.get(`/api/workspaces/${ctx.wsA}/message-requests/${m.json.requestId}`)).json?.runId; }
    return { m, runId };
  };
  const runInfo = async runId => (await Q.get(`/api/runs/${runId}`)).json;
  const waitStatus = async (runId, pred, label, ms = 60000) => {
    const end = Date.now() + ms; let r;
    while (Date.now() < end) { r = await runInfo(runId); if (pred(r.status)) return r; await sleep(500); }
    throw new Error(`${label}: status ${r?.status}`);
  };
  const ok = st.shops.ok.origin;

  await fetch(`http://127.0.0.1:${st.ports.fakeHttp}/__config`, { method: 'POST', body: JSON.stringify({ delayMs: 40000 }) });
  const t3 = await mkT('T3 慢速作者'), t4 = await mkT('T4 第二筆');
  await step('E1', 'capacity 1: second author task is not claimed until the cancelled one is reclaimed', 'real', async () => {
    const a = await ask(t3, `【慢】請建立測試：開啟 ${ok} ，加入兩罐，合計 NT$120。`);
    expect(a.runId, 'run1 ' + JSON.stringify(a.m?.text).slice(0, 200));
    await waitStatus(a.runId, s => s === 'running', 'run1 running');
    result.ids.capRun1 = a.runId;
    const b = await ask(t4, `請建立測試：開啟 ${ok} ，加入兩罐，合計 NT$120。`);
    expect(b.runId, 'run2 ' + JSON.stringify(b.m?.text).slice(0, 200));
    result.ids.capRun2 = b.runId;
    await sleep(6000);
    const r1 = await runInfo(a.runId), r2 = await runInfo(b.runId);
    expect(r1.status === 'running', 'run1 still running: ' + r1.status);
    expect(r2.status === 'queued', 'run2 must stay queued while run1 holds the slot: ' + r2.status);
    const live = workers.currentCount();
    eq(live, 1, 'live worker containers while run1 runs');
    const c = await Q.post(`/api/runs/${a.runId}/cancel`, {});
    expect(c.status < 300, 'cancel ' + c.status + c.text.slice(0, 200));
    const seenCancelling = [];
    const t0 = Date.now();
    let r2mid;
    while (Date.now() - t0 < 90000) {
      const x = await runInfo(a.runId); seenCancelling.push(x.status);
      const y = await runInfo(b.runId);
      if (!['cancelled', 'canceled', 'failed', 'succeeded'].includes(x.status) && y.status !== 'queued') r2mid = `run2 ${y.status} while run1 ${x.status}`;
      if (['cancelled', 'canceled'].includes(x.status)) break;
      await sleep(500);
    }
    expect(!r2mid, 'run2 started before run1 reclaimed: ' + r2mid);
    const fin1 = await runInfo(a.runId);
    expect(['cancelled', 'canceled'].includes(fin1.status), 'run1 final ' + fin1.status);
    const fin2 = await waitRun(Q, b.runId, 'run2');
    return { run1: { id: a.runId, final: fin1.status, observed: [...new Set(seenCancelling)] }, run2: { id: b.runId, final: fin2.status, startedAt: fin2.startedAt }, run1Finished: fin1.finishedAt, peakWorkers: workers.peak() };
  });
  await fetch(`http://127.0.0.1:${st.ports.fakeHttp}/__config`, { method: 'POST', body: JSON.stringify({ delayMs: 25000 }) });

  await step('E2', 'workspace B cannot read A sources / assignments / tests / runs / reports, or use A sources', 'real', async () => {
    const out = {};
    const probe = async (label, p) => { const r = await p; out[label] = r.status; expect(r.status === 403 || r.status === 404, `${label} expected 403/404 got ${r.status}`); expect(!/fake Responses|fake Chat|sk-fake/.test(r.text), `${label} leaked`); };
    await probe('B qa reads A source', BQ.get(`/api/workspaces/${ctx.wsA}/agent-sources/${ctx.srcResp}`));
    await probe('B admin reads A source via A', BA.get(`/api/workspaces/${ctx.wsA}/agent-sources/${ctx.srcResp}`));
    await probe('B admin reads A source via B', BA.get(`/api/workspaces/${ctx.wsB}/agent-sources/${ctx.srcResp}`));
    await probe('B admin reads A assignments', BA.get(`/api/workspaces/${ctx.wsA}/agent-assignments`));
    await probe('B qa reads A test', BQ.get(`/api/tests/${ctx.T.t1.id}`));
    await probe('B qa reads A run', BQ.get(`/api/runs/${result.ids.t1OfficialRun}`));
    await probe('B qa reads A run report', BQ.get(`/api/runs/${result.ids.t1OfficialRun}/artifacts`));
    await probe('B qa messages A test', BQ.post(`/api/tests/${ctx.T.t1.id}/messages`, { editingSessionId: ctx.T.t1.session, content: 'x', revision: 1 }, { headers: { 'Idempotency-Key': uuid() } }));
    const own = (await BA.get(`/api/workspaces/${ctx.wsB}/agent-sources`)).json;
    expect(!/fake Responses|fake Chat/.test(JSON.stringify(own)), 'B list leaks A sources');
    const cur = (await BA.get(`/api/workspaces/${ctx.wsB}/agent-assignments`)).json;
    const use = await BA.put(`/api/workspaces/${ctx.wsB}/agent-assignments`, { requestId: rid('asg'), expectedRevision: cur.revision, assignments: [{ role: 'qa-author', sourceId: ctx.srcChat }] });
    out['B assigns A source'] = use.status; expect(use.status >= 400 && use.status < 500, 'B must not assign ungranted source: ' + use.status + use.text.slice(0, 200));
    const msg = await BQ.post(`/api/workspaces/${ctx.wsB}/messages`, { content: '測試', revision: 1, contextRevision: 0 }, { headers: { 'Idempotency-Key': uuid() } });
    out['B author without assignment'] = msg.status + ' ' + msg.text.slice(0, 120);
    expect(msg.status >= 400, 'B has no agent: author must be refused');
    return out;
  });

  await step('E3', 'revoke grant: running run is cancelled, new author tasks are refused, no upstream traffic after', 'real', async () => {
    await fetch(`http://127.0.0.1:${st.ports.fakeHttp}/__config`, { method: 'POST', body: JSON.stringify({ delayMs: 40000 }) });
    const t5 = await mkT('T5 撤權');
    const a = await ask(t5, `【慢】請建立測試：開啟 ${ok} ，加入兩罐，合計 NT$120。`);
    expect(a.runId, 'run');
    result.ids.revokeRun = a.runId;
    await waitStatus(a.runId, s => s === 'running', 'running');
    const pol = (await S.get('/api/admin/agent-policy')).json;
    const r = await S.put('/api/admin/agent-policy', { requestId: rid('pol'), expectedRevision: pol.policy.revision, allowedOrigins: pol.policy.allowedOrigins,
      allowWorkspaceDirect: pol.policy.allowWorkspaceDirect, allowWorkspaceExternal: pol.policy.allowWorkspaceExternal, defaults: {},
      grants: [{ sourceId: ctx.srcResp, workspaces: [{ workspaceId: ctx.wsA, roles: ['workspace-setup'] }] }, { sourceId: ctx.srcChat, workspaces: [] }] });
    eq(r.status, 200, 'revoke ' + r.text.slice(0, 200));
    const tRev = Date.now();
    const fin = await waitStatus(a.runId, s => ['cancelled', 'canceled', 'failed'].includes(s), 'revoked run terminal', 90000);
    const cancelMs = Date.now() - tRev;
    await sleep(2000);
    const before = (await fstats()).upstreamRequests;
    const t6 = await mkT('T6 撤權後');
    const n = await ask(t6, `請建立測試：開啟 ${ok} ，加入兩罐。`);
    await sleep(4000);
    const after = (await fstats()).upstreamRequests;
    expect(n.m.status >= 400 && !n.runId, 'new author task after revoke must be refused, got ' + n.m.status + ' ' + n.m.text.slice(0, 200));
    eq(after, before, 'upstream requests after revoke');
    const asg = (await ctx.users['aa-a-admin'].get(`/api/workspaces/${ctx.wsA}/agent-assignments`)).json;
    return { revokedRunFinal: fin.status, cancelMs, newTask: n.m.status + ' ' + n.m.text.slice(0, 200), assignmentsAfter: JSON.stringify(asg).slice(0, 400), upstreamBefore: before, upstreamAfter: after };
  });
}

export async function sectionF(ctx, workers) {
  await workers.stop();
  await step('F1', 'records: zero Corgi traffic/config, Worker env has no provider key', 'real', async () => {
    const { sh } = await import('./lib.mjs');
    const out = {};
    const tables = ['corgi_links', 'workspace_gateway_configs', 'gateway_author_dispatches'];
    for (const t of tables) { const n = psql(`SELECT count(*) FROM ${t}`); out['rows:' + t] = n; eq(n, '0', t); }
    out['remote dispatch rows with corgi ids'] = psql(`SELECT count(*) FROM agent_dispatches WHERE remote ? 'corgiTaskId' OR remote ? 'taskId'`);
    const lsof = sh('lsof', ['-nP', '-a', '-p', String(st.pids.server), '-iTCP'], { allowFail: true }).stdout;
    const peers = [...new Set([...lsof.matchAll(/->([0-9.]+:\d+)/g)].map(m => m[1]))];
    out.serverTcpPeers = peers;
    const allowed = new Set(['127.0.0.1:25499']);
    const unexpected = peers.filter(p => !allowed.has(p) && !p.startsWith('127.0.0.1:') );
    eq(unexpected, [], 'unexpected server peers (non-loopback)');
    const logText = (await import('node:fs')).readFileSync(st.dir + '/../logs/server.log', 'utf8');
    out.serverLogMentionsCorgi = /corgi|agent.?gateway/i.test(logText);
    const workersSeen = [...workers.seen.values()];
    out.workerContainers = workersSeen.map(w => ({ id: w.id, run: w.runId, attempt: w.attemptId, cmd: w.cmd, envKeys: w.envKeys }));
    expect(workersSeen.length >= 5, 'saw worker containers: ' + workersSeen.length);
    const keys = [st.secrets.modelKey, st.secrets.modelKey2, st.secrets.intentKey, st.secrets.master, st.secrets.manager, st.secrets.admin];
    for (const w of workersSeen) {
      for (const k of keys) expect(!w.envText.includes(k), 'worker env leaks a secret: ' + w.id);
      expect(!w.envKeys.some(e => /API_KEY|MODEL_KEY|TOKEN|CORGI|GATEWAY_URL/i.test(e)), 'suspicious env var: ' + w.envKeys.join(','));
    }
    out.peakConcurrentWorkers = workers.peak();
    eq(out.peakConcurrentWorkers <= 1, true, 'peak workers');
    return out;
  });
}
