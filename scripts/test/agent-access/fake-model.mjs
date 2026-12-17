// SIMULATED MODEL. OpenAI-compatible fake (Responses + Chat Completions, tool calls)
// driven by scripted turns (see brain.mjs). Everything else in the stack is real.
import { createServer as createHttp } from 'node:http';
import { createServer as createHttps } from 'node:https';
import { readFileSync, appendFileSync } from 'node:fs';
import { decide } from './brain.mjs';

const cfg = JSON.parse(process.argv[2]);
const trace = e => appendFileSync(cfg.trace, JSON.stringify({ t: new Date().toISOString(), ...e }) + '\n');
const state = { config: {}, counters: {}, upstreamRequests: 0 };

const readBody = req => new Promise(res => { const c = []; req.on('data', d => c.push(d)); req.on('end', () => res(Buffer.concat(c).toString('utf8'))); });
const send = (res, status, obj) => { res.writeHead(status, { 'Content-Type': 'application/json' }); res.end(JSON.stringify(obj)); };
let seq = 0;
const nid = p => `${p}_${Date.now().toString(36)}${(++seq).toString(36)}`;

// Both wires normalize to one transcript: [{role, content, tool_calls?, tool_call_id?}].
function normalize(kind, j) {
  if (kind === 'chat') {
    return { messages: j.messages || [], tools: (j.tools || []).map(t => ({ name: t.function?.name, description: t.function?.description, parameters: t.function?.parameters })), model: j.model };
  }
  const messages = [];
  if (j.instructions) messages.push({ role: 'system', content: j.instructions });
  const input = typeof j.input === 'string' ? [{ type: 'message', role: 'user', content: j.input }] : j.input || [];
  for (const it of input) {
    if (it.type === 'function_call') {
      let a = messages.at(-1);
      if (a?.role !== 'assistant') { a = { role: 'assistant', content: null }; messages.push(a); }
      (a.tool_calls ||= []).push({ id: it.call_id, type: 'function', function: { name: it.name, arguments: it.arguments } });
    } else if (it.type === 'function_call_output') messages.push({ role: 'tool', tool_call_id: it.call_id, content: it.output });
    else if (it.type === 'reasoning') continue;
    else messages.push({ role: it.role, content: typeof it.content === 'string' ? it.content : (it.content || []).map(p => p.text).join('\n') });
  }
  return { messages, tools: (j.tools || []).map(t => ({ name: t.name, description: t.description, parameters: t.parameters })), model: j.model };
}

function render(kind, model, reply) {
  const calls = (reply.toolCalls || []).map(c => ({ id: nid('call'), name: c.name, arguments: JSON.stringify(c.arguments) }));
  const usage = { in: 200, out: 50 };
  if (kind === 'chat') {
    return { id: nid('chatcmpl'), object: 'chat.completion', model, created: Math.floor(Date.now() / 1000),
      choices: [{ index: 0, finish_reason: calls.length ? 'tool_calls' : 'stop', message: { role: 'assistant', content: reply.text ?? null, ...(calls.length ? { tool_calls: calls.map(c => ({ id: c.id, type: 'function', function: { name: c.name, arguments: c.arguments } })) } : {}) } }],
      usage: { prompt_tokens: usage.in, completion_tokens: usage.out, total_tokens: usage.in + usage.out } };
  }
  const output = [];
  if (reply.text) output.push({ type: 'message', id: nid('msg'), status: 'completed', role: 'assistant', content: [{ type: 'output_text', text: reply.text, annotations: [] }] });
  for (const c of calls) output.push({ type: 'function_call', id: nid('fc'), status: 'completed', call_id: c.id, name: c.name, arguments: c.arguments });
  return { id: nid('resp'), object: 'response', model, created_at: Math.floor(Date.now() / 1000), status: 'completed', output,
    usage: { input_tokens: usage.in, output_tokens: usage.out, total_tokens: usage.in + usage.out } };
}

async function handler(req, res) {
  const url = new URL(req.url, 'http://x');
  const raw = await readBody(req);
  if (url.pathname === '/__health') return send(res, 200, { ok: true });
  if (url.pathname === '/__config' && req.method === 'POST') { state.config = JSON.parse(raw); state.counters = {}; return send(res, 200, { ok: true }); }
  if (url.pathname === '/__stats') return send(res, 200, state);
  const auth = (req.headers.authorization || '').replace(/^Bearer /, '');
  const role = cfg.keys[auth];
  let j = null; try { j = JSON.parse(raw); } catch {}
  const entry = { path: url.pathname, role: role || 'badkey', port: req.socket.localPort, body: j };
  if (!role) { trace({ ...entry, status: 401 }); return send(res, 401, { error: { message: 'invalid api key' } }); }
  if (!j) { trace({ ...entry, status: 400 }); return send(res, 400, { error: { message: 'bad json' } }); }

  // Manager intent gate (HTTPS /intent/v1/responses)
  if (url.pathname === '/intent/v1/responses') {
    trace({ ...entry, status: 200, answer: 'allow' });
    return send(res, 200, { id: nid('resp'), object: 'response', model: 'fake-intent', status: 'completed',
      output: [{ type: 'message', id: nid('msg'), status: 'completed', role: 'assistant', content: [{ type: 'output_text', text: 'allow', annotations: [] }] }] });
  }
  const m = url.pathname.match(/^\/v1\/(responses|chat\/completions)$/);
  if (!m) { trace({ ...entry, status: 404 }); return send(res, 404, { error: { message: 'not found' } }); }
  const kind = m[1] === 'responses' ? 'responses' : 'chat';
  if (role !== kind) { trace({ ...entry, status: 404, note: 'wrong protocol for key' }); return send(res, 404, { error: { message: 'model not found for this protocol' } }); }
  if (j.stream) { trace({ ...entry, status: 400 }); return send(res, 400, { error: { message: 'stream unsupported' } }); }
  state.upstreamRequests++;
  const t = normalize(kind, j);
  appendFileSync(cfg.trace.replace(".jsonl", "-bodies.jsonl"), JSON.stringify({ t: new Date().toISOString(), kind, normalized: t }) + "\n");
  const lastUser = [...t.messages].reverse().find(m => m.role === 'user')?.content || '';
  if (/【慢】/.test(lastUser)) { entry.slow = true; await new Promise(r => setTimeout(r, state.config.delayMs || 25000)); }
  const reply = decide(t, state);
  trace({ ...entry, body: undefined, status: 200, protocol: kind, model: t.model, tools: t.tools.map(x => x.name), turn: reply.turn, toolCalls: (reply.toolCalls || []).map(c => c.name), text: reply.text?.slice(0, 120), lastToolResults: t.messages.filter(x => x.role === 'tool').slice(-1).map(x => String(x.content).slice(0, 200)) });
  return send(res, 200, render(kind, t.model || 'fake', reply));
}
for (const p of [cfg.httpPort, cfg.http2Port]) createHttp(handler).listen(p, '127.0.0.1');
createHttps({ cert: readFileSync(cfg.cert), key: readFileSync(cfg.key) }, handler).listen(cfg.httpsPort, '127.0.0.1');
