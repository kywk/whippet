import { readFileSync } from 'node:fs'
import { pathToFileURL } from 'node:url'
import { toolsFor } from './modes.mjs'

const protocol = '2025-06-18'
const safeCodes = new Set(['request_conflict', 'stale_revision', 'review_required', 'forbidden',
  'not_found', 'invalid_input', 'rate_limited', 'temporarily_unavailable', 'expired', 'approval_required'])

// XA-01 uses stateless Streamable HTTP with JSON responses.
async function connect(origin, token, send, tool) {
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
  if (!tools.some(entry => entry.name === tool.name)) throw new Error('Tool unavailable')
  return async args => {
    const result = await rpc('tools/call', { name: tool.name, arguments: args })
    const data = result.structuredContent
    if (result.isError || !data || typeof data !== 'object' || Array.isArray(data) || data.error) {
      const code = data?.error?.code
      throw new Error(safeCodes.has(code) ? code : 'Tool failed')
    }
    if (Buffer.byteLength(JSON.stringify(data)) > tool.limits.maxOutputBytes) throw new Error('Tool failed')
    return data
  }
}

// Parse once before connecting. Count source keys too, since JSON.parse collapses duplicates.
export function parseArguments(raw) {
  let keys = 0
  const args = JSON.parse(raw, (_, value) => {
    if (value && typeof value === 'object' && !Array.isArray(value)) keys += Object.keys(value).length
    return value
  })
  const strings = raw.match(/"(?:[^"\\]|\\.)*"\s*:?/g) ?? []
  if (strings.filter(s => s.endsWith(':')).length !== keys) throw new Error('Duplicate key')
  return args
}

function isUUID(value) {
  return typeof value === 'string' && /^[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}$/i.test(value)
}

// Check the subset of registry keywords used by the four 1.3 writes before sending.
function matchesInput(value, schema) {
  switch (schema.type) {
    case 'object':
      return value !== null && typeof value === 'object' && !Array.isArray(value) &&
        schema.required.every(key => Object.hasOwn(value, key)) &&
        Object.entries(value).every(([key, item]) => Object.hasOwn(schema.properties, key) &&
          matchesInput(item, schema.properties[key]))
    case 'array':
      return Array.isArray(value) && value.every(item => matchesInput(item, schema.items))
    case 'integer':
      return Number.isSafeInteger(value) && value >= schema.minimum
    case 'string':
      return typeof value === 'string' && (schema.format !== 'uuid' || isUUID(value)) &&
        (!schema.pattern || new RegExp(schema.pattern).test(value)) &&
        (!schema.enum || schema.enum.includes(value)) &&
        (!schema.minLength || value.length >= schema.minLength) &&
        (!schema.maxLength || [...value].length <= schema.maxLength) &&
        (!schema['x-maxUtf8Bytes'] || Buffer.byteLength(value) <= schema['x-maxUtf8Bytes'])
    default:
      return false
  }
}

export async function callTool(origin, token, mode, name, args, send = fetch, registry) {
  const tool = toolsFor(mode, registry).find(t => t.name === name)
  if (!tool) throw new Error('Tool unavailable')
  // Snapshot before the first await. Never generate or replace a receipt key on retry.
  const raw = JSON.stringify(args)
  if (!raw || Buffer.byteLength(raw) > tool.limits.maxInputBytes) throw new Error('invalid_input')
  const input = JSON.parse(raw)
  const { properties, required = [] } = tool.inputSchema
  if (!input || typeof input !== 'object' || Array.isArray(input) ||
      Object.keys(input).some(key => !Object.hasOwn(properties, key)) ||
      required.some(key => !Object.hasOwn(input, key)) ||
      (tool.effect !== 'read' && !isUUID(input.requestId)) ||
      ((tool.effect === 'queue' || required.includes('assignmentId')) && !matchesInput(input, tool.inputSchema)) ||
      (tool.effect === 'queue' && input.approvalId.toLowerCase() === input.requestId.toLowerCase())) {
    throw new Error('invalid_input')
  }
  const call = await connect(origin, token, send, tool)
  return call(input)
}

export async function listWorkspaces(origin, token, send = fetch) {
  const call = await connect(origin, token, send, toolsFor()[0])
  const items = []
  let cursor
  const seen = new Set()
  do {
    const page = await call({ limit: 25, cursor })
    if (!Array.isArray(page.items)) throw new Error('Tool failed')
    for (const { workspaceId, name } of page.items) {
      if (typeof workspaceId !== 'string' || typeof name !== 'string') throw new Error('Invalid item')
      items.push({ workspaceId, name })
    }
    cursor = page.nextCursor
    if (cursor == null || cursor === '') break
    if (typeof cursor !== 'string' || seen.has(cursor) || seen.size >= 59) {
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
    const origin = process.env.WHIPPET_ORIGIN
    const [mode, name, file] = process.argv.slice(2)
    if (process.argv.length === 2) console.log(JSON.stringify(await listWorkspaces(origin, token)))
    else if (process.argv.length === 5) {
      const args = parseArguments(readFileSync(file, 'utf8'))
      console.log(JSON.stringify(await callTool(origin, token, mode, name, args)))
    } else throw new Error('Invalid configuration')
  } catch (error) {
    const safe = /^HTTP \d{3}$/.test(error.message) || safeCodes.has(error.message)
    console.error(safe ? error.message : '工具呼叫失敗')
    process.exitCode = 1
  }
}
