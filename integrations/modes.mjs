import { readFileSync } from 'node:fs'

const contract = JSON.parse(readFileSync(new URL('../contracts/tools/interactive-v1.json', import.meta.url)))
const minimal = ['workspace_list']
const read = [...minimal, 'workspace_get_context', 'test_search', 'test_get',
  'catalog_search', 'catalog_get', 'run_search', 'run_status', 'report_get']
const propose = [...read, 'draft_get', 'plan_get', 'draft_create', 'plan_propose']
const candidates = ['draft_create', 'plan_propose', 'module_propose', 'summary_propose']
const queued = ['validation_request', 'run_request']
const modes = new Map([
  ['minimal', minimal],
  ['read', read],
  ['propose', propose],
  ['external', [...propose, 'module_propose', ...queued, 'summary_propose']],
])

// Registry additions and server discovery must never grant new capabilities.
export function toolsFor(mode = 'minimal', registry = contract) {
  const names = modes.get(mode)
  if (!names || registry.schemaVersion !== 1) throw new Error('Invalid configuration')
  if (mode === 'external' && registry.version !== '1.3') throw new Error('Expected interactive contract 1.3')
  return names.map(name => {
    const matches = registry.tools.filter(tool => tool.name === name)
    const tool = matches[0]
    const effect = queued.includes(name) ? 'queue' : candidates.includes(name) ? 'candidate' : 'read'
    const required = tool?.inputSchema?.required
    if (matches.length !== 1 || tool.side !== 'server' || !tool.description ||
        tool.effect !== effect || tool.inputSchema?.type !== 'object' ||
        tool.inputSchema.additionalProperties !== false ||
        (effect !== 'read' && !required?.includes('requestId')) ||
        (effect === 'queue' && !required?.includes('approvalId')) ||
        (['module_propose', 'summary_propose'].includes(name) && !required?.includes('assignmentId'))) {
      throw new Error(`Missing or incompatible contract: ${name}`)
    }
    return tool
  })
}
