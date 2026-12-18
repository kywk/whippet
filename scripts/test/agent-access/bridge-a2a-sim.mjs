// SIMULATED local A2A host (no LLM). Serves an Agent Card and JSON-RPC message/send, tasks/get, tasks/cancel.
// "[hang]" in the task keeps it working until cancelled. Logs every request to a JSONL file for the E2E.
import { createServer } from 'node:http';
import { appendFileSync } from 'node:fs';
import { createHash } from 'node:crypto';
import { spec } from './brain.mjs';
const [port, logFile, canonicalPath] = [Number(process.argv[2]), process.argv[3], process.argv[4]];
const { canonical } = await import(canonicalPath);
const card = { name: 'w2-sim-a2a', description: 'simulated', url: `http://127.0.0.1:${port}/a2a`, version: '1', skills: [{ id: 'test-author', name: 'test-author' }] };
const cardSha = 'sha256:' + createHash('sha256').update(canonical(card)).digest('hex');
const tasks = new Map();
const log = e => appendFileSync(logFile, JSON.stringify({ t: Date.now(), ...e }) + '\n');
createServer((req, res) => {
  const chunks = []; req.on('data', c => chunks.push(c));
  req.on('end', () => {
    const body = Buffer.concat(chunks).toString();
    const json = (v, s = 200) => { res.writeHead(s, { 'content-type': 'application/json' }); res.end(JSON.stringify(v)); };
    if (req.url === '/__card-sha') return json({ cardSha });
    if (req.url === '/.well-known/agent-card.json') { log({ m: 'card' }); return json(card); }
    const rpc = JSON.parse(body || '{}'); log({ m: rpc.method, auth: !!req.headers.authorization });
    if (rpc.method === 'message/send') {
      const text = JSON.stringify(rpc.params.message.parts);
      const id = 'task-' + tasks.size; const origin = (text.match(/https?:\/\/[0-9.]+:\d+/) || [])[0];
      tasks.set(id, { id, hang: /\[hang\]/.test(text), polls: 0, state: 'working', origin });
      return json({ jsonrpc: '2.0', id: rpc.id, result: { id, contextId: 'ctx-' + id, status: { state: 'working' } } });
    }
    const t = tasks.get(rpc.params?.id);
    if (!t) return json({ jsonrpc: '2.0', id: rpc.id, error: { code: -32001, message: 'task not found' } });
    if (rpc.method === 'tasks/cancel') { t.state = 'canceled'; return json({ jsonrpc: '2.0', id: rpc.id, result: { id: t.id, status: { state: 'canceled' } } }); }
    if (rpc.method === 'tasks/get') {
      if (t.state === 'working' && !t.hang && ++t.polls >= 2) t.state = 'completed';
      const result = { id: t.id, status: { state: t.state } };
      if (t.state === 'completed') result.artifacts = [{ artifactId: 'result', parts: [{ kind: 'data', data: { kind: 'candidate', payload: { message: 'A2A（模擬宿主）已撰寫：兩罐合計 NT$120。', script: spec(t.origin || 'http://127.0.0.1:1', 'A2A 兩罐合計'), requestValidation: false } } }] }];
      return json({ jsonrpc: '2.0', id: rpc.id, result });
    }
    json({ jsonrpc: '2.0', id: rpc.id, error: { code: -32601, message: 'unknown' } });
  });
}).listen(port, '127.0.0.1', () => console.log(JSON.stringify({ listening: port, cardSha })));
