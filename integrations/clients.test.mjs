import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { buildTemplates } from './m365.mjs'
import { toolsFor } from './modes.mjs'
import { callTool, listWorkspaces, parseArguments } from './enterprise.mjs'

const origin = 'https://whippet.example'
const read = path => JSON.parse(readFileSync(new URL(path, import.meta.url)))
const manifest = read('m365/manifest.json')
const agent = read('m365/' + manifest.copilotAgents.declarativeAgents[0].file)
const plugin = read('m365/' + agent.actions[0].file)
const runtime = plugin.runtimes[0]
const { name, description, inputSchema } = read('../contracts/tools/interactive-v1.json')
  .tools.find(t => t.name === 'workspace_list')

test('M365 pins only the delegated workspace_list contract', () => {
  assert.equal(plugin.runtimes.length, 1)
  assert.equal(runtime.type, 'RemoteMCPServer')
  assert.equal(runtime.auth.type, 'OAuthPluginVault')
  assert.equal(runtime.spec.url, 'https://${{WHIPPET_DOMAIN}}/mcp/interactive/v1')
  assert.deepEqual(runtime.run_for_functions, [name])
  assert.deepEqual(plugin.functions, [{ name, description }])
  assert.deepEqual(runtime.spec.mcp_tool_description.tools, [{ name, description, inputSchema }])
})

const init = { protocolVersion: '2025-06-18', capabilities: { tools: {} } }
const cursor = 'opaque+/token=='
function simulate(...results) {
  return async (url, options) => {
    const { method, id, params } = JSON.parse(options.body)
    assert.equal(url, origin + '/mcp/interactive/v1')
    assert.equal(options.redirect, 'error')
    assert.equal(options.headers.Authorization, 'Bearer synthetic')
    if (method === 'initialize') assert.equal(params.protocolVersion, init.protocolVersion)
    else assert.equal(options.headers['MCP-Protocol-Version'], init.protocolVersion)
    const [expected, result] = results.shift()
    assert.equal(method, expected)
    if (method === 'notifications/initialized') {
      assert.equal(id, undefined)
      return new Response(null, { status: 202 })
    }
    if (method === 'tools/call') {
      assert.deepEqual(params, { name, arguments: id === 3 ? { limit: 25 } : { limit: 25, cursor } })
    }
    return result instanceof Response ? result : Response.json({ jsonrpc: '2.0', id, result })
  }
}

const start = [['initialize', init], ['notifications/initialized'], ['tools/list', { tools: [{ name }] }]]
const first = { workspaceId: '00000000-0000-4000-8000-000000000001', name: 'QA' }
const second = { workspaceId: '00000000-0000-4000-8000-000000000002', name: 'second' }
const page = ['tools/call', { structuredContent: { items: [first], nextCursor: cursor } }]

test('enterprise client follows cursors and projects approved fields', async () => {
  const send = simulate(...start, page, ['tools/call', {
    structuredContent: { items: [{ ...second, extra: 'hidden' }] },
  }])
  assert.deepEqual(await listWorkspaces(origin, 'synthetic', send), [first, second])
})

test('stop on unsafe origin, incompatible version, denial, tool failure or repeated cursor', async () => {
  await assert.rejects(listWorkspaces('http://whippet.example', 'synthetic', simulate()), /configuration/)
  const run = (...steps) => listWorkspaces(origin, 'synthetic', simulate(...steps))
  await assert.rejects(run(['initialize', {}]), /Incompatible/)
  await assert.rejects(run(...start, ['tools/call', new Response('private', { status: 403 })]), /^Error: HTTP 403$/)
  await assert.rejects(run(...start, ['tools/call', { isError: true }]), /Tool failed/)
  await assert.rejects(run(...start, page, page), /pagination/)
})

const registry = read('../contracts/tools/interactive-v1.json')
const reads = ['workspace_list', 'workspace_get_context', 'test_search', 'test_get',
  'catalog_search', 'catalog_get', 'run_search', 'run_status', 'report_get']
const proposals = ['draft_create', 'draft_get', 'plan_get', 'plan_propose']
const hasProposal = registry.tools.some(t => proposals.includes(t.name))

// Exercise receipt handling in XA-03 checkouts too. A partial XA-04 registry must fail.
const complete = structuredClone(registry)
if (!hasProposal) {
  for (const name of proposals) {
    const tool = structuredClone(registry.tools.find(t => t.name === 'test_get'))
    tool.name = name
    if (name === 'draft_create' || name === 'plan_propose') {
      tool.effect = 'candidate'
      const required = name === 'draft_create' ? ['workspaceId', 'requestId', 'name', 'description']
        : ['workspaceId', 'requestId', 'testId', 'editingSessionId', 'revision', 'contextRevision', 'planRevision', 'stages']
      tool.inputSchema.required = required
      tool.inputSchema.properties = Object.fromEntries(required.map(key => [key, {}]))
    }
    complete.tools.push(tool)
  }
}

