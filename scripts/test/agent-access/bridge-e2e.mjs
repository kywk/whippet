// QA-W2 Agent Access Bridge E2E. REAL: Server(HTTPS)/PG/Manager/Worker/managed browser/Chromium probe/Bridge process.
// SIMULATED (labelled): fake model for the workspace interview, scripted CLI host, local fake A2A host.
import { writeFileSync, mkdirSync } from 'node:fs';
import { join } from 'node:path';
import { st, api, as, login, expect, eq, rid, uuid, psql, sleep, log, result, save, bcall, faultProxy, spawnBridge, pairBridge, stop, until, workDir, priv, HERE, BRIDGE_DIR } from './bridge-lib.mjs';
import { step } from './e2e-lib.mjs';
import { waitRun } from './e2e-flow.mjs';
import { startShop } from './bridge-lib.mjs';
import { scenarios } from './bridge-scenarios.mjs';

const ctx = { st, users: {}, bridges: [], cleanups: [] };
const fakeBase = port => `http://127.0.0.1:${port}/v1`;

async function setup() {
  await step('S1', 'workspace W + members; direct (fake model) source for workspace-setup; external source for qa-author', 'real', async () => {
    for (const u of ['aa-super', 'aa-a-admin', 'aa-a-qa', 'aa-b-admin', 'aa-b-qa']) ctx.users[u] = as(await login(u));
    const S = ctx.users['aa-super'];
    for (const [k, name] of [['A', 'QA-W2 工作區 W'], ['B', 'QA-W2 工作區 X（跨區）']]) { const r = await S.post('/api/workspaces', { name }); eq(r.status, 201, 'create ' + k); ctx['ws' + k] = r.json.id; }
    for (const [ws, admin, qa] of [[ctx.wsA, 'aa-a-admin', 'aa-a-qa'], [ctx.wsB, 'aa-b-admin', 'aa-b-qa']]) {
      eq((await S.put(`/api/workspaces/${ws}/members/${admin}`, { role: 'workspace_admin' })).status, 200, 'member admin');
      eq((await S.put(`/api/workspaces/${ws}/members/${qa}`, { role: 'qa' })).status, 200, 'member qa');
    }
    const mk = async (body) => { const r = await S.post('/api/admin/agent-sources', { requestId: rid('src'), enabled: true, ...body }); eq(r.status, 201, 'source ' + r.text.slice(0, 300)); return r.json.id; };
    ctx.srcDirect = await mk({ name: 'W2 fake Responses', kind: 'direct', roles: ['workspace-setup'], config: { baseURL: fakeBase(st.ports.fakeHttp), protocol: 'responses', model: 'fake-resp-1', engine: 'builtin', secret: st.secrets.modelKey } });
    ctx.srcExt = await mk({ name: 'W2 external Bridge', kind: 'external', roles: ['qa-author'], config: {} });
    const pol = (await S.get('/api/admin/agent-policy')).json;
    const r = await S.put('/api/admin/agent-policy', { requestId: rid('pol'), expectedRevision: pol.policy.revision, allowedOrigins: [`http://127.0.0.1:${st.ports.fakeHttp}`],
      allowWorkspaceDirect: true, allowWorkspaceExternal: true, defaults: {},
      grants: [{ sourceId: ctx.srcDirect, workspaces: [{ workspaceId: ctx.wsA, roles: ['workspace-setup'] }] }, { sourceId: ctx.srcExt, workspaces: [{ workspaceId: ctx.wsA, roles: ['qa-author'] }] }] });
    eq(r.status, 200, 'policy ' + r.text.slice(0, 300));
    const AA = ctx.users['aa-a-admin'], cur = (await AA.get(`/api/workspaces/${ctx.wsA}/agent-assignments`)).json;
    const a = await AA.put(`/api/workspaces/${ctx.wsA}/agent-assignments`, { requestId: rid('asg'), expectedRevision: cur.revision, assignments: [{ role: 'workspace-setup', sourceId: ctx.srcDirect }] });
    eq(a.status, 200, 'assign setup ' + a.text.slice(0, 300));
    Object.assign(result.ids, { workspace: ctx.wsA, otherWorkspace: ctx.wsB, srcDirect: ctx.srcDirect, srcExt: ctx.srcExt });
  });
  await step('S2', 'host-reachable shop fixtures (LAN-published containers) + interview (SIMULATED model) -> human confirms scope', 'real', async () => {
    ctx.shop = await startShop('E01', 'ok'); ctx.shopBad = await startShop('E10', 'bad');
    const AA = ctx.users['aa-a-admin'];
    const interview = async content => {
      const ws = (await AA.get(`/api/workspaces/${ctx.wsA}`)).json, conv = (await AA.get(`/api/workspaces/${ctx.wsA}/conversation`)).json;
      const m = await AA.post(`/api/workspaces/${ctx.wsA}/messages`, { content, revision: ws.revision, contextRevision: conv.contextRevision }, { headers: { 'Idempotency-Key': uuid() } });
      eq(m.status, 202, 'accept ' + m.text);
      const runId = await until(async () => (await AA.get(`/api/workspaces/${ctx.wsA}/message-requests/${m.json.requestId}`)).json?.runId, 'interview run', 60000);
      eq((await waitRun(AA, runId, 'interview')).status, 'succeeded', 'interview run');
    };
    await interview(`我想測試晴日小舖購物站：${ctx.shop.origin} （另有 ${ctx.shopBad.origin} 為錯價對照站）。`);
    await interview('兩個站都只測訪客，不需要登入。');
    const ws = (await AA.get(`/api/workspaces/${ctx.wsA}`)).json; const p = ws.currentProposal; expect(p, 'proposal');
    eq((await AA.post(`/api/workspaces/${ctx.wsA}/proposals/${p.id}/confirm`, { baseRevision: p.baseRevision, confirmed: true })).status, 200, 'confirm');
    const w2 = (await AA.get(`/api/workspaces/${ctx.wsA}`)).json;
    if (w2.scopeStatus !== 'confirmed') eq((await AA.post(`/api/workspaces/${ctx.wsA}/proposals/${p.id}/confirm-scope`, { baseRevision: w2.revision, confirmed: true })).status, 200, 'confirm scope');
    return { shop: ctx.shop.origin, scope: (await AA.get(`/api/workspaces/${ctx.wsA}`)).json.scopeStatus };
  });
}

try {
  await setup();
  await scenarios(ctx);
} catch (e) {
  result.fatal = String(e.message || e); console.error(e); process.exitCode = 1;
} finally {
  for (const c of ctx.bridges) await stop(c).catch(() => undefined);
  for (const f of ctx.cleanups) await f().catch(() => undefined);
  writeFileSync(join(st.dir, 'bridge-result.json'), JSON.stringify(result, null, 2)); save();
}
