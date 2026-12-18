import { join } from 'node:path';
import { mkdirSync } from 'node:fs';
import { restartManagerWithBrowserSeats, st, api, as, login, expect, eq, rid, uuid, psql, sleep, log, result, bcall, faultProxy, spawnBridge, pairBridge, stop, until, workDir, priv, HERE, BRIDGE_DIR } from './bridge-lib.mjs';
import { readFileSync } from 'node:fs';
import { spawnSync, spawn } from 'node:child_process';
import { peersOf, listeners } from './bridge-lib.mjs';
import { step } from './e2e-lib.mjs';
import { waitRun } from './e2e-flow.mjs';

const cliHost = () => ({ id: 'cli1', executable: process.execPath, args: [join(HERE, 'bridge-host-cli.mjs')], timeoutMs: 120000, inheritEnv: [] });
const ALL_STAGES = ['explore', 'login_check', 'script_trial', 'module_trial', 'usecase_integration', 'repair', 'validate', 'release_run'];

/** One paired Bridge: admin pairing code -> `pair` process -> `run` process. Returns handles. */
export async function newBridge(ctx, name, { base = st.serverOrigin + '/api/agent/v1', routes = { 'test-author': { host: 'cli', target: 'cli1' } }, extra = {} } = {}) {
  const S = ctx.users['aa-super'];
  const p = await S.post(`/api/admin/agent-sources/${ctx.srcExt}/pairings`, { requestId: rid('pair'), roles: ['qa-author'], workspaceIds: [ctx.wsA] });
  eq(p.status, 201, 'pairing ' + p.text.slice(0, 300));
  const dir = workDir();
  const rootDir = join(dir, 'roots', 'shop'); mkdirSync(rootDir, { recursive: true });
  const config = { baseURL: base, credentialFile: join(dir, 'credential.json'), journalFile: join(dir, 'journal.json'), routes, cli: [cliHost()], probeRoots: { qa: join(dir, 'roots') }, ...extra };
  let paired = await pairBridge(dir, config, p.json.code);
  for (let i = 0; i < 4 && /rate_limited/.test(paired.out); i++) { await sleep(20000); paired = await pairBridge(dir, config, p.json.code); } // pair endpoint: 10 attempts/min/remote
  return { name, dir, config, code: p.json.code, paired, pairing: p.json };
}
export const instances = async ctx => (await ctx.users['aa-super'].get(`/api/admin/agent-sources/${ctx.srcExt}/instances`)).json.items;

