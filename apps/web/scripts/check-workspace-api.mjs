// Focused API boundary check. Synthetic responses only; no network or credentials.
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

// Resolve transitive TypeScript imports with the same bundler as the Web app.
async function loadModule(entry) {
  const result = await build({
    configFile: false,
    logLevel: 'error',
    build: {
      write: false,
      minify: false,
      lib: { entry: fileURLToPath(new URL(entry, import.meta.url)), formats: ['es'] },
      rollupOptions: {
        onwarn(warning, warn) {
          if (warning.code === 'CIRCULAR_DEPENDENCY') throw new Error(warning.message);
          warn(warning);
        },
      },
    },
  });
  const [{ output: [chunk] }] = Array.isArray(result) ? result : [result];
  return import(`data:text/javascript;base64,${Buffer.from(chunk.code).toString('base64')}`);
}
const { createHttpApi, resolveReportUrl, isProtectedCredentialTransport, ApiError } = await loadModule('../src/api.ts');
const { executionCapabilityForScript, scriptOriginLabel } = await loadModule('../src/capabilities.ts');
let checks = 0;
const check = (condition) => { assert.ok(condition); checks++; };
const receiptsOnly = process.argv.includes('--receipts-only');
if (!receiptsOnly) for (const [api, page, allowed] of [
  ['/api', 'https://platform.example/', true],
  ['/api', 'http://localhost:18086/', true],
  ['/api', 'http://127.0.0.1:18086/', true],
  ['/api', 'http://[::1]:18086/', true],
  ['/api', 'http://platform.example/', false],
  ['/api', 'http://localhost.evil.example/', false],
  ['http://remote.example/api', 'http://localhost/', false],
  ['https://user:pass@api.example/api', 'https://platform.example/', false],
]) check(isProtectedCredentialTransport(api, page) === allowed);

if (!receiptsOnly) {
  const page = 'https://platform.example/tools/?admin=managers';
  const report = 'runs/one/artifacts/report.html?download=1#step';
  for (const path of [report, '/api/' + report, '/tools/api/' + report]) {
    check(resolveReportUrl(path, '/tools/api/', page) === 'https://platform.example/tools/api/' + report);
  }
  check(resolveReportUrl('/api/' + report, '/api', page) === 'https://platform.example/api/' + report);
  check(resolveReportUrl('javascript:alert(1)', '/tools/api', page) === null);
}

