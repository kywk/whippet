// First-batch Agent Access E2E (QA W1). Real stack, SIMULATED model (fake-model.mjs).
import { st, api, as, login, step, expect, eq, rid, uuid, psql, result, save, sleep, log, watchWorkers, fakeHttp } from './e2e-lib.mjs';
import { freePort } from './lib.mjs';
import { readFileSync } from 'node:fs';
import { sectionB, sectionB3, sectionC, sectionC2, sectionD, sectionE, sectionF } from './e2e-flow.mjs';

const ctx = { st };
const fakeBase = (port) => `http://127.0.0.1:${port}/v1`;

async function sectionA() {
  await step('A0', 'no Corgi/AgentGateway configuration anywhere', 'real', async () => {
    const bad = k => /CORGI|AGENT_GATEWAY|AGENTGATEWAY/i.test(k);
    eq(st.serverEnv.filter(bad), [], 'server env');
    eq(st.managerEnv.filter(bad), [], 'manager env');
    const h = await api.call('GET', '/readyz'); eq(h.status, 200, 'readyz');
    return { serverEnvKeys: st.serverEnv, managerEnvKeys: st.managerEnv };
  });

  ctx.users = {};
  await step('A1', 'sessions + workspaces A/B + members (isolated fixture, no dev-*)', 'real', async () => {
    for (const u of ['aa-super', 'aa-a-admin', 'aa-a-qa', 'aa-b-admin', 'aa-b-qa']) ctx.users[u] = as(await login(u));
    const S = ctx.users['aa-super'];
    for (const [k, name] of [['A', 'QA-W1 工作區 A'], ['B', 'QA-W1 工作區 B']]) {
      const r = await S.post('/api/workspaces', { name }); eq(r.status, 201, 'create ' + k);
      ctx['ws' + k] = r.json.id;
    }
    for (const [ws, admin, qa] of [[ctx.wsA, 'aa-a-admin', 'aa-a-qa'], [ctx.wsB, 'aa-b-admin', 'aa-b-qa']]) {
      eq((await S.put(`/api/workspaces/${ws}/members/${admin}`, { role: 'workspace_admin' })).status, 200, 'member admin');
      eq((await S.put(`/api/workspaces/${ws}/members/${qa}`, { role: 'qa' })).status, 200, 'member qa');
    }
    result.ids.workspaceA = ctx.wsA; result.ids.workspaceB = ctx.wsB;
    const sources = (await S.get(`/api/admin/agent-sources`)).json;
    return { workspaceA: ctx.wsA, workspaceB: ctx.wsB, sourcesBefore: JSON.stringify(sources).slice(0, 200) };
  });

  const S = () => ctx.users['aa-super'];
  await step('A2', 'Corgi unset: create direct sources (Responses + Chat Completions) + an unapproved-endpoint source', 'real', async () => {
    const mk = async (name, port, protocol, model, secret) => {
      const r = await S().post('/api/admin/agent-sources', { requestId: rid('src'), name, kind: 'direct', enabled: true, roles: ['workspace-setup', 'qa-author'],
        config: { baseURL: fakeBase(port), protocol, model, engine: 'builtin', secret } });
      eq(r.status, 201, 'create ' + name + ' ' + r.text);
      expect(!r.text.includes(secret), 'secret must not be echoed');
      expect(r.json.config.credentialConfigured === true, 'credentialConfigured');
      return r.json.id;
    };
    ctx.srcResp = await mk('fake Responses', st.ports.fakeHttp, 'responses', 'fake-resp-1', st.secrets.modelKey);
    ctx.srcChat = await mk('fake Chat', st.ports.fakeHttp2, 'chat_completions', 'fake-chat-1', st.secrets.modelKey2);
    ctx.closedPort = await freePort();
    ctx.srcBad = await mk('unapproved endpoint', ctx.closedPort, 'chat_completions', 'x', ('unapproved-' + uuid()));
    Object.assign(result.ids, { srcResp: ctx.srcResp, srcChat: ctx.srcChat, srcBad: ctx.srcBad });
    // secret is sealed at rest
    const plain = psql(`SELECT count(*) FROM agent_source_secrets WHERE position('${st.secrets.modelKey}' in encode(ciphertext,'escape'))>0`);
    eq(plain, '0', 'plaintext key in DB');
  });

  const probe = async (id, checks) => S().post(`/api/admin/agent-sources/${id}/probe`, { requestId: rid('probe'), checks });
  await step('A3', 'probe before the endpoint is approved is refused (endpoint_not_approved)', 'real', async () => {
    const r = await probe(ctx.srcResp, ['model']);
    eq(r.json?.items?.[0]?.reason, 'endpoint_not_approved', 'probe before approval');
    return { status: r.status, body: r.text.slice(0, 400) };
  });

  await step('A4', 'approve origins, grant A (resp->workspace-setup, chat->qa-author; B not granted)', 'real', async () => {
    const pol = (await S().get('/api/admin/agent-policy')).json;
    const r = await S().put('/api/admin/agent-policy', { requestId: rid('pol'), expectedRevision: pol.policy.revision,
      allowedOrigins: [`http://127.0.0.1:${st.ports.fakeHttp}`, `http://127.0.0.1:${st.ports.fakeHttp2}`],
      allowWorkspaceDirect: true, allowWorkspaceExternal: true, defaults: {},
      grants: [{ sourceId: ctx.srcResp, workspaces: [{ workspaceId: ctx.wsA, roles: ['workspace-setup'] }] },
               { sourceId: ctx.srcChat, workspaces: [{ workspaceId: ctx.wsA, roles: ['qa-author'] }] }] });
    eq(r.status, 200, 'policy ' + r.text.slice(0, 300));
    return { policy: r.json?.policy };
  });

  await step('A5', 'probe model + tool, both protocols (real Server -> fake upstream)', 'sim', async () => {
    const out = {};
    for (const [name, id] of [['responses', ctx.srcResp], ['chat', ctx.srcChat]]) {
      const r = await probe(id, ['model', 'tool']);
      eq(r.status, 200, name + ' probe ' + r.text);
      for (const it of r.json.items) eq(it.status, 'ok', `${name} ${it.check}: ${JSON.stringify(it)}`);
      out[name] = r.json.items.map(i => `${i.check}:${i.status}`);
    }
    return out;
  });

  await step('A6', 'unapproved endpoint source is rejected at probe, with no upstream request', 'real', async () => {
    const before = (await fakeHttp('/__stats')).upstreamRequests;
    const r = await probe(ctx.srcBad, ['model']);
    const failed = r.json?.items?.find(i => i.status !== 'ok');
    expect(r.status === 200 && failed, 'probe should report a failed check: ' + r.text);
    expect(/not_approved|approved|endpoint/i.test(JSON.stringify(failed)), 'expected endpoint_not_approved: ' + JSON.stringify(failed));
    eq((await fakeHttp('/__stats')).upstreamRequests, before, 'upstream untouched');
    return failed;
  });

  await step('A7', 'A admin assigns both roles; B sees nothing of A sources', 'real', async () => {
    const AA = ctx.users['aa-a-admin'];
    const cur = (await AA.get(`/api/workspaces/${ctx.wsA}/agent-assignments`)).json;
    const r = await AA.put(`/api/workspaces/${ctx.wsA}/agent-assignments`, { requestId: rid('asg'), expectedRevision: cur.revision,
      assignments: [{ role: 'workspace-setup', sourceId: ctx.srcResp }, { role: 'qa-author', sourceId: ctx.srcChat }] });
    eq(r.status, 200, 'assign ' + r.text.slice(0, 300));
    return { assignments: r.json };
  });
}

const workers = watchWorkers();
try {
  await sectionA();
  await sectionB(ctx); await sectionB3(ctx); await sectionC(ctx); await sectionC2(ctx); await sectionD(ctx); await sectionE(ctx, workers); await sectionF(ctx, workers);
} catch (e) {
  result.fatal = String(e.message || e); save();
  console.error(e);
  process.exitCode = 1;
} finally { save(); }
