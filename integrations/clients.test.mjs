import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { listWorkspaces } from './enterprise.mjs'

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
const cursor = 'a'.repeat(64)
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