const wid = '00000000-0000-4000-8000-000000000101';
const cid = '00000000-0000-4000-8000-000000000102';
const rid = '00000000-0000-4000-8000-000000000103';
const pid = '00000000-0000-4000-8000-000000000104';
const roleId = '00000000-0000-4000-8000-000000000105';
const config = { name: '合成工作區', purpose: '驗測用途', backgroundSummary: '非機密背景', testAccounts: [], targets: [{ testScope: 'unknown', name: '合成網站', purpose: '驗測', origin: 'https://target.example' }], dependencies: [], excludedOrigins: [], exclusions: '', loginRoles: [], defaultTestUrl: 'https://target.example/', timeoutMs: 60000 };
const proposal = { siteReadiness: [], accountCredentials: [], id: pid, workspaceId: wid, conversationId: cid, sourceRunId: rid, baseRevision: 1, contextRevision: 2, status: 'pending', content: config, scopeHash: 'synthetic-scope', scopeConfirmed: false, invalidationReason: null, appliedRevision: null, createdAt: '2026-11-12T00:00:00Z' };
const capabilities = { aiExploration: { available: false, reason: 'scope_confirmation_required' }, aiExecution: { available: false, reason: 'scope_confirmation_required' }, manualExecution: { available: true, reason: null }, credentialLogin: { available: false, reason: 'credentials_required' } };
const workspace = { siteReadiness: [], management: { state: 'active', revision: 1, archiveMode: null, archiveStartedAt: null, archivedAt: null }, id: wid, name: '合成工作區', revision: 1, sites: [], defaultTestUrl: '', timeoutMs: 60000, lifecycle: 'draft', authorizationRevision: 0, scopeStatus: 'unconfirmed', settings: null, conversationId: cid, activeRunId: null, currentProposal: proposal, roles: [{ roleId, secretRef: null, secretVersion: null, configured: false }], secretsAvailable: true, capabilities, permissions: { manageTests: true, manageSettings: true, manageMembers: true, manageWorkspaceAdmins: true, manageAgentTokens: true } };
const run = { authorEngine: 'builtin', scriptOrigin: 'ai', id: rid, workspaceId: wid, testId: null, kind: 'author', authorMode: 'workspace', status: 'queued', createdAt: '2026-11-12T00:00:00Z', editingSessionId: null };
const originalFetch = globalThis.fetch;
const originalWindow = globalThis.window;
const calls = [];
let responseBody;
let status = 200;
globalThis.window = { location: { href: 'http://localhost:18086/' } };
globalThis.fetch = async (url, init) => {
  calls.push({ url, method: init.method, body: init.body ? JSON.parse(init.body) : undefined, redirect: init.redirect, cache: init.cache });
  if (url.endsWith('/messages')) {
    const requestId = init.headers['Idempotency-Key'];
    assert.match(requestId, /^[a-f0-9-]{36}$/);
    return Response.json({ requestId, sequence: 1, state: 'accepted', actions: ['cancel'] }, { status: 202 });
  }
  if (url.endsWith('/events?after=1')) return Response.json({ type: 'receipt', id: url.split('/').at(-2), sequence: 3 });
  if (url.includes('/message-requests/')) return Response.json({ requestId: url.split('/').at(-1), state: 'dispatched', sequence: 3, runId: rid, conversationId: cid });
  if (url.includes('/runs/') && responseBody.run) return Response.json(responseBody.run);
  return new Response(JSON.stringify(responseBody), { status, headers: { 'Content-Type': 'application/json' } });
};
const api = createHttpApi('/api');
async function checkReceiptRecovery() {
  const input = { content: ' 合成訪談原文 ', revision: 1, contextRevision: 2 };
  const posts = [], methods = [], storage = new Map();
  const previous = Object.getOwnPropertyDescriptor(globalThis, 'sessionStorage');
  Object.defineProperty(globalThis, 'sessionStorage', { configurable: true, value: {
    getItem: key => storage.get(key), setItem: (key, value) => storage.set(key, value), removeItem: key => storage.delete(key),
  } });
  const dispatched = requestId => Response.json({ requestId, state: 'dispatched', sequence: 3, runId: rid, conversationId: cid });
  try {
    globalThis.fetch = async (url, init) => {
      methods.push(init.method);
      if (url.endsWith('/messages')) {
        const key = init.headers['Idempotency-Key'];
        posts.push({ key, body: init.body });
        if (posts.length === 1) throw new Error('lost response');
        return dispatched(key);
      }
      if (url.includes('/message-requests/')) return Response.json({}, { status: 404 });
      return Response.json(run);
    };
    assert.equal((await api.sendWorkspaceMessage(wid, input)).run.id, rid);
    assert.deepEqual(methods, ['POST', 'GET', 'POST', 'GET']);
    assert.deepEqual(posts[0], posts[1]);
    assert.deepEqual(JSON.parse(posts[1].body), input);
    assert.equal(storage.size, 0);
    const requestId = posts[0].key;
    const chat = { id: cid, workspaceId: wid, ownerType: 'workspace', contextRevision: 2, conversationSummary: null, messages: [], activeRunId: null };
    let reads = 0, events = 0;
    globalThis.fetch = async (url, init) => {
      assert.equal(init.method, 'GET');
      if (url.endsWith('/conversation')) return Response.json({ ...chat, messageRequest: { requestId, state: 'classifying', sequence: 2 } });
      if (url === `/api/workspaces/${wid}/message-requests/${requestId}/events?after=2`) {
        if (++events === 1) return new Response(null, { status: 204 });
        return Response.json({ type: 'receipt', id: requestId, sequence: 3 });
      }
      assert.equal(url, `/api/workspaces/${wid}/message-requests/${requestId}`);
      if (++reads === 1) return Response.json({ requestId, state: 'rejected', sequence: 1 });
      return dispatched(requestId);
    };
    const resumed = Promise.withResolvers();
    const stop = api.watchMessage(wid, value => { if (value?.refresh) resumed.resolve(); });
    await api.getWorkspaceConversation(wid);
    assert.deepEqual([...storage.values()], [requestId]);
    await resumed.promise;
    stop();
    assert.equal(reads, 2);
    assert.equal(events, 2);
    assert.equal(storage.size, 0);
    const late = Promise.withResolvers();
    const started = Promise.withResolvers();
    const denied = Promise.withResolvers();
    const oldUpdates = [];
    const other = '00000000-0000-4000-8000-000000000201';
    globalThis.fetch = async (url, init) => {
      const workspaceId = url.split('/')[3];
      if (url.endsWith('/conversation')) return Response.json({ ...chat, workspaceId,
        messageRequest: { requestId, state: 'accepted', sequence: 1 } });
      if (workspaceId === wid) {
        started.resolve(init.signal);
        return late.promise;
      }
      return Response.json({}, { status: 403 });
    };
    const leave = api.watchMessage(wid, value => oldUpdates.push(value));
    await api.getWorkspaceConversation(wid);
    const oldRequest = await started.promise;
    leave();
    assert.ok(oldRequest.aborted);
    const leaveOther = api.watchMessage(other, value => {
      if (value?.text && !value.cancel) denied.resolve();
    });
    await api.getWorkspaceConversation(other);
    await denied.promise;
    late.resolve(Response.json({ type: 'receipt', id: requestId, sequence: 3 }));
    await new Promise(resolve => setImmediate(resolve));
    assert.equal(oldUpdates.length, 1);
    assert.deepEqual([...storage.keys()], ['whippet.message.' + wid]);
    leaveOther();
    storage.clear();
    let calls = 0;
    globalThis.fetch = async () => { calls++; return Response.json({ error: { code: 'gateway_unavailable' } }, { status: 503 }); };
    await assert.rejects(api.sendWorkspaceMessage(wid, input), error => error.code === 'gateway_unavailable');
    assert.equal(calls, 1);
    console.log('PASS message recovery: lost response, same key and body, server-only resume, stale sequence, unavailable route.');
  } finally {
    if (previous) Object.defineProperty(globalThis, 'sessionStorage', previous);
    else delete globalThis.sessionStorage;
  }
}
async function checkWorkspaceApi() {
  responseBody = { items: [workspace] };
  const listed = (await api.listWorkspaces())[0];
  check(executionCapabilityForScript(listed.capabilities, 'manual')?.available === true);
  check(executionCapabilityForScript(listed.capabilities, 'ai')?.available === false);
  check(executionCapabilityForScript(listed.capabilities, undefined) === undefined);
  check(executionCapabilityForScript(undefined, 'manual') === undefined);
  check(executionCapabilityForScript({ aiExploration: { available: true, reason: null } }, 'ai') === undefined);
  check(scriptOriginLabel('manual') === '工程師手動修改');
  responseBody = { ...workspace, capabilities: undefined };
  check((await api.getWorkspace(wid)).capabilities === undefined);
  responseBody = { ...workspace, capabilities: { manualExecution: capabilities.manualExecution } };
  const partial = await api.getWorkspace(wid);
  check(partial.capabilities.aiExecution === undefined && partial.capabilities.manualExecution.available);
  responseBody = { ...workspace, capabilities: { manualExecution: { available: true } } };
  check((await api.getWorkspace(wid)).capabilities.manualExecution === undefined);
  const testId = '00000000-0000-4000-8000-000000000106';
  const sessionId = '00000000-0000-4000-8000-000000000107';
  const draft = { testId, editingSessionId: sessionId, revision: 7, script: 'same script', updatedAt: '2026-11-12T00:00:00Z', scriptOrigin: 'ai' };
  responseBody = draft;
  check((await api.getDraft(testId, sessionId)).scriptOrigin === 'ai');
  const unchanged = await api.saveDraft(testId, sessionId, 7, 'same script');
  check(unchanged.revision === 7 && unchanged.scriptOrigin === 'ai');
  assert.deepEqual(calls.at(-1).body, { editingSessionId: sessionId, revision: 7, script: 'same script' }); checks++;
  responseBody = { ...draft, revision: 8, script: 'changed script', scriptOrigin: 'manual' };
  const saved = await api.saveDraft(testId, sessionId, 7, 'changed script');
  check(saved.scriptOrigin === 'manual' && saved.revision === 8);
  check(!Object.hasOwn(calls.at(-1).body, 'scriptOrigin'));
  const version = { id: 'version-fixture', testId, revision: 8, script: saved.script, validationRunId: rid, createdAt: draft.updatedAt, description: '版本說明', backgroundSummary: '驗證背景', summaryRunId: rid, editingSessionId: sessionId, scriptOrigin: 'manual' };
  responseBody = { items: [version] };
  check((await api.listVersions(testId))[0].scriptOrigin === 'manual');
  responseBody = { ...run, scriptOrigin: 'manual' };
  check((await api.getRun(rid)).scriptOrigin === 'manual');
  responseBody = { ...run, scriptOrigin: undefined };
  await assert.rejects(api.getRun(rid), (error) => error.code === 'INVALID_RESPONSE'); checks++;
  responseBody = run;
  check((await api.getRun(rid)).authorEngine === 'builtin');
  responseBody = { ...run, authorEngine: 'external' };
  check((await api.getRun(rid)).authorEngine === 'external');
  responseBody = { ...run, authorEngine: 'unknown' };
  await assert.rejects(api.getRun(rid), (error) => error.code === 'INVALID_RESPONSE'); checks++;
  responseBody = { ...run, authorEngine: null };
  await assert.rejects(api.getRun(rid), (error) => error.code === 'INVALID_RESPONSE'); checks++;
  responseBody = { ...run, scriptOrigin: 'human' };
  await assert.rejects(api.getRun(rid), (error) => error.code === 'INVALID_RESPONSE'); checks++;
  const activity = { authorEngine: 'builtin', id: rid, testId, createdAt: run.createdAt, kind: 'author', status: 'succeeded', authorPartial: { reason: 'checkpoint_saved' } };
  responseBody = { items: [{ ...activity, workspaceSettings: { unrelated: true }, error: '完整執行細節' }] };
  const [projected] = await api.listWorkspaceRunActivity(wid);
  assert.deepEqual(projected.authorPartial, { reason: 'checkpoint_saved' }); checks++;
  check(!Object.hasOwn(projected, 'workspaceSettings') && !Object.hasOwn(projected, 'error'));
  check(calls.at(-1).url === `/api/workspaces/${wid}/run-activity` && calls.at(-1).method === 'GET');
  responseBody = { items: [{ ...activity, status: 'running', authorPartial: null, progressEvents: ['author:model:1:started'] }] };
  const [hot] = await api.listWorkspaceRunActivity('workspace/a', [testId, 'case+ two']);
  const hotUrl = new URL(calls.at(-1).url, 'http://localhost');
  check(hotUrl.pathname === '/api/workspaces/workspace%2Fa/run-activity');
  assert.deepEqual(hotUrl.searchParams.getAll('testId'), [testId, 'case+ two']); checks++;
  assert.deepEqual(hot.progressEvents, ['author:model:1:started']); checks++;
  const requestsBeforeEmptyFilter = calls.length;
  assert.deepEqual(await api.listWorkspaceRunActivity(wid, []), []); checks++;
  check(calls.length === requestsBeforeEmptyFilter);
  responseBody = { items: [{ ...activity, testId: null }] };
  await assert.rejects(api.listWorkspaceRunActivity(wid), (error) => error.code === 'INVALID_RESPONSE'); checks++;
  responseBody = { items: [{ ...activity, authorPartial: { reason: 'unexpected' } }] };
  await assert.rejects(api.listWorkspaceRunActivity(wid), (error) => error.code === 'INVALID_RESPONSE'); checks++;
  responseBody = { items: [{ ...activity, workspaceId: wid }] };
  await assert.rejects(api.listRuns(testId), (error) => error.code === 'INVALID_RESPONSE'); checks++;
  check(calls.at(-1).url === `/api/tests/${testId}/runs`);
  responseBody = workspace;
  check((await api.createWorkspace(' 合成工作區 ')).id === wid);
  assert.deepEqual(calls.at(-1).body, { name: '合成工作區' }); checks++;
  responseBody = { id: cid, workspaceId: wid, ownerType: 'workspace', contextRevision: 2, conversationSummary: null, messages: [], activeRunId: null };
  check((await api.getWorkspaceConversation(wid)).messages.length === 0);
  responseBody = { run, conversationId: cid };
  check((await api.sendWorkspaceMessage(wid, { content: '合成一般需求', revision: 1, contextRevision: 2 })).run.testId === null);
  assert.deepEqual(calls.at(-4).body, { content: '合成一般需求', revision: 1, contextRevision: 2 }); checks++;
  responseBody = { ...proposal, scopeConfirmed: true };
  check((await api.confirmWorkspaceScope(wid, pid, 1)).scopeConfirmed);
  assert.deepEqual(calls.at(-1).body, { baseRevision: 1, confirmed: true }); checks++;
  responseBody = { workspace: { ...workspace, settings: config, revision: 2, lifecycle: 'active' }, proposal: { ...proposal, status: 'applied', appliedRevision: 2 } };
  check((await api.confirmWorkspaceProposal(wid, pid, 1)).workspace.settings.purpose === '驗測用途');
  responseBody = { ...proposal, status: 'cancelled' };
  check((await api.cancelWorkspaceProposal(wid, pid, 1)).status === 'cancelled');
  for (const content of [
    { ...config, testAccounts: undefined },
    { ...config, targets: [{ ...config.targets[0], testScope: undefined }] },
  ]) {
    responseBody = { ...proposal, content };
    await assert.rejects(api.getWorkspaceProposal(wid, pid), (error) => error.code === 'INVALID_RESPONSE'); checks++;
  }

  const guestTarget = { ...config.targets[0], testScope: 'guest' };
  const guestReadiness = { targetOrigin: guestTarget.origin, testScope: 'guest', ready: true, reason: null, accounts: [] };
  const guest = { ...proposal, content: { ...config, targets: [guestTarget], testAccounts: [] }, siteReadiness: [guestReadiness], accountCredentials: [] };
  responseBody = guest;
  const reopenedGuest = await api.getWorkspaceProposal(wid, pid);
  assert.deepEqual(reopenedGuest, guest); checks++;
  check(calls.at(-1).method === 'GET' && calls.at(-1).url === `/api/workspaces/${wid}/proposals/${pid}`);
  responseBody = { workspace: { ...workspace, settings: guest.content, siteReadiness: [guestReadiness], revision: 2, lifecycle: 'active' }, proposal: { ...guest, status: 'applied', appliedRevision: 2 } };
  assert.deepEqual((await api.confirmWorkspaceProposal(wid, pid, 1)).workspace.siteReadiness, [guestReadiness]); checks++;
  assert.deepEqual(calls.at(-1).body, { baseRevision: 1, confirmed: true }); checks++;

  const accountId = '00000000-0000-4000-8000-000000000106';
  const loginTarget = { name: '合成會員站', purpose: '檢查會員功能', origin: 'https://members.example', testScope: 'both' };
  const login = { targetOrigin: loginTarget.origin, loginMethod: 'mfa', entryUrl: null, form: null, success: null };
  const account = { accountId, name: '測試會員', role: '會員', purpose: '檢查會員功能', sites: [login] };
  const blockedSite = { targetOrigin: loginTarget.origin, testScope: 'both', ready: false, reason: 'login_verification_required',
    accounts: [{ accountId, state: 'pending', reason: 'unsupported_login_method', runId: null, verifiedAt: null }] };
  const mixedProposal = { ...guest, content: { ...guest.content, targets: [guestTarget, loginTarget], testAccounts: [account] },
    siteReadiness: [guestReadiness, blockedSite], accountCredentials: [{ accountId, configured: false, secretVersion: null }] };
  responseBody = mixedProposal;
  assert.deepEqual(await api.getWorkspaceProposal(wid, pid), mixedProposal); checks++;
  responseBody = { ...mixedProposal, id: rid };
  await assert.rejects(api.getWorkspaceProposal(wid, pid), (error) => error.code === 'WORKSPACE_CONFLICT'); checks++;
  responseBody = { ...mixedProposal, content: { ...mixedProposal.content, targets: [{ ...loginTarget, testScope: 'other' }] } };
  await assert.rejects(api.getWorkspaceProposal(wid, pid), (error) => error.code === 'INVALID_RESPONSE'); checks++;
  responseBody = { proposal };
  await assert.rejects(api.getWorkspaceProposal(wid, pid), (error) => error instanceof ApiError && error.code === 'INVALID_RESPONSE'); checks++;
  responseBody = { ...workspace, management: undefined };
  await assert.rejects(api.getWorkspace(wid), (error) => error instanceof ApiError && error.code === 'INVALID_RESPONSE'); checks++;
  responseBody = { run: { ...run, workspaceId: 'other' }, conversationId: cid };
  await assert.rejects(api.sendWorkspaceMessage(wid, { content: '合成一般需求', revision: 1, contextRevision: 2 }), (error) => error.code === 'WORKSPACE_CONFLICT'); checks++;

  globalThis.window.location.href = 'http://remote.example/';
  const before = calls.length;
  await assert.rejects(api.saveWorkspaceCredentials(wid, roleId, { expectedSecretVersion: 0, username: 'fixture-user', password: 'fixture-password' }), (error) => error.code === 'INSECURE_TRANSPORT');
  check(calls.length === before);
  globalThis.window.location.href = 'http://localhost:18086/';
  await assert.rejects(api.saveWorkspaceCredentials(wid, roleId, { expectedSecretVersion: null, username: 'fixture-user', password: 'fixture-password' }), (error) => error.code === 'INVALID_CREDENTIAL_VERSION'); checks++;
  responseBody = { roleId, secretRef: 'synthetic-ref', secretVersion: 1, configured: true };
  check((await api.saveWorkspaceCredentials(wid, roleId, { expectedSecretVersion: 0, username: 'fixture-user', password: 'fixture-password' })).configured);
  assert.deepEqual(calls.at(-1).body, { expectedSecretVersion: 0, username: 'fixture-user', password: 'fixture-password' }); checks++;
  check(calls.at(-1).redirect === 'error' && calls.at(-1).cache === 'no-store');
  responseBody = { roleId, secretRef: 'synthetic-ref', secretVersion: 1, configured: false };
  check(!(await api.revokeWorkspaceCredentials(wid, roleId, 1)).configured);
  assert.deepEqual(calls.at(-1).body, { expectedSecretVersion: 1, confirmed: true }); checks++;
  status = 409; responseBody = { error: { code: 'conflict', message: 'fixture-password must never be displayed' } };
  const beforeConflict = calls.length;
  await assert.rejects(api.saveWorkspaceCredentials(wid, roleId, { expectedSecretVersion: 1, username: 'fixture-user', password: 'fixture-password' }), (error) => error.status === 409 && !error.message.includes('fixture-password'));
  check(calls.length === beforeConflict + 1);
  console.log(`Workspace API boundary PASS (${checks} checks; synthetic fetch only).`);
}