test('templates pin matching names, descriptions and schemas without auto-discovery', () => {
  assert.deepEqual(buildTemplates(), { 'manifest.json': manifest, 'ai-plugin.json': plugin,
    'declarativeAgent.json': agent })
  for (const mode of ['read', 'propose']) {
    if (mode === 'propose' && !hasProposal) {
      assert.throws(() => buildTemplates(mode), /contract/)
    }
    const expanded = structuredClone(complete)
    expanded.tools.push({ ...registry.tools[0], name: 'run_request' })
    const files = buildTemplates(mode, expanded)
    const generated = files['ai-plugin.json']
    const server = generated.runtimes[0]
    const names = mode === 'read' ? reads : [...reads, ...proposals]
    assert.deepEqual(server.run_for_functions.toSorted(), names.toSorted())
    assert.deepEqual(server.auth, runtime.auth)
    assert.equal(server.spec.url, runtime.spec.url)
    const pinned = server.run_for_functions.map(n => complete.tools.find(t => t.name === n))
    assert.deepEqual(generated.functions, pinned.map(({ name, description }) => ({ name, description })))
    assert.deepEqual(server.spec.mcp_tool_description.tools,
      pinned.map(({ name, description, inputSchema }) => ({ name, description, inputSchema })))
    assert.equal(files['declarativeAgent.json'].instructions.includes('requestId'), mode === 'propose')
  }
  for (const effect of ['candidate', 'execute']) {
    assert.throws(() => toolsFor('minimal', { ...registry, tools: [{ ...registry.tools[0], effect }] }), /contract/)
  }
  assert.throws(() => toolsFor('read', { ...registry, tools: [...registry.tools, registry.tools[0]] }), /contract/)
})

test('rejects duplicate arguments, out-of-mode tools and missing server grants', async () => {
  assert.throws(() => parseArguments(String.raw`{"args":[{"id":1,"\u0069d":2}]}`), /Duplicate/)
  assert.deepEqual(parseArguments('{"query":"a:b"}'), { query: 'a:b' })
  const never = () => assert.fail('unexpected network access')
  for (const [mode, tool] of [['minimal', 'test_get'], ['read', 'draft_create'], ['execute', 'run_request']]) {
    await assert.rejects(callTool(origin, 'synthetic', mode, tool, {}, never), /unavailable|configuration/)
  }
  const args = { workspaceId: first.workspaceId }
  await assert.rejects(callTool(origin, 'synthetic', 'read', 'workspace_get_context', args,
    simulate(...start)), /unavailable/)
  await assert.rejects(callTool(origin, 'synthetic', 'read', 'workspace_get_context',
    { ...args, confirmed: true }, never), /invalid_input/)
})

function transport(tool, receive) {
  const setup = simulate(...start.slice(0, 2), ['tools/list', { tools: [{ name: tool }] }])
  return async (url, options) => {
    const { method, params, id } = JSON.parse(options.body)
    if (method !== 'tools/call') return setup(url, options)
    assert.equal(params.name, tool)
    return Response.json({ jsonrpc: '2.0', id, result: receive(params.arguments) })
  }
}

test('read passes opaque search cursors and suppresses arbitrary tool errors', async () => {
  const args = { workspaceId: first.workspaceId, query: 'QA', cursor, limit: 3 }
  const run = receive => callTool(origin, 'synthetic', 'read', 'test_search', args,
    transport('test_search', receive))
  assert.deepEqual(await run(input => {
    assert.deepEqual(input, args)
    return { structuredContent: { items: [] } }
  }), { items: [] })
  await assert.rejects(run(() => ({ isError: true, structuredContent: { error: { code: 'private' } } })),
    /^Error: Tool failed$/)
})

test('proposal writes require stable UUIDs and never replay automatically', async () => {
  const draft = { workspaceId: first.workspaceId, requestId: second.workspaceId, name: 'QA', description: 'test' }
  const plan = { workspaceId: first.workspaceId, requestId: first.workspaceId, testId: second.workspaceId,
    editingSessionId: first.workspaceId, revision: 1, contextRevision: 1, planRevision: 0,
    stages: [{ id: 's1', title: 'QA', action: 'reuse', moduleVersionId: second.workspaceId, args: {} }] }
  for (const [tool, args] of [['draft_create', draft], ['plan_propose', plan]]) {
    const sent = []
    const run = (input, receive) => callTool(origin, 'synthetic', 'propose', tool, input,
      transport(tool, body => {
        sent.push(body)
        return receive()
      }), complete)
    for (const requestId of [undefined, 'wrong']) {
      await assert.rejects(run({ ...args, requestId }), /invalid_input/)
    }
    await assert.rejects(run(args, () => { throw new Error('offline') }), /offline/)
    assert.deepEqual(sent, [args])
    for (const code of ['request_conflict', 'stale_revision']) {
      await assert.rejects(run(args, () => ({ isError: true, structuredContent: { error: { code } } })),
        { message: code })
    }
    assert.deepEqual(sent, [args, args, args])
  }
})
