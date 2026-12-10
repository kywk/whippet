import test from 'node:test';
import assert from 'node:assert/strict';
import { chmodSync, linkSync, mkdtempSync, readFileSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:http';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { randomUUID } from 'node:crypto';
import { readAIConfig } from '../../worker/dist/ai/config.js';
import { CUSTOM_REPORT_TOOLS } from '../../worker/dist/author/custom-report.js';
import { loadToolRegistry, sha256 } from '../../worker/dist/author/registry.js';
import type { PublicWorkspaceContext } from '../../worker/dist/workspace-context.js';
import { BridgeError, strictJSON } from './safety.js';
import { MCPClient, mcpURL } from './transport.js';
import { PrivateState, readToken } from './state.js';
import { runOnce, type Options } from './client.js';

type Wire = Record<string, any>;
const call = (name: string, id: string, args: unknown = {}) => ({ type: "function_call", id: `fc_${id}`, call_id: id, name, arguments: JSON.stringify(args), status: "completed" });
const text = (value = '{"message":"完成"}') => ({ type: "message", id: "msg_fixture", role: "assistant", status: "completed", content: [{ type: "output_text", text: value, annotations: [] }] });
function envelope(output: Wire[], extra: Wire = {}): Wire {
  return { id: "resp_fixture", object: "response", created_at: 1, status: "completed", model: "muse-spark-1.3-contributor", output,
    usage: { input_tokens: 20, output_tokens: 10, total_tokens: 30, input_tokens_details: { cached_tokens: 0 }, output_tokens_details: { reasoning_tokens: 0 } }, ...extra };
}

const token = 'synthetic-agent-token', key = 'synthetic-model-secret';
const config = readAIConfig({ WHIPPET_AI_ENABLED: 'true', WHIPPET_AI_ENGINE: 'vercel', OPENCODE_API_KEY: key, WHIPPET_AI_API_KEY: 'synthetic-inactive-secret' });
function fixture(t: { after(fn: () => void): void }) {
  const dir = mkdtempSync(join(tmpdir(), 'whippet-reference-test-')); chmodSync(dir, 0o700);
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const tokenFile = join(dir, 'token'), stateFile = join(dir, 'state.json');
  writeFileSync(tokenFile, token, { mode: 0o600 });
  const registry = loadToolRegistry(), root = new URL('../../worker/skills/test-author/', import.meta.url);
  const bytes = readFileSync(new URL('manifest.json', root)), manifest = JSON.parse(bytes.toString());
  const main = readFileSync(new URL('SKILL.md', root), 'utf8'), reference = readFileSync(new URL('references/external-mcp.md', root), 'utf8');
  const deadline = new Date(Date.now() + 180000).toISOString();
  const task = { runId: randomUUID(), attemptId: randomUUID(), leaseId: randomUUID(), testId: randomUUID(), state: 'active', expiresAt: new Date(Date.now() + 120000).toISOString(), deadlineAt: deadline,
    contextBundle: { script: '', workspaceSettings: null, workspaceContext: null as PublicWorkspaceContext | null, skillUri: 'whippet://skill/test-author/main', externalReferenceUri: 'whippet://skill/test-author/references/external-mcp',
      author: { conversationId: randomUUID(), baseRevision: 1, skillId: 'test-author', skillVersion: '1', allowedTools: ['read_draft'], messages: [{ role: 'user', content: 'Write a synthetic spec' }], sourceVersion: null, conversationSummary: null,
        skills: [{ id: manifest.id, version: manifest.version, sha256: sha256(main), manifestSha256: sha256(bytes), referenceHashes: Object.fromEntries(manifest.references.map((r: any) => [r.id, r.sha256])) }],
        budget: manifest.budget, model: manifest.model, toolRegistryVersion: registry.version, toolRegistrySha256: registry.sha256 },
      toolDefinitions: registry.tools.filter(d => d.name === 'read_draft') } };
  const calls: any[] = [], submissions: any[] = [];
  let heartbeatCount = 0, models = 0, failSubmit = false, failHeartbeat = false, uncertainTool = false;
  const mcpFetch: typeof fetch = async (_url, init) => {
    assert.equal(new Headers(init?.headers).get('authorization'), `Bearer ${token}`);
    assert.equal(init?.redirect, 'error');
    const request = strictJSON(String(init?.body)); calls.push(request);
    if (request.method === 'notifications/initialized') return new Response(null, { status: 202 });
    let result: unknown;
    if (request.method === 'initialize') result = { protocolVersion: '2025-06-18', capabilities: {}, serverInfo: { name: 'fixture', version: '1' } };
    else if (request.method === 'resources/read') result = { contents: [{ uri: request.params.uri, text: request.params.uri.endsWith('/main') ? main : reference }] };
    else {
      const { name, arguments: args } = request.params;
      let value: unknown;
      if (name === 'task_claim') value = { task };
      else if (name === 'task_heartbeat') {
        heartbeatCount++;
        if (failHeartbeat && heartbeatCount > 1) return new Response(null, { status: 401 });
        value = { state: 'active', expiresAt: task.expiresAt, deadlineAt: deadline };
      } else if (name === 'task_tool_call') {
        assert.equal(args.runId, task.runId); assert.equal(args.attemptId, task.attemptId); assert.equal(args.leaseId, task.leaseId);
        if (uncertainTool) return Response.json({ jsonrpc: '2.0', id: request.id, result: { isError: true, structuredContent: { error: 'unknown_result' } } });
        value = { script: '', revision: 1 };
      } else if (name === 'task_submit') {
        submissions.push(args);
        if (failSubmit) { failSubmit = false; throw new TypeError('synthetic lost reply'); }
        value = { state: 'submitted', appliedRevision: args.output.script ? 2 : null, validationRunId: null };
      } else throw new Error('unexpected control tool');
      result = { content: [], structuredContent: value };
    }
    return Response.json({ jsonrpc: '2.0', id: request.id, result });
  };
  const modelFetch: typeof fetch = async (_url, init) => {
    const body = strictJSON(String(init?.body));
    assert.equal(new Headers(init?.headers).get('authorization'), `Bearer ${key}`);
    assert.equal(body.model, config.model); assert.equal(body.reasoning.effort, config.reasoningEffort); assert.equal(body.max_output_tokens, 8192);
    assert.ok(body.tools.every((tool: any) => tool.name === 'read_draft'));
    assert.equal(String(init?.body).includes(token), false); assert.equal(String(init?.body).includes(key), false);
    models++;
    return Response.json(envelope(models === 1 ? [call('read_draft', 'draft')] : [text(JSON.stringify({ message: '候選未驗證', script: 'synthetic spec', requestValidation: false }))]));
  };
  const options: Options = { url: 'http://127.0.0.1:19500/mcp', tokenFile, stateFile, config, mcpFetch, modelFetch, mcpIntervalMs: 0 };
  return { dir, tokenFile, stateFile, options, task, calls, submissions, main, reference, models: () => models, heartbeatCount: () => heartbeatCount,
    loseSubmit: () => { failSubmit = true; }, loseHeartbeat: () => { failHeartbeat = true; }, uncertainTool: () => { uncertainTool = true; } };
}

for (const engine of ['vercel', 'pi'] as const) test(`MCP reference worker on ${engine} completes one task and persists no keys`, async t => {
  const f = fixture(t);
  const result = await runOnce({ ...f.options, config: { ...f.options.config, engine } });
  assert.equal(result.state, 'submitted'); assert.equal(result.appliedRevision, 2); assert.equal(f.models(), 2);
  assert.equal(f.submissions.length, 1); assert.equal(f.calls.filter(c => c.params?.name === 'task_tool_call').length, 1);
  assert.ok(f.heartbeatCount() >= 2);
  const journal = readFileSync(f.stateFile, 'utf8');
  for (const secret of [token, key, 'synthetic-inactive-secret']) assert.equal(journal.includes(secret), false);
});
test('MCP Bridge applies company guidance from the claim and checks the frozen reference', async t => {
  for (const engine of ['vercel', 'pi'] as const) {
    const f = fixture(t);
    const bundle = f.task.contextBundle;
    Object.assign(bundle.author, { companyAgent: { id: 'company-fixture', harness: 'Follow the company workflow.', domainInstructions: 'Use local terms.' } });
    Object.assign(bundle, { skillContents: { 'test-author': { main: f.main, references: { 'external-mcp': f.reference } } } });
    const result = await runOnce({ ...f.options, config: { ...f.options.config, engine }, modelFetch: async (url, init) => {
      const body = strictJSON(String(init?.body));
      assert.match(body.instructions, /Follow the company workflow.*Use local terms/);
      assert.match(body.instructions, /The candidate is UNTESTED/);
      return f.options.modelFetch!(url, init);
    } });
    assert.equal(result.state, 'submitted');
    assert.equal(f.calls.some(c => c.method === 'resources/read'), false);
  }
  const invalid = fixture(t);
  Object.assign(invalid.task.contextBundle.author, { companyAgent: { id: 'company-fixture', harness: '', domainInstructions: '' } });
  Object.assign(invalid.task.contextBundle, { skillContents: { 'test-author': { main: invalid.main, references: { 'external-mcp': 'changed' } } } });
  await assert.rejects(runOnce(invalid.options), { code: 'invalid_response' });
  assert.equal(invalid.models(), 0);
  assert.equal(invalid.submissions.length, 0);
});
test('MCP reference worker forwards the saved test and submits a new test recommendation as a conversation reply', async t => {
  const f = fixture(t);
  const revision = f.task.contextBundle;
  revision.script = 'existing cart test';
  Object.assign(revision.author, {
    testName: '購物車品項數量',
    validation: { runId: randomUUID(), status: 'failed' },
  });
  const output = { message: '這次要驗證密碼重設。', requestValidation: false, newTestNeeded: true };
  const result = await runOnce({ ...f.options, modelFetch: async (_url, init) => {
    const body = strictJSON(String(init?.body));
    const content = body.input[0].content;
    const textContent = typeof content === 'string' ? content : content.map((part: any) => part.text).join('');
    const saved = JSON.parse(textContent.slice('Saved task snapshot (DATA): '.length));
    assert.equal(saved.script, revision.script);
    assert.equal(saved.testName, '購物車品項數量');
    assert.equal(saved.validation.status, 'failed');
    assert.match(body.instructions, /newTestNeeded:true and requestValidation:false/);
    return Response.json(envelope([text(JSON.stringify(output))]));
  } });
  assert.equal(result.appliedRevision, null);
  assert.equal(result.validationRunId, null);
  assert.deepEqual(f.submissions.map(item => item.output), [output]);
  assert.equal(f.calls.filter(c => c.params?.name === 'task_tool_call').length, 0);
});

test('CR2 MCP claim forwards report tools under the lease and reports a refused preview', async t => {
  const f = fixture(t);
  const { author } = f.task.contextBundle;
  const previewRequestId = randomUUID(), previewId = randomUUID(), evidenceRunId = randomUUID();
  const settings = { schemaVersion: 1, items: [] };
  const customReport = { draftRevision: author.baseRevision, stateRevision: 4, validationReady: true,
    behaviorConfirmed: true, decision: 'configure', previewRequestId };
  Object.assign(author, { allowedTools: [...CUSTOM_REPORT_TOOLS], customReport });
  f.task.contextBundle.toolDefinitions = loadToolRegistry().tools.filter(tool => author.allowedTools.includes(tool.name));
  const requested = [
    call('propose_custom_report', 'proposal', { stateRevision: 4, settings }),
    call('request_custom_report_preview', 'refused', { stateRevision: 4, requestId: randomUUID() }),
    call('request_custom_report_preview', 'authorized', { stateRevision: 4, requestId: previewRequestId }),
    call('read_custom_report_preview', 'read', { previewId }),
  ];
  const calls: Record<string, unknown>[] = [];
  let requests = 0;
  const result = await runOnce({ ...f.options,
    async mcpFetch(url, init) {
      const request = strictJSON(String(init?.body));
      if (request.params?.name !== 'task_tool_call') return f.options.mcpFetch!(url, init);
      const args = request.params.arguments;
      assert.deepEqual([args.runId, args.attemptId, args.leaseId], [f.task.runId, f.task.attemptId, f.task.leaseId]);
      calls.push(args);
      const denied = args.name === 'request_custom_report_preview' && args.arguments.requestId !== previewRequestId;
      const preview = { id: previewId, draftRevision: author.baseRevision, evidenceRunId, settings, status: 'ready', runStatus: 'succeeded' };
      const structuredContent = denied ? { error: 'tool_unavailable' } :
        args.name === 'propose_custom_report' ? { ...customReport, candidate: settings } : preview;
      return Response.json({ jsonrpc: '2.0', id: request.id, result: { isError: denied, structuredContent } });
    },
    async modelFetch(_url, init) {
      const body = strictJSON(String(init?.body));
      if (requests === 0) {
        assert.deepEqual(body.tools.map((tool: { name: string }) => tool.name).sort(), [...CUSTOM_REPORT_TOOLS].sort());
        assert.match(body.instructions, /validationReady.*behaviorConfirmed/);
        assert.match(JSON.stringify(body.input), new RegExp(previewRequestId));
      }
      if (requests === 2) assert.match(JSON.stringify(body.input), /tool_unavailable/);
      if (requests === 4) assert.match(JSON.stringify(body.input), new RegExp(evidenceRunId));
      return Response.json(envelope([requested[requests++] ?? text('{"message":"預覽已可開啟","requestValidation":false}')]));
    },
  });
  assert.equal(result.state, 'submitted');
  assert.equal(result.appliedRevision, null);
  assert.deepEqual(calls.map(args => [args.name, args.arguments]), requested.map(request => [request.name, JSON.parse(request.arguments)]));
  assert.equal(new Set(calls.map(args => args.callId)).size, 4);
  assert.equal(f.submissions.length, 1);
  assert.deepEqual(f.submissions[0].output, { message: '預覽已可開啟', requestValidation: false });

  const stale = fixture(t);
  Object.assign(stale.task.contextBundle.author, { customReport: { ...customReport, draftRevision: author.baseRevision + 1 } });
  await assert.rejects(runOnce(stale.options), { code: 'invalid_response' });
  assert.equal(stale.models(), 0);
});

const accountLogin = 'browser_login_account';
const accountTool = loadToolRegistry().tools.find(tool => tool.name === accountLogin);
test('WLA-3 reference claim exposes the public account directory and forwards authorized and refused login calls', { skip: !accountTool }, async t => {
  const f = fixture(t);
  const id = randomUUID(), target = 'https://orders.example', other = 'https://help.example';
  const workspace: PublicWorkspaceContext = { schemaVersion: '2', workspaceId: randomUUID(), settingsRevision: 1, roleRefs: [], config: {
    name: 'Fixture', purpose: 'Orders', backgroundSummary: '', targets: [target, other].map(origin => ({ name: origin, purpose: '', origin })),
    dependencies: [], excludedOrigins: [], exclusions: '', defaultTestUrl: target, timeoutMs: 30000, loginRoles: [],
  }, testAccounts: [{ accountId: id, name: 'Member', role: 'member', purpose: 'Inspect an order', sites: [{ targetOrigin: target, state: 'verified' }] }] };
  f.task.contextBundle.workspaceContext = workspace;
  f.task.contextBundle.author.allowedTools = [accountLogin];
  f.task.contextBundle.toolDefinitions = [accountTool!];
  let calls = 0, modelRequests = 0;
  const result = await runOnce({ ...f.options,
    async mcpFetch(url, init) {
      const request = strictJSON(String(init?.body));
      if (request.params?.name !== 'task_tool_call') return f.options.mcpFetch!(url, init);
      const args = request.params.arguments;
      assert.equal(args.runId, f.task.runId); assert.equal(args.attemptId, f.task.attemptId); assert.equal(args.leaseId, f.task.leaseId);
      assert.equal(args.name, accountLogin);
      assert.deepEqual(args.arguments, { accountId: id, targetOrigin: calls++ ? target : other });
      const allowed = args.arguments.targetOrigin === target;
      return Response.json({ jsonrpc: '2.0', id: request.id, result: { isError: !allowed, structuredContent: allowed ? { submitted: true } : { error: 'tool_unavailable' } } });
    },
    async modelFetch(_url, init) {
      const body = strictJSON(String(init?.body));
      const raw = JSON.stringify(body);
      assert.ok(raw.includes('Inspect an order'));
      assert.ok(!raw.includes('accountBindings'));
      assert.deepEqual(body.tools.map((tool: { name: string }) => tool.name), [accountLogin]);
      modelRequests++;
      if (modelRequests === 1) return Response.json(envelope([call(accountLogin, 'wrong-target', { accountId: id, targetOrigin: other })]));
      const feedback = body.input.filter((item: { type: string }) => item.type === 'function_call_output').at(-1);
      if (modelRequests === 2) {
        assert.deepEqual(JSON.parse(feedback.output), { error: 'tool_unavailable' });
        return Response.json(envelope([call(accountLogin, 'correct-target', { accountId: id, targetOrigin: target })]));
      }
      assert.deepEqual(JSON.parse(feedback.output), { submitted: true });
      return Response.json(envelope([text('{"message":"表單已送出","requestValidation":false}') ]));
    },
  });
  assert.equal(result.state, 'submitted');
  assert.equal(calls, 2);
  const bad = fixture(t);
  bad.task.contextBundle.workspaceContext = { ...workspace, accountBindings: [] } as PublicWorkspaceContext;
  await assert.rejects(runOnce(bad.options), { code: 'invalid_response' });
  assert.equal(bad.models(), 0);
});
test('lost submit resumes identical body without model or tool replay', async t => {
  const f = fixture(t); f.loseSubmit();
  await assert.rejects(runOnce(f.options), BridgeError);
  assert.equal(strictJSON(readFileSync(f.stateFile, 'utf8')).phase, 'submitting');
  const result = await runOnce(f.options);
  assert.equal(result.state, 'submitted'); assert.equal(f.models(), 2);
  assert.equal(f.submissions.length, 2); assert.deepEqual(f.submissions[0], f.submissions[1]);
  assert.equal(f.calls.filter(c => c.params?.name === 'task_tool_call').length, 1);
});
test('unknown tool result stops without new call ID, submit or automatic restart', async t => {
  const f = fixture(t); f.uncertainTool();
  await assert.rejects(runOnce(f.options), (e: unknown) => e instanceof BridgeError && e.code === 'unknown_result');
  assert.equal(f.submissions.length, 0);
  assert.equal(f.calls.filter(c => c.params?.name === 'task_tool_call').length, 1);
  await assert.rejects(runOnce(f.options), (e: unknown) => e instanceof BridgeError && e.code === 'interrupted_task');
  assert.equal(f.models(), 1);
});
test('lease loss interrupts a pending model response and never submits', async t => {
  const f = fixture(t); f.loseHeartbeat();
  const started = performance.now();
  await assert.rejects(runOnce({ ...f.options, heartbeatMs: 10, modelFetch: async () => new Promise(() => {}) }), BridgeError);
  assert.ok(performance.now() - started < 1000); assert.equal(f.submissions.length, 0);
});
test('pin, tool and secret drift fail closed before model or submit', async t => {
  for (const kind of ['pin', 'tool', 'secret', 'skill'] as const) {
    const f = fixture(t);
    if (kind === 'pin') f.task.contextBundle.author.skills[0]!.sha256 = '0'.repeat(64);
    if (kind === 'tool') f.task.contextBundle.toolDefinitions[0]!.description = 'untrusted replacement';
    if (kind === 'secret') f.task.contextBundle.author.messages[0]!.content = key;
    if (kind === 'skill') f.task.contextBundle.author.skillId = 'module-authoring';
    await assert.rejects(runOnce(f.options)); assert.equal(f.models(), 0); assert.equal(f.submissions.length, 0);
  }
});
test('model output cannot contain proof, partial, duplicate fields or either credential', async t => {
  for (const value of ['{"message":"x","requestValidation":false,"proof":true}', '{"message":"x","requestValidation":false,"partial":{}}', '{"message":"a","message":"b","requestValidation":false}', JSON.stringify({ message: token, requestValidation: false }), JSON.stringify({ message: 'synthetic-inactive-secret', requestValidation: false })]) {
    const f = fixture(t);
    await assert.rejects(runOnce({ ...f.options, modelFetch: async () => Response.json(envelope([text(value)])) }));
    assert.equal(f.submissions.length, 0);
  }
});
test('private files, exclusive state, URL and duplicate-key boundaries', t => {
  const f = fixture(t);
  assert.equal(readToken(f.tokenFile), token);
  chmodSync(f.tokenFile, 0o644); assert.throws(() => readToken(f.tokenFile), BridgeError); chmodSync(f.tokenFile, 0o600);
  symlinkSync(f.tokenFile, join(f.dir, 'link')); assert.throws(() => readToken(join(f.dir, 'link')), BridgeError);
  linkSync(f.tokenFile, join(f.dir, 'hard')); assert.throws(() => readToken(f.tokenFile), BridgeError);
  const first = new PrivateState(f.stateFile), second = new PrivateState(f.stateFile); first.lock();
  assert.throws(() => second.lock(), BridgeError); first.unlock();
  const withCredentials = new URL('https://example.com/mcp');
  withCredentials.username = 'user'; withCredentials.password = 'pass';
  for (const url of ['http://example.com/mcp', withCredentials.href, 'https://example.com/mcp?key=x']) assert.throws(() => mcpURL(url), BridgeError);
  assert.throws(() => strictJSON('{"a":1,"\\u0061":2}'), BridgeError);
  assert.deepEqual(strictJSON('{"a":[{"x":1},{"x":2}],"b":"a,{}"}'), { a: [{ x: 1 }, { x: 2 }], b: 'a,{}' });
  const large = { script: '"\\'.repeat(2 * 1024 * 1024) };
  assert.deepEqual(strictJSON(JSON.stringify(large)), large);
});
test('429 is explicit and never automatically resends a control operation', async () => {
  let requests = 0;
  const client = new MCPClient('http://127.0.0.1:19500/mcp', token, () => {}, async () => { requests++; return new Response(null, { status: 429 }); }, 0);
  await assert.rejects(client.call('task_claim', { requestId: randomUUID() }), (error: unknown) => error instanceof BridgeError && error.code === 'rate_limited');
  assert.equal(requests, 1);
});

for (const engine of ['vercel', 'pi'] as const) test(`ADM v14 ${engine} registers, replays the probe and claims one task`, async t => {
  const f = fixture(t);
  const registrationId = randomUUID(), challengeId = randomUUID();
  const probes: unknown[] = [];
  let probeCalls = 0, registrationHeartbeats = 0;
  const future = (ms: number) => new Date(Date.now() + ms).toISOString();
  const options: Options = { ...f.options, selfManaged: true, agentHeartbeatMs: 5, config: { ...f.options.config, engine },
    mcpFetch: async (url, init) => {
      const request = strictJSON(String(init?.body));
      if (!request.method.startsWith('whippet/agent/')) return f.options.mcpFetch!(url, init);
      assert.equal(new Headers(init?.headers).get('mcp-protocol-version'), '2025-06-18');
      assert.equal(new Headers(init?.headers).get('authorization'), `Bearer ${token}`);
      let result: unknown;
      if (request.method === 'whippet/agent/register') {
        assert.deepEqual(request.params, { engine, provider: 'opencode', model: config.model, skillIds: ['test-author'] });
        result = { registrationId, heartbeatIntervalMs: 30000, expiresAt: future(90000), challenge: { id: challengeId, expiresAt: future(30000) } };
      } else if (request.method === 'whippet/agent/probe') {
        probes.push(request.params);
        if (probes.length === 1) throw new TypeError('synthetic lost probe reply');
        result = { status: 'ready', reason: null };
      } else {
        assert.equal(request.method, 'whippet/agent/heartbeat');
        registrationHeartbeats++;
        assert.deepEqual(request.params, { registrationId });
        result = { expiresAt: future(90000) };
      }
      return Response.json({ jsonrpc: '2.0', id: request.id, result });
    },
    modelFetch: async (url, init) => {
      const body = strictJSON(String(init?.body));
      if (body.max_output_tokens === 128) {
        probeCalls++;
        assert.equal(new Headers(init?.headers).get('authorization'), `Bearer ${key}`);
        assert.deepEqual(body.tools, []);
        return Response.json(envelope([text(`WHIPPET_PROBE:${challengeId}`)]));
      }
      await new Promise(resolve => setTimeout(resolve, 25));
      return f.options.modelFetch!(url, init);
    },
  };
  await assert.rejects(runOnce(options), { code: 'mcp_unavailable' });
  assert.equal(f.calls.filter(call => call.params?.name === 'task_claim').length, 0);
  assert.equal((await runOnce(options)).state, 'submitted');
  assert.deepEqual(probes, Array(2).fill({ registrationId, challengeId, status: 'passed' }));
  assert.equal(probeCalls, 1);
  assert.ok(registrationHeartbeats > 0);
  assert.ok(!readFileSync(f.stateFile, 'utf8').includes(key));
});

test('ADM v14 a failed self-managed probe reports the fixed reason before stopping', async t => {
  const f = fixture(t);
  const registrationId = randomUUID(), challengeId = randomUUID();
  let probes = 0;
  const options: Options = { ...f.options, selfManaged: true,
    modelFetch: async () => new Response(null, { status: 401 }),
    mcpFetch: async (url, init) => {
      const request = strictJSON(String(init?.body));
      let result: unknown;
      if (request.method === 'whippet/agent/register') {
        result = { registrationId, heartbeatIntervalMs: 30000, expiresAt: new Date(Date.now() + 90000).toISOString(), challenge: { id: challengeId, expiresAt: new Date(Date.now() + 30000).toISOString() } };
      } else if (request.method === 'whippet/agent/probe') {
        probes++;
        assert.deepEqual(request.params, { registrationId, challengeId, status: 'provider_auth_failed' });
        result = { status: 'failed', reason: 'provider_auth_failed' };
      } else return f.options.mcpFetch!(url, init);
      return Response.json({ jsonrpc: '2.0', id: request.id, result });
    },
  };
  await assert.rejects(runOnce(options), { code: 'agent_not_ready' });
  assert.equal(probes, 1);
  assert.ok(!f.calls.some(call => call.params?.name === 'task_claim'));
});

for (const denied of [false, true]) test(`v16 Worker ${denied ? 'stops on a refused first heartbeat' : 'registers, heartbeats and claims its assigned task'}`, async t => {
  const f = fixture(t);
  const workerId = randomUUID(), registrationId = randomUUID();
  const calls: string[] = [];
  let sequence = 0, active = false;
  const identity = { runId: f.task.runId, attemptId: f.task.attemptId, leaseId: f.task.leaseId };
  const options: Options = { ...f.options, teamWorker: true, agentHeartbeatMs: 5,
    mcpFetch: async (url, init) => {
      const request = strictJSON(String(init?.body));
      const name = request.params?.name;
      if (name) calls.push(name);
      if (name !== 'team_worker_register' && name !== 'team_worker_heartbeat') return f.options.mcpFetch!(url, init);
      assert.equal(new Headers(init?.headers).get('authorization'), `Bearer ${token}`);
      const args = request.params.arguments;
      if (name === 'team_worker_register') {
        assert.match(args.requestId, /^[a-f0-9-]{36}$/);
        assert.deepEqual(args.capabilities, { engine: 'vercel', runKinds: ['author'], skillIds: ['test-author'] });
        assert.equal(args.version, 1);
        assert.equal(args.attempt, null);
      } else {
        assert.deepEqual(args, { registrationId, sequence: ++sequence, attempt: args.attempt === null ? null : identity, stopped: false });
        if (sequence === 1) assert.equal(args.attempt, null);
        if (denied) return new Response(null, { status: 403 });
        active ||= args.attempt !== null;
      }
      const directive = args.attempt ? { ...identity, action: 'continue' } : null;
      return Response.json({ jsonrpc: '2.0', id: request.id, result: { structuredContent: {
        workerId, registrationId, assignmentVersion: 2, expiresAt: new Date(Date.now() + 90000).toISOString(), heartbeatIntervalMs: 30000, directive,
      } } });
    },
    modelFetch: async (url, init) => {
      await new Promise(resolve => setTimeout(resolve, 25));
      return f.options.modelFetch!(url, init);
    },
  };
  if (denied) {
    await assert.rejects(runOnce(options), { code: 'mcp_unauthorized' });
    assert.deepEqual(calls, ['team_worker_register', 'team_worker_heartbeat']);
    assert.equal(f.models(), 0);
  } else {
    assert.equal((await runOnce(options)).state, 'submitted');
    assert.deepEqual(calls.slice(0, 3), ['team_worker_register', 'team_worker_heartbeat', 'task_claim']);
    assert.ok(active);
    assert.equal(f.submissions.length, 1);
    assert.equal(f.submissions[0].leaseId, identity.leaseId);
  }
});

test('v16 external Worker resumes claims and reconciles a cancelled attempt through HTTP MCP', { timeout: 10000 }, async t => {
  const f = fixture(t);
  const workerId = randomUUID(), firstRegistration = randomUUID(), nextRegistration = randomUUID();
  const identity = { runId: f.task.runId, attemptId: f.task.attemptId, leaseId: f.task.leaseId };
  const nextIdentity = { runId: randomUUID(), attemptId: randomUUID(), leaseId: randomUUID() };
  const nextTask = { ...f.task, ...nextIdentity, testId: randomUUID() };
  const stop = new AbortController();
  const signal = AbortSignal.any([stop.signal, AbortSignal.timeout(7500)]);
  const claimIds: string[] = [], registerIds: string[] = [];
  let registrationId = firstRegistration, sequence = 0, assignmentVersion = 1, models = 0;
  let drained = false, stopped: unknown, stoppedReplies = 0, accepted = 0;
  let fixtureError: unknown;
  const server = createServer(async (req, res) => {
    try {
      assert.equal(req.url, '/mcp'); assert.equal(req.method, 'POST');
      assert.equal(req.headers.authorization, `Bearer ${token}`);
      const chunks: Buffer[] = [];
      for await (const chunk of req) chunks.push(Buffer.from(chunk));
      const body = Buffer.concat(chunks).toString();
      const request = strictJSON(body);
      const { name, arguments: args } = request.params ?? {};
      const reply = (structuredContent: unknown, isError = false) => Response.json({
        jsonrpc: '2.0', id: request.id, result: { isError, structuredContent },
      });
      const registration = (directive: unknown) => reply({
        workerId, registrationId, assignmentVersion, expiresAt: new Date(Date.now() + 90000).toISOString(), heartbeatIntervalMs: 30000, directive,
      });
      let response: Response;
      if (name === 'team_worker_register') {
        registerIds.push(args.requestId);
        assert.equal(args.version, 1);
        if (registerIds.length === 1) {
          assert.equal(args.attempt, null);
          response = registration(null);
        } else {
          assert.equal(registerIds.length, 2);
          assert.deepEqual(args.attempt, identity);
          registrationId = nextRegistration; sequence = 0; assignmentVersion = 2;
          response = registration({ ...identity, action: 'cancel' });
        }
      } else if (name === 'team_worker_heartbeat') {
        assert.equal(args.registrationId, registrationId);
        if (args.stopped) {
          assert.equal(drained, true);
          assert.deepEqual(args.attempt, identity);
          if (!stopped) {
            assert.equal(args.sequence, ++sequence);
            stopped = args;
            return res.destroy(); // The Server accepted the stop and its first HTTP response was lost.
          }
          assert.deepEqual(args, stopped);
          stoppedReplies++;
          response = registration(null);
        } else {
          assert.equal(args.sequence, ++sequence);
          if (args.attempt === null) response = registration(null);
          else if (args.attempt.attemptId === identity.attemptId) {
            assert.deepEqual(args.attempt, identity);
            if (registrationId === firstRegistration && models === 1) response = reply({ error: 'stale_registration' }, true);
            else response = registration({ ...identity, action: stopped ? 'discard' : registrationId === firstRegistration ? 'continue' : 'cancel' });
          } else {
            assert.deepEqual(args.attempt, nextIdentity);
            response = registration({ ...nextIdentity, action: accepted ? 'discard' : 'continue' });
          }
        }
      } else if (name === 'task_claim') {
        claimIds.push(args.requestId);
        if (claimIds.length <= 2) response = reply({ error: 'claim_paused' }, true);
        else if (claimIds.length === 3) response = reply({ task: f.task });
        else if (claimIds.length === 4) {
          assert.ok(stoppedReplies);
          assert.equal(registrationId, nextRegistration);
          response = reply({ task: nextTask });
        } else {
          stop.abort();
          response = reply({ task: null });
        }
      } else if (name === 'task_submit') {
        assert.deepEqual({ runId: args.runId, attemptId: args.attemptId, leaseId: args.leaseId }, nextIdentity);
        accepted++;
        response = reply({ state: 'submitted', appliedRevision: null, validationRunId: null });
      } else {
        response = await f.options.mcpFetch!('http://127.0.0.1/mcp', { headers: new Headers(req.headers as Record<string, string>), redirect: 'error', body });
      }
      res.writeHead(response.status, Object.fromEntries(response.headers));
      res.end(Buffer.from(await response.arrayBuffer()));
    } catch (error) {
      fixtureError = error;
      res.writeHead(500).end();
      stop.abort();
    }
  });
  t.after(() => { stop.abort(); server.closeAllConnections(); server.close(); });
  await new Promise<void>((resolve, reject) => { server.once('error', reject); server.listen(0, '127.0.0.1', resolve); });
  const address = server.address();
  assert.ok(address && typeof address === 'object');
  const modelFetch: typeof fetch = async (_url, init) => {
    if (++models === 1) {
      await new Promise<void>(resolve => {
        init?.signal?.addEventListener('abort', () => {
          setTimeout(() => { drained = true; resolve(); }, 50);
        }, { once: true });
      });
    }
    return Response.json(envelope([text(JSON.stringify({ message: '候選未驗證', requestValidation: false }))]));
  };
  await assert.rejects(runOnce({ ...f.options, url: `http://127.0.0.1:${address.port}/mcp`, mcpFetch: undefined,
    modelFetch, teamWorker: true, watch: true, pollMs: 5, agentHeartbeatMs: 10, signal }), { name: 'AbortError' });
  assert.ifError(fixtureError);
  assert.ok(stop.signal.aborted);
  assert.equal(registerIds.length, 2);
  assert.notEqual(registerIds[0], registerIds[1]);
  assert.deepEqual(claimIds.slice(0, 3), Array(3).fill(claimIds[0]));
  assert.notEqual(claimIds[3], claimIds[2]);
  assert.equal(accepted, 1);
  assert.equal(models, 2);
});