try {
  if (!receiptsOnly) await checkWorkspaceApi();
  await checkReceiptRecovery();
  await checkProgress();
  if (!receiptsOnly) await checkDomainRequests();
} finally {
  globalThis.fetch = originalFetch;
  if (originalWindow === undefined) delete globalThis.window; else globalThis.window = originalWindow;
}

async function checkDomainRequests() {
  const seen = [];
  globalThis.fetch = async (url, init) => {
    seen.push([url, init.method, init.body]);
    return Response.json(responseBody, { status });
  };
  status = 200;
  responseBody = { items: [], nextAfter: 'next' };
  const page = () => api.listVersionSummaries('a/b', 'x+y');
  assert.deepEqual(await page(), responseBody);
  assert.deepEqual(seen.pop(), ['/api/tests/a%2Fb/versions?view=summary&limit=25&after=x%2By', 'GET', undefined]);
  responseBody.nextAfter = 'x+y';
  await assert.rejects(page(), error => error instanceof ApiError && error.code === 'INVALID_RESPONSE');

  status = 409;
  responseBody = { error: { code: 'conflict', message: 'fixture' } };
  await assert.rejects(api.createAgentToken('a/b', 'test'), error =>
    error instanceof ApiError && error.status === 409 && error.code === 'conflict' && error.message === 'fixture');
  assert.deepEqual(seen.pop(), ['/api/workspaces/a%2Fb/agent-tokens', 'POST', '{"name":"test"}']);

  const controller = new AbortController();
  let signal;
  globalThis.fetch = (_, init) => new Promise((_, reject) => {
    signal = init.signal;
    signal.addEventListener('abort', () => reject(signal.reason), { once: true });
  });
  const pending = api.agents.listSources('a/b', controller.signal);
  controller.abort();
  assert.equal(signal.aborted, true);
  await assert.rejects(pending, { name: 'AbortError' });
  console.log('PASS domain requests: history paging, Agent errors and cancellation.');
}

