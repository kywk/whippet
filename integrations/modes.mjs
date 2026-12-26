import { readFileSync } from 'node:fs'

const contract = JSON.parse(readFileSync(new URL('../contracts/tools/interactive-v1.json', import.meta.url)))
const minimal = ['workspace_list']
const read = [...minimal, 'workspace_get_context', 'test_search', 'test_get',
  'catalog_search', 'catalog_get', 'run_search', 'run_status', 'report_get']
const writes = ['draft_create', 'plan_propose']
const modes = new Map([
  ['minimal', minimal],
  ['read', read],
  ['propose', [...read, 'draft_get', 'plan_get', ...writes]],
])

// Registry additions and server discovery must never grant new capabilities.
export function toolsFor(mode = 'minimal', registry = contract) {
  const names = modes.get(mode)
  if (!names || registry.schemaVersion !== 1) throw new Error('Invalid configuration')
  return names.map(name => {
    const matches = registry.tools.filter(tool => tool.name === name)
    const tool = matches[0]
    const write = writes.includes(name)
    if (matches.length !== 1 || tool.side !== 'server' || !tool.description ||
        tool.effect !== (write ? 'candidate' : 'read') || tool.inputSchema?.type !== 'object' ||
        tool.inputSchema.additionalProperties !== false ||
        (write && !tool.inputSchema.required?.includes('requestId'))) {
      throw new Error(`Missing or incompatible contract: ${name}`)
    }
    return tool
  })
}