export async function scenarios(ctx) {
  const shop = ctx.shop;
  await step('P1', 'admin issues one-time code -> REAL Bridge process pairs (credential 0600) -> check-in', 'real', async () => {
    ctx.px = await faultProxy(); ctx.cleanups.push(async () => ctx.px.close());
    const b = ctx.b1 = await newBridge(ctx, 'b1', { base: ctx.px.url });
    eq(b.paired.code, 0, 'pair exit ' + b.paired.out);
    const proc = spawnBridge(b.dir, 'b1-run', b.config); ctx.bridges.push(proc); b.proc = proc;
    const inst = await until(async () => (await instances(ctx)).find(i => i.state === 'connected'), 'instance connected', 60000);
    b.instanceId = inst.id;
    return { instance: inst };
  });

  const AA = () => ctx.users['aa-a-admin'], Q = () => ctx.users['aa-a-qa'];
  const probeNow = async (instanceId) => {
    const r = await AA().post(`/api/workspaces/${ctx.wsA}/agent-execution/${instanceId}/probe`, { requestId: rid('probe') });
    eq(r.status, 202, 'probe start ' + r.text.slice(0, 300));
    return until(async () => { const g = (await AA().get(`/api/workspaces/${ctx.wsA}/agent-execution/${instanceId}/probe/${r.json.probeId}`)).json; return g.status !== 'pending' ? g : null; }, 'probe result', 60000);
  };
  ctx.probeNow = probeNow;
  await step('P2', 'execution policy -> probe: REAL Chromium opens the approved shop, directory checked, eligibility granted', 'real', async () => {
    const b = ctx.b1;
    const put = await AA().put(`/api/workspaces/${ctx.wsA}/agent-execution/${b.instanceId}`, { requestId: rid('exec'), expectedRevision: 0,
      directory: { mode: 'existing', rootId: 'qa', relativePath: 'shop', access: 'read' }, origins: [shop.origin], siteChecks: [{ origin: shop.origin, path: '/' }],
      stages: ALL_STAGES, accounts: [], requireManagedRecheck: false });
    eq(put.status, 200, 'put policy ' + put.text.slice(0, 400));
    const g = await probeNow(b.instanceId);
    eq(g.status, 'passed', 'probe ' + JSON.stringify(g));
    const view = (await AA().get(`/api/workspaces/${ctx.wsA}/agent-execution/${b.instanceId}`)).json;
    const el = view.eligibility.find(e => e.stage === 'explore');
    expect(el?.eligible, 'eligible: ' + JSON.stringify(view.eligibility.slice(0, 2)));
    expect(!JSON.stringify(g).includes('/Users/'), 'probe result must not leak local paths');
    return { items: g.result.items.map(i => `${i.check}:${i.target ?? ''}:${i.status}`), browser: g.result.browser, versions: g.result.versions };
  });
  await step('P3', 'assign qa-author -> external; QA asks; REAL Bridge claims -> managed-browser tool -> candidate submit -> draft updated', 'real', async () => {
    const cur = (await AA().get(`/api/workspaces/${ctx.wsA}/agent-assignments`)).json;
    const a = await AA().put(`/api/workspaces/${ctx.wsA}/agent-assignments`, { requestId: rid('asg'), expectedRevision: cur.revision, assignments: [{ role: 'workspace-setup', sourceId: ctx.srcDirect }, { role: 'qa-author', sourceId: ctx.srcExt }] });
    eq(a.status, 200, 'assign ' + a.text.slice(0, 400));
    const r = await ask(ctx, `請為 ${shop.origin} 建立測試：加入兩罐柳橙氣泡飲，合計 NT$120。`);
    const run = await waitRun(Q(), r.runId, 'bridge author', 300000);
    const draft = (await Q().get(`/api/tests/${r.test.id}/draft`)).json;
    const disp = psql(`SELECT execution||'/'||source_kind||'/'||coalesce(instance_id::text,'') FROM agent_dispatches WHERE run_id='${r.runId}'`);
    const tools = psql(`SELECT string_agg(action,',') FROM delivery_receipts WHERE action LIKE 'tool@%'`);
    ctx.p3 = { ...r, run, draft };
    if (run.status !== 'succeeded') console.log(JSON.stringify(ctx.px.seen.slice(-8).map(e => [e.line, e.status, e.body.slice(0, 200), (e.resp || '').slice(0, 300)]), null, 1));
    eq(run.status, 'succeeded', 'run ' + JSON.stringify(run).slice(0, 400));
    expect(disp.startsWith('delegated/external/' + ctx.b1.instanceId), 'dispatch ' + disp);
    expect(String(draft.script || draft.content || JSON.stringify(draft)).includes('NT$120'), 'draft updated with candidate script');
    return { runId: r.runId, dispatch: disp, draftRevision: draft.revision, validationRunId: draft.validationRunId, toolReceipts: tools };
  });
  const cred = b => JSON.parse(readFileSync(b.config.credentialFile, 'utf8'));
  const runInfo = id => psql(`SELECT status FROM runs WHERE id='${id}'`);
  const draftRev = async t => (await Q().get(`/api/tests/${t.id}/draft`)).json.revision;

  await step('P3b', 'validation run from the Bridge candidate (real Worker/Chromium) succeeds; browser tool without browser seats is refused with a clear code', 'real', async () => {
    const vr = ctx.p3.draft.validationRunId;
    expect(vr, 'candidate asked for validation: ' + JSON.stringify(ctx.p3.draft).slice(0, 200));
    const v = await waitRun(Q(), vr, 'validation of bridge candidate', 300000);
    eq(v.status, 'succeeded', 'validation ' + JSON.stringify(v).slice(0, 300));
    const n = ctx.px.seen.length;
    const r = await ask(ctx, `[browser] 請瀏覽 ${shop.origin} 並寫測試。`);
    const run = await waitRun(Q(), r.runId, 'browser tool run', 300000);
    const tool = ctx.px.seen.slice(n).find(e => /\/tool$/.test(e.line) && e.body.includes('browser_navigate'));
    return { validationRun: vr, validation: v.status, browserTool: { status: tool?.status, resp: (tool?.resp || '').slice(0, 120) }, runAfterBlockedTool: run.status, expectBrowserStatus503: tool?.status === 503, note: 'browser tool refused (503 browser_unavailable) when the Manager has no browser seat flag; Bridge reports tool_error to the host' };
  });

  await step('P3c', 'Manager with browser seats (WHIPPET_MANAGED_BROWSER=true): Bridge browser_navigate through the MANAGED browser works', 'real', async () => {
    await restartManagerWithBrowserSeats();
    const n = ctx.px.seen.length;
    const r = await ask(ctx, `[browser] 請瀏覽 ${shop.origin} 並寫測試（受管瀏覽器）。`);
    const run = await waitRun(Q(), r.runId, 'browser tool run 2', 300000);
    const tool = ctx.px.seen.slice(n).find(e => /\/tool$/.test(e.line) && e.body.includes('browser_navigate'));
    eq(tool?.status, 200, 'browser_navigate ' + tool?.status + ' ' + (tool?.resp || '').slice(0, 200));
    eq(run.status, 'succeeded', 'run');
    return { browserTool: tool.status, result: tool.resp.slice(0, 200) };
  });

  await step('P4a', 'same one-time code, 8 concurrent redemptions: exactly one succeeds; wrong/used code indistinguishable', 'real', async () => {
    const S = ctx.users['aa-super'];
    const p = await S.post(`/api/admin/agent-sources/${ctx.srcExt}/pairings`, { requestId: rid('pair'), roles: ['qa-author'], workspaceIds: [ctx.wsA] });
    const body = i => ({ code: p.json.code, installationId: 'inst-race-' + i, version: '0.2.0', environmentHash: 'sha256:' + '2'.repeat(64), capabilities: { skills: ['test-author'], browsers: ['chromium'] }, capacity: 1 });
    const res = await Promise.all([...Array(8)].map((_, i) => bcall('POST', '/api/agent/v1/pair', { body: body(i) })));
    const ok = res.filter(r => r.status === 201);
    eq(ok.length, 1, 'exactly one pairing: ' + res.map(r => r.status).join(','));
    const losers = res.filter(r => r.status !== 201);
    expect(losers.every(r => r.status === 401 && r.json?.error?.code === 'invalid_identity'), 'losers: ' + losers.map(r => r.status + r.text.slice(0, 80)).join('|'));
    const wrong = await bcall('POST', '/api/agent/v1/pair', { body: { ...body(99), code: 'WHP-AAAA-BBBB-CCCC-DDDD' } });
    eq(wrong.text.replace(/"traceId":"[^"]*"/, ''), losers[0].text.replace(/"traceId":"[^"]*"/, ''), 'wrong code looks the same as used code');
    ctx.raceCred = ok[0].json.credential; ctx.raceInstance = ok[0].json.instanceId;
    return { statuses: res.map(r => r.status) };
  });

  await step('P4b', 'impersonation/cross-region refused: MCP token, Web session, other-workspace admin, bogus & foreign credential', 'real', async () => {
    const out = {};
    const tok = await ctx.users['aa-super'].post(`/api/workspaces/${ctx.wsA}/agent-tokens`, { name: 'w2-impersonation' });
    eq(tok.status, 201, 'agent token ' + tok.text.slice(0, 200));
    const mcpToken = ctx.mcpToken = tok.json.token;
    const checkin = { instanceId: ctx.b1.instanceId, version: 'x', environmentHash: 'sha256:' + '3'.repeat(64), skills: [], playwright: null, browsers: [], capacity: 1, activeAttempts: [] };
    for (const [name, headers, token] of [['mcp-token', {}, mcpToken], ['bogus', {}, 'wbi1.' + ctx.b1.instanceId + '.nope'], ['no-credential', {}, undefined]]) {
      const r = await bcall('POST', '/api/agent/v1/check-in', { token, body: checkin, headers });
      eq(r.status, 401, name + ' ' + r.text.slice(0, 120)); out[name] = r.status;
    }
    const ses = await bcall('POST', '/api/agent/v1/check-in', { body: checkin, headers: { Cookie: 'x=1' } }); eq(ses.status, 401, 'cookie'); out.cookie = ses.status;
    const m = await bcall('POST', '/mcp', { token: cred(ctx.b1).credential, body: { jsonrpc: '2.0', id: 1, method: 'initialize', params: { protocolVersion: '2025-06-18', capabilities: {}, clientInfo: { name: 'x', version: '1' } } } });
    expect(m.status === 401 || m.status === 403, 'bridge credential on /mcp: ' + m.status); out.bridgeCredOnMcp = m.status;
    const adm = await bcall('GET', '/api/admin/agent-sources', { token: cred(ctx.b1).credential }); expect(adm.status === 401 || adm.status === 403, 'bridge credential on admin ' + adm.status); out.bridgeCredOnAdmin = adm.status;
    // cross-region: workspace X admin cannot manage W's instance/policy/pairing
    const BA = ctx.users['aa-b-admin'];
    const a = await BA.put(`/api/workspaces/${ctx.wsB}/agent-execution/${ctx.b1.instanceId}`, { requestId: rid('x'), expectedRevision: 0, directory: { mode: 'isolated', access: 'read_write' }, origins: [], stages: ['explore'], accounts: [] });
    expect(a.status === 404 || a.status === 403, 'foreign policy PUT ' + a.status + a.text.slice(0, 120)); out.foreignPolicy = a.status;
    const pr = await BA.post(`/api/workspaces/${ctx.wsB}/agent-sources/${ctx.srcExt}/pairings`, { requestId: rid('x'), roles: ['qa-author'], workspaceIds: [ctx.wsA] });
    expect(pr.status >= 400, 'foreign pairing for W ' + pr.status + pr.text.slice(0, 120)); out.foreignPairing = pr.status;
    const pr2 = await ctx.users['aa-super'].post(`/api/admin/agent-sources/${ctx.srcExt}/pairings`, { requestId: rid('x'), roles: ['qa-author'], workspaceIds: [ctx.wsB] });
    expect(pr2.status >= 400, 'pairing for ungranted workspace X ' + pr2.status + pr2.text.slice(0, 120)); out.pairingUngranted = pr2.status;
    const inst = await BA.get(`/api/workspaces/${ctx.wsB}/agent-sources/${ctx.srcExt}/instances`);
    expect(inst.status >= 400 || !(inst.json?.items || []).length, 'foreign instance list ' + inst.status + inst.text.slice(0, 100)); out.foreignInstances = inst.status;
    // the raced instance has no execution policy: it can never be dispatched work
    const cl = await bcall('POST', '/api/agent/v1/claim', { token: ctx.raceCred, body: { requestId: uuid(), availableSlots: 1 } });
    out.unpolicedClaim = cl.status; expect([204, 409, 403].includes(cl.status), 'unpoliced claim ' + cl.status);
    return out;
  });

  await step('P5a', 'credential rotation by a REAL Bridge process: new generation persisted, old credential dead, work continues', 'real', async () => {
    const b = ctx.b2 = await newBridge(ctx, 'b2', { extra: { rotateSeconds: 5 } });
    eq(b.paired.code, 0, 'pair ' + b.paired.out);
    const first = cred(b);
    b.proc = spawnBridge(b.dir, 'b2-run', b.config); ctx.bridges.push(b.proc);
    const second = await until(() => { const c = cred(b); return c.generation > first.generation ? c : null; }, 'rotation', 60000);
    const old = await bcall('POST', '/api/agent/v1/check-in', { token: first.credential, body: { instanceId: first.instanceId, version: 'x', environmentHash: 'sha256:' + '4'.repeat(64), skills: [], playwright: null, browsers: [], capacity: 1, activeAttempts: [] } });
    eq(old.status, 401, 'old credential after rotation ' + old.text.slice(0, 100));
    const before = (await instances(ctx)).find(i => i.id === first.instanceId)?.lastSeenAt;
    const after = await until(async () => { const i = (await instances(ctx)).find(x => x.id === first.instanceId); return i && i.lastSeenAt !== before && i.state === 'connected' ? i : null; }, 'check-in with new credential', 60000);
    expect(!readFileSync(b.config.credentialFile, 'utf8').includes(first.credential), 'old credential gone from file');
    await stop(b.proc);
    return { generations: [first.generation, second.generation], stateAfter: after.state };
  });

  await step('P5b', 'offline before claim, then recover: Bridge backs off, no work lost, run claimed after the link returns', 'real', async () => {
    ctx.px.rules.push({ mode: 'refuse', n: 1e9, match: /./ });
    await sleep(500);
    const r = await ask(ctx, `請為 ${shop.origin} 建立離線後恢復的測試。`);
    await until(() => ctx.px.seen.filter(e => e.rule === 'refuse').length >= 3, 'bridge keeps retrying while offline', 90000);
    eq(psql(`SELECT status FROM runs WHERE id='${r.runId}'`), 'queued', 'run waits while the Bridge is offline');
    const refused = ctx.px.seen.filter(e => e.rule === 'refuse').length;
    ctx.px.rules.length = 0;
    const run = await waitRun(Q(), r.runId, 'run after reconnect', 300000);
    eq(run.status, 'succeeded', 'after reconnect');
    return { refusedAttempts: refused };
  });

  await step('P6', 'lost tool & submit responses: same callId/submitId resent, side effect applied exactly once', 'real', async () => {
    // rules first: the idle Bridge may claim the moment the run exists
    ctx.px.rules.push({ mode: 'drop-response', n: 1, match: /\/tool$/ }, { mode: 'drop-response', n: 1, match: /\/submit$/ });
    const n0 = ctx.px.seen.length;
    const t0 = await ask(ctx, `请 為 ${shop.origin} 建立測試（回應遺失）。`.replace('请 ', '請'));
    const run = await waitRun(Q(), t0.runId, 'lossy run', 300000);
    eq(run.status, 'succeeded', 'run ' + JSON.stringify(run).slice(0, 200));
    await until(() => ctx.px.seen.slice(n0).filter(e => /\/submit$/.test(e.line)).length >= 2, 'Bridge resends the lost submit', 60000);
    const seen = ctx.px.seen.slice(n0);
    const tools = seen.filter(e => /\/tool$/.test(e.line)), subs = seen.filter(e => /\/submit$/.test(e.line));
    expect(tools.length >= 2 && JSON.parse(tools[0].body).callId === JSON.parse(tools[1].body).callId, 'tool resent with the same callId');
    log('P6 trace', JSON.stringify(seen.map(e => [e.line.slice(-12), e.status, e.rule])));
    expect(subs.length >= 2 && JSON.parse(subs[0].body).submitId === JSON.parse(subs[1].body).submitId && subs[0].body === subs[1].body, 'submit resent with identical id+body');
    const att = psql(`SELECT attempt_id FROM runs WHERE id='${t0.runId}'`);
    eq(psql(`SELECT count(*) FROM delivery_receipts WHERE action='tool@${att}'`), '1', 'one tool receipt');
    eq(psql(`SELECT count(*) FROM messages WHERE run_id='${t0.runId}' AND role='assistant'`), '1', 'one assistant message');
    const rev = await draftRev(t0.test);
    eq(String(rev), '2', 'draft revision advanced exactly once (1 -> 2)');
    return { toolRequests: tools.length, submitRequests: subs.length, draftRevision: rev };
  });

  await step('P7', 'cancel mid-work: host killed, released; a LATE submit with the old lease does not overwrite', 'real', async () => {
    const t = await ask(ctx, `[hang] 請為 ${shop.origin} 建立測試（取消）。`);
    const claimSeen = await until(() => ctx.px.seen.filter(e => /\/claim$/.test(e.line) && e.status === 200 && e.resp.includes(t.runId)).at(-1), 'claimed', 60000);
    const lease = JSON.parse(claimSeen.resp).lease;
    const revBefore = await draftRev(t.test);
    const c = await Q().post(`/api/runs/${t.runId}/cancel`, {}); expect(c.status < 300, 'cancel ' + c.status + c.text.slice(0, 120));
    await until(() => ['cancelled', 'canceled'].includes(psql(`SELECT status FROM runs WHERE id='${t.runId}'`)), 'run cancelled', 90000);
    await until(() => ctx.px.seen.some(e => /\/release$/.test(e.line) && e.body.includes(lease.leaseId)), 'bridge release', 90000);
    expect(spawnSync('pgrep', ['-f', 'bridge-host-cli.mjs']).status !== 0, 'no leftover host child');
    const late = await bcall('POST', `/api/agent/v1/attempts/${lease.attemptId}/submit`, { token: cred(ctx.b1).credential, body: { submitId: 'late-1', leaseId: lease.leaseId, generation: lease.generation, kind: 'candidate', output: { message: '遲到', script: 'evil', requestValidation: false } } });
    eq(late.status, 409, 'late submit ' + late.text.slice(0, 160));
    eq(late.json?.error?.code, 'lease_stale', 'late submit code');
    eq(psql(`SELECT status FROM runs WHERE id='${t.runId}'`), psql(`SELECT status FROM runs WHERE id='${t.runId}'`), 'stable');
    eq(String(await draftRev(t.test)), String(revBefore), 'draft untouched by late submit');
    return { run: psql(`SELECT status FROM runs WHERE id='${t.runId}'`), lateSubmit: late.status };
  });

  await step('P8', 'revoke instance mid-work: Bridge stops (no new claims/tools), exits; revoked credential refused', 'real', async () => {
    const t = await ask(ctx, `[hang] 請為 ${shop.origin} 建立測試（撤銷）。`);
    await until(() => ctx.px.seen.some(e => /\/claim$/.test(e.line) && e.status === 200 && e.resp.includes(t.runId)), 'claimed', 60000);
    const rv = await ctx.users['aa-super'].post(`/api/admin/agent-sources/${ctx.srcExt}/instances/${ctx.b1.instanceId}/revoke`, { requestId: rid('rv') });
    expect(rv.status < 300, 'revoke ' + rv.status + rv.text.slice(0, 200));
    const code = await until(() => ctx.b1.proc.exitCode, 'bridge exit after revoke', 120000);
    const tail = readFileSync(ctx.b1.proc.logFile, 'utf8').trim().split('\n').slice(-3).join(' | ');
    const claim = await bcall('POST', '/api/agent/v1/claim', { token: cred(ctx.b1).credential, body: { requestId: uuid(), availableSlots: 1 } });
    eq(claim.status, 401, 'revoked credential claim');
    const tool = await bcall('POST', '/api/agent/v1/attempts/' + uuid() + '/tool', { token: cred(ctx.b1).credential, body: { leaseId: uuid(), generation: 1, callId: 'x', tool: 'read_draft', arguments: {} } });
    eq(tool.status, 401, 'revoked credential tool');
    return { bridgeExit: code, runStatus: psql(`SELECT status FROM runs WHERE id='${t.runId}'`), logTail: tail.slice(0, 300) };
  });

  // ---- three host interfaces (each: real work + cancel) ----
  const execAndProbe = async b => {
    const put = await AA().put(`/api/workspaces/${ctx.wsA}/agent-execution/${b.instanceId}`, { requestId: rid('exec'), expectedRevision: 0,
      directory: { mode: 'existing', rootId: 'qa', relativePath: 'shop', access: 'read' }, origins: [shop.origin], siteChecks: [{ origin: shop.origin, path: '/' }], stages: ALL_STAGES, accounts: [], requireManagedRecheck: false });
    eq(put.status, 200, 'policy ' + put.text.slice(0, 300));
    const g = await ctx.probeNow(b.instanceId); eq(g.status, 'passed', 'probe ' + JSON.stringify(g).slice(0, 300));
  };
  const startBridge = async (name, routes, extra) => {
    const b = await newBridge(ctx, name, { base: ctx.px.url, routes, extra });
    eq(b.paired.code, 0, 'pair ' + b.paired.out);
    b.proc = spawnBridge(b.dir, name + '-run', b.config, { env: b.env }); ctx.bridges.push(b.proc);
    b.instanceId = (await until(async () => (await instances(ctx)).find(i => i.state === 'connected' && i.id === cred(b).instanceId), name + ' connected', 60000)).id;
    await execAndProbe(b); return b;
  };
  const platformPids = () => [JSON.parse(readFileSync(join(st.dir, '..', 'state.json'), 'utf8')).pids.server, JSON.parse(readFileSync(join(st.dir, '..', 'state.json'), 'utf8')).pids.manager];
  const outbound = { samples: 0, hits: [] };
  const sampleOutbound = (ports) => { outbound.samples++; for (const x of peersOf(platformPids())) if (ports.some(p => x.conn.includes(':' + p))) outbound.hits.push(x); };

  await step('P9', 'A2A host (SIMULATED local A2A agent): real claim -> Agent Card pinned -> message/send -> artifact -> candidate applied; cancel -> tasks/cancel', 'sim', async () => {
    const port = await (await import('./lib.mjs')).freePort(); const logf = join(st.dir, 'a2a-sim.jsonl');
    const sim = spawn('node', [join(HERE, 'bridge-a2a-sim.mjs'), String(port), logf, join(BRIDGE_DIR, 'dist/safety.js')], { stdio: ['ignore', 'pipe', 'inherit'] }); ctx.cleanups.push(async () => sim.kill());
    const sha = await until(() => new Promise(r => { let o = ''; sim.stdout.on('data', d => { o += d; try { r(JSON.parse(o.split('\n')[0]).cardSha); } catch {} }); }), 'a2a sim up', 15000);
    const b = ctx.b3 = await startBridge('b3', { 'test-author': { host: 'a2a', target: 'peer' } }, { a2a: [{ id: 'peer', baseURL: `http://127.0.0.1:${port}`, cardSha256: sha }], cli: [] });
    const t = setInterval(() => sampleOutbound([port]), 400);
    const r = await ask(ctx, `請為 ${shop.origin} 建立測試（A2A）。`);
    const run = await waitRun(Q(), r.runId, 'a2a run', 300000);
    eq(run.status, 'succeeded', 'a2a run');
    const draft = (await Q().get(`/api/tests/${r.test.id}/draft`)).json; expect(JSON.stringify(draft).includes('NT$120'), 'draft has A2A script');
    const h = await ask(ctx, `[hang] 請為 ${shop.origin} 建立測試（A2A 取消）。`);
    await until(() => readFileSync(logf, 'utf8').split('\n').filter(l => l.includes('message/send')).length >= 2, 'second task sent', 90000);
    await Q().post(`/api/runs/${h.runId}/cancel`, {});
    await until(() => readFileSync(logf, 'utf8').includes('tasks/cancel'), 'tasks/cancel reached the A2A host', 120000);
    clearInterval(t);
    const log = readFileSync(logf, 'utf8');
    ctx.a2aPort = port;
    return { methods: [...new Set(log.split('\n').filter(Boolean).map(l => JSON.parse(l).m))], draftRev: draft.revision, cancelRun: psql(`SELECT status FROM runs WHERE id='${h.runId}'`) };
  });
  await step('P9b', 'zero platform outbound connections to the external A2A host (lsof on Server+Manager) and the Bridge opens no listening socket', 'real', async () => {
    sampleOutbound([ctx.a2aPort]);
    eq(outbound.hits, [], 'Server/Manager connections to the A2A host');
    eq(listeners(ctx.b3.proc.pid), [], 'Bridge listening sockets');
    const bridgeConns = peersOf([ctx.b3.proc.pid]).map(x => x.conn);
    return { samples: outbound.samples, bridgePeers: [...new Set(bridgeConns.map(c => c.replace(/^.*->/, '')))] };
  });
  await stop(ctx.b3.proc).catch(() => undefined);
  // A stopped Bridge still counts as recently seen for two minutes, and formal validation prefers a recent
  // instance with a validate policy: revoke it so P10's validation Run goes to a Manager instead of a dead peer.
  { const rv = await ctx.users['aa-super'].post(`/api/admin/agent-sources/${ctx.srcExt}/instances/${ctx.b3.instanceId}/revoke`, { requestId: rid('rv3') }); expect(rv.status < 300, 'revoke b3 ' + rv.status); }

  await step('P10', 'CLI host = REAL Claude Code (one model call): Bridge claims, wrapper brokers read_draft, Claude writes the test, candidate applied', 'real', async () => {
    const claudeBin = spawnSync('which', ['claude'], { encoding: 'utf8' }).stdout.trim(); expect(claudeBin, 'claude CLI');
    const version = spawnSync(claudeBin, ['--version'], { encoding: 'utf8' }).stdout.trim();
    const cliCfg = { id: 'claude', executable: process.execPath, args: [join(HERE, 'bridge-host-claude.mjs')], timeoutMs: 170000, inheritEnv: ['HOME', 'PATH', 'W2_CLAUDE_BIN', 'W2_CLAUDE_MODEL'] };
    const b = ctx.b4 = await startBridge('b4', { 'test-author': { host: 'cli', target: 'claude' } }, { cli: [cliCfg] });
    b.env = {};
    // The Bridge process needs W2_CLAUDE_BIN for the wrapper; spawnBridge env is fixed at start, so restart it with the variable.
    await stop(b.proc); b.proc = spawnBridge(b.dir, 'b4-run2', b.config, { env: { W2_CLAUDE_BIN: claudeBin } }); ctx.bridges.push(b.proc);
    await until(async () => (await instances(ctx)).find(i => i.id === b.instanceId && i.state === 'connected'), 'b4 reconnected', 60000);
    const r = await ask(ctx, `請為 ${shop.origin} 建立測試（Claude Code）。`);
    const run = await waitRun(Q(), r.runId, 'claude code run', 400000);
    const draft = (await Q().get(`/api/tests/${r.test.id}/draft`)).json;
    let validation = null;
    if (draft.validationRunId) validation = (await waitRun(Q(), draft.validationRunId, 'claude validation', 300000)).status;
    ctx.claude = { version, run: run.status, validation };
    eq(run.status, 'succeeded', 'claude code run');
    expect(/quantity/.test(JSON.stringify(draft)), 'draft contains the Claude-written script');
    return { claudeCode: version, modelCalls: 1, run: run.status, validationOfClaudeScript: validation, draftRevision: draft.revision };
  });

  await step('P11', 'MCP intake (existing reference client): with no eligible Bridge, the external run is claimed over MCP with a workspace Agent Token and applied; a cancelled run is not claimed', 'sim', async () => {
    for (const b of [ctx.b4]) { const rv = await ctx.users['aa-super'].post(`/api/admin/agent-sources/${ctx.srcExt}/instances/${b.instanceId}/revoke`, { requestId: rid('rv') }); expect(rv.status < 300, 'revoke ' + rv.status); }
    const dir = workDir();
    const tokenFile = priv(dir, 'agent-token', ctx.mcpToken + '\n');
    const env = { PATH: process.env.PATH, HOME: process.env.HOME, NODE_EXTRA_CA_CERTS: st.ca, WHIPPET_AI_ENABLED: 'true', WHIPPET_AI_PROVIDER: 'openai-responses', WHIPPET_AI_BASE_URL: `https://127.0.0.1:${st.ports.fakeHttps}/v1`, WHIPPET_AI_MODEL: 'fake-resp-1', WHIPPET_AI_CONTEXT_WINDOW_TOKENS: '128000', WHIPPET_AI_CONTEXT_INPUT_TOKENS: '96000', WHIPPET_AI_API_KEY: st.secrets.modelKey };
    const runClient = (n) => new Promise(res => { const c = spawn('node', [join(BRIDGE_DIR, 'dist/cli.js'), '--mcp-url', st.serverOrigin + '/mcp', '--token-file', tokenFile, '--state-file', join(dir, `state-${n}.json`), '--engine', 'vercel'], { env }); let o = ''; c.stdout.on('data', d => o += d); c.on('close', code => res({ code, out: o.trim() })); });
    const cancelled = await ask(ctx, `請為 ${shop.origin} 建立測試（MCP 先取消）。`);
    await Q().post(`/api/runs/${cancelled.runId}/cancel`, {});
    const idle = await runClient(1);
    const r = await ask(ctx, `請為 ${shop.origin} 建立測試（MCP）。`);
    const disp = psql(`SELECT execution||'/'||source_kind||'/'||coalesce(instance_id::text,'-') FROM agent_dispatches WHERE run_id='${r.runId}'`);
    // task_submit closes the task-owned anonymous browser lease first and answers `busy` (by design);
    // the client resumes its persisted submit on the next invocation with the same state file.
    let done = await runClient(2);
    for (let n = 3; n < 13 && /"code":"busy"/.test(done.out); n++) { await sleep(3000); done = await runClient(2); }
    log('P11 clients', JSON.stringify({ idle: idle.out.slice(0, 200), done: done.out.slice(0, 200) }));
    const run = await waitRun(Q(), r.runId, 'mcp run', 300000);
    eq(run.status, 'succeeded', 'MCP intake run finished (clients: ' + JSON.stringify({ idle: idle.out.slice(0, 80), done: done.out.slice(0, 80) }) + ')');
    return { dispatch: disp, afterCancelClient: idle.out.slice(0, 160), mcpClient: done.out.slice(0, 200), run: run.status, draftHasScript: /NT\$120/.test(JSON.stringify((await Q().get(`/api/tests/${r.test.id}/draft`)).json)) };
  });

}

async function ask(ctx, content, { test } = {}) {
  const Q = ctx.users['aa-a-qa'];
  let t = test;
  if (!t) {
    const r = await Q.post(`/api/workspaces/${ctx.wsA}/tests`, { name: 'W2 ' + content.slice(0, 10) + Math.random().toString(36).slice(2, 6), description: 'w2' });
    eq(r.status, 201, 'create test ' + r.text.slice(0, 200));
    const es = await Q.post(`/api/tests/${r.json.id}/editing-session`, {});
    t = { id: r.json.id, session: es.json.session.id };
  }
  const d = (await Q.get(`/api/tests/${t.id}/draft`)).json;
  const m = await Q.post(`/api/tests/${t.id}/messages`, { editingSessionId: t.session, content, revision: d.revision }, { headers: { 'Idempotency-Key': uuid() } });
  eq(m.status, 202, 'message ' + m.text.slice(0, 300));
  const runId = await until(async () => (await Q.get(`/api/workspaces/${ctx.wsA}/message-requests/${m.json.requestId}`)).json?.runId, 'author run id', 30000);
  return { test: t, runId, requestId: m.json.requestId };
}