async function checkProgress() {
  const { trackProgress } = await loadModule('../src/api/progress.ts');
  const controller = new AbortController();
  const { signal } = controller;
  const paths = [];
  const root = '/api/tests/t/editing-sessions/s';
  let sequence, reads = 0;
  globalThis.fetch = async (path) => {
    paths.push(path);
    if (path === root) return Response.json({
      session: { id: 's', testId: 't', workspaceId: wid, conversationId: cid, createdAt: run.createdAt,
        status: 'active', reclaimPending: false, pendingRunIds: [] },
      workflow: { testId: 't', editingSessionId: 's', sequence: ++reads === 1 ? 2 : 9 },
    });
    if (paths.length === 2) return new Response(null, { status: 204 });
    return Response.json({ type: 'workflow', id: 's', sequence: 6 });
  };
  const events = (after, active) => api.editingEvent('t', 's', after, active);
  await trackProgress({
    signal, cursor: () => sequence, done: () => paths.length >= 5,
    async read(active) { sequence = (await api.getEditingSession('t', 's', active)).workflowSequence; },
    events: async (after, active) => {
      if (after === 9) { paths.push('cursor=' + after); return; }
      return events(after, active);
    },
  });
  assert.deepEqual(paths, [root, root + '/events?after=2', root + '/events?after=2', root, 'cursor=9']);
  for (const value of [{ type: 'receipt', id: 's', sequence: 4 }, { type: 'workflow', id: 'other', sequence: 4 },
    { type: 'workflow', id: 's', sequence: 2 }]) {
    globalThis.fetch = async () => Response.json(value);
    await assert.rejects(events(2, signal), error => error.code === 'INVALID_RESPONSE');
  }
  for (const status of [403, 404]) {
    globalThis.fetch = async () => Response.json({}, { status });
    await assert.rejects(events(2, signal), error => error.status === status);
  }

  const page = new EventTarget();
  globalThis.document = page;
  const pending = Promise.withResolvers();
  const resumed = Promise.withResolvers();
  let stale, updates = 0;
  try {
    const tracking = trackProgress({
      signal, cursor: () => 2, done: () => false,
      events: (_, active) => { stale = active; return pending.promise; },
      async read(active) {
        resumed.resolve();
        await Promise.resolve();
        if (!active.aborted) updates++;
      },
    });
    page.hidden = true;
    page.dispatchEvent(new Event('visibilitychange'));
    assert.ok(stale.aborted);
    pending.resolve(7);
    await new Promise(resolve => setImmediate(resolve));
    assert.equal(updates, 0);
    page.hidden = false;
    page.dispatchEvent(new Event('visibilitychange'));
    await resumed.promise;
    controller.abort();
    await assert.rejects(tracking, { name: 'AbortError' });
    assert.equal(updates, 0);
  } finally { delete globalThis.document; }

  const originalTimer = globalThis.setTimeout;
  const delays = [];
  let attempts = 0, snapshots = 0;
  try {
    globalThis.setTimeout = (callback, ms) => { delays.push(ms); queueMicrotask(callback); };
    await trackProgress({
      signal: new AbortController().signal, cursor: () => 2, done: () => snapshots >= 7,
      async events() { if (++attempts !== 7) throw new Error('offline'); },
      async read() { snapshots++; },
    });
    assert.deepEqual(delays, [1000, 2000, 4000, 8000, 15000, 15000, 1000]);
  } finally { globalThis.setTimeout = originalTimer; }
  console.log('PASS progress: 204, version gaps, identity, visibility, stale replies, abort and reconnect.');
}
