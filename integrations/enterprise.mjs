import { readFileSync } from 'node:fs'
import { pathToFileURL } from 'node:url'

const protocol = '2025-06-18'
const tool = 'workspace_list'

// XA-01 uses stateless Streamable HTTP with JSON responses.
export async function listWorkspaces(origin, token, send = fetch) {
  const url = new URL(origin)
  if (url.protocol !== 'https:' || url.origin !== origin || !token || /\s/.test(token)) {
    throw new Error('Invalid configuration')
  }
  const headers = {
    Authorization: `Bearer ${token}`,
    Accept: 'application/json, text/event-stream',
    'Content-Type': 'application/json',
  }
  let id = 0
  async function rpc(method, params) {
    const notification = method === 'notifications/initialized'
    const request = { jsonrpc: '2.0', method, params }
    if (!notification) request.id = ++id
    const response = await send(origin + '/mcp/interactive/v1', {
      method: 'POST', headers: { ...headers }, redirect: 'error', credentials: 'omit',
      body: JSON.stringify(request), signal: AbortSignal.timeout(10000),
    })
    if (response.status !== (notification ? 202 : 200)) throw new Error(`HTTP ${response.status}`)
    if (notification) return
    const message = await response.json()
    if (message.jsonrpc !== '2.0' || message.id !== id || message.error || !message.result) {
      throw new Error('Invalid MCP response')
    }
    return message.result
  }

  const init = await rpc('initialize', {
    protocolVersion: protocol, capabilities: {}, clientInfo: { name: 'whippet-enterprise', version: '1' },
  })
  if (init.protocolVersion !== protocol || !init.capabilities?.tools) throw new Error('Incompatible MCP')
  headers['MCP-Protocol-Version'] = protocol
  await rpc('notifications/initialized', {})
  const { tools } = await rpc('tools/list', {})
  if (!tools.some(entry => entry.name === tool)) throw new Error('Tool unavailable')

  const items = []
  let cursor
  const seen = new Set()
  do {
    const result = await rpc('tools/call', { name: tool, arguments: { limit: 25, cursor } })
    const page = result.structuredContent
    if (result.isError || page?.error || !Array.isArray(page?.items)) throw new Error('Tool failed')
    for (const { workspaceId, name } of page.items) {
      if (typeof workspaceId !== 'string' || typeof name !== 'string') throw new Error('Invalid item')
      items.push({ workspaceId, name })
    }
    cursor = page.nextCursor
    if (cursor == null || cursor === '') break
    if (typeof cursor !== 'string' || !/^[a-f0-9]{64}$/.test(cursor) || seen.has(cursor) || seen.size >= 59) {
      throw new Error('Invalid or excessive pagination')
    }
    seen.add(cursor)
  } while (cursor)
  return items
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  try {
    if (process.stdin.isTTY) throw new Error('Pipe required')
    const token = readFileSync(0, 'utf8').trim()
    console.log(JSON.stringify(await listWorkspaces(process.env.WHIPPET_ORIGIN, token)))
  } catch (error) {
    console.error(/^HTTP \d{3}$/.test(error.message) ? error.message : '工作區查詢失敗')
    process.exitCode = 1
  }
}
