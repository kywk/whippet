// Deterministic CLI "agent" for the Bridge CLI adapter (JSON lines over stdin/stdout). SIMULATED model: no LLM.
// Behaviour comes from the task text (what the QA user typed): [hang] never answers, [probe-tools] lists tools.
import { createInterface } from 'node:readline';
import { spec } from './brain.mjs';
const lines = createInterface({ input: process.stdin })[Symbol.asyncIterator]();
const send = v => process.stdout.write(JSON.stringify(v) + '\n');
const next = async () => JSON.parse((await lines.next()).value);
const task = await next();
const text = JSON.stringify(task.input);
const origin = (text.match(/https?:\/\/[0-9.]+:\d+/) || [])[0];
let n = 0;
const tool = async (name, args) => { send({ type: 'tool', id: 'c' + ++n, name, arguments: args }); return next(); };
if (/\[hang\]/.test(text)) { send({ type: 'progress', step: 'hang' }); await new Promise(() => {}); }
const draft = await tool('read_draft', {});
send({ type: 'progress', step: 'read_draft:' + draft.type });
if (origin && task.allowedTools.includes('browser_navigate') && /\[browser\]/.test(text)) {
  const nav = await tool('browser_navigate', { url: origin + '/' });
  send({ type: 'progress', step: 'browser_navigate:' + nav.type });
}
send({ type: 'result', kind: 'candidate', payload: { message: 'Bridge 已撰寫：兩罐合計 NT$120。', script: spec(origin || 'http://127.0.0.1:1', 'Bridge 兩罐合計'), requestValidation: true } });
