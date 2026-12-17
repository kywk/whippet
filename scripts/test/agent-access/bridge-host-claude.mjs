// REAL Claude Code as the Bridge CLI host (one model call). Protocol: JSON lines over stdin/stdout.
// The wrapper brokers the tool (read_draft) through the Bridge; Claude Code itself gets NO tools and no MCP.
import { createInterface } from 'node:readline';
import { spawn } from 'node:child_process';
import { mkdtempSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
const lines = createInterface({ input: process.stdin })[Symbol.asyncIterator]();
const send = v => process.stdout.write(JSON.stringify(v) + '\n');
const next = async () => JSON.parse((await lines.next()).value);
const task = await next();
const origin = (JSON.stringify(task.input).match(/https?:\/\/[0-9.]+:\d+/) || [])[0];
send({ type: 'tool', id: 'c1', name: 'read_draft', arguments: {} });
const draft = await next();
const prompt = `Write ONE Playwright test file (TypeScript, \`import { test, expect } from '@playwright/test'\`) for the shop at ${origin}/ . Steps: open ${origin}/ ; click the button named "加入購物車"; click the button named "增加一罐"; expect getByTestId('quantity') to have text "2"; expect getByTestId('total') to have text "NT$120". Reply with ONLY a JSON object {"message": "<one sentence in Traditional Chinese>", "script": "<the full file>"} and nothing else.`;
const cwd = mkdtempSync(join(tmpdir(), 'w2-claude-'));
const args = ['-p', '--output-format', 'json', '--tools', '', '--strict-mcp-config', '--mcp-config', '{"mcpServers":{}}', '--setting-sources', '', '--disable-slash-commands', '--no-session-persistence', '--model', process.env.W2_CLAUDE_MODEL || 'haiku'];
const child = spawn(process.env.W2_CLAUDE_BIN, args, { cwd, stdio: ['pipe', 'pipe', 'ignore'], env: { PATH: process.env.PATH, HOME: process.env.HOME } });
let out = ''; child.stdout.on('data', d => out += d);
child.stdin.end(prompt);
process.on('SIGTERM', () => { child.kill('SIGTERM'); process.exit(143); });
const code = await new Promise(r => child.on('close', r));
if (code !== 0) { process.exit(2); }
const reply = JSON.parse(out); const text = String(reply.result ?? '').replace(/^```(?:json)?\s*|\s*```$/g, '').trim();
const parsed = JSON.parse(text);
send({ type: 'progress', step: `claude-code:${reply.usage?.output_tokens ?? '?'}tok:draftrev${draft.result?.baseRevision ?? '?'}` });
send({ type: 'result', kind: 'candidate', payload: { message: String(parsed.message).slice(0, 2000), script: String(parsed.script), requestValidation: true } });
