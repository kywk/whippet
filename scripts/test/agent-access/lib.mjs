// Shared helpers for the Agent Access first-batch E2E (QA W1).
import { spawn, spawnSync } from 'node:child_process';
import { createServer } from 'node:net';
import { request as httpsRequest } from 'node:https';
import { request as httpRequest } from 'node:http';
import { readFileSync, mkdirSync, writeFileSync, existsSync, openSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { homedir } from 'node:os';
import { fileURLToPath } from 'node:url';

export const HERE = dirname(fileURLToPath(import.meta.url));
export const REPO = resolve(HERE, '../../..');
// Isolated test state must live outside the repo (Dropbox-synced tree):
// default ~/workspace/tests/whippet/agent-access, override with WHIPPET_AA_LOCAL.
export const LOCAL = process.env.WHIPPET_AA_LOCAL
  ? resolve(process.env.WHIPPET_AA_LOCAL)
  : join(homedir(), 'workspace/tests/whippet/agent-access');
export const STATE_FILE = join(LOCAL, 'state.json');
export const sleep = ms => new Promise(r => setTimeout(r, ms));
export const log = (...a) => console.log(new Date().toISOString().slice(11, 23), ...a);

export function sh(cmd, args, opts = {}) {
  const r = spawnSync(cmd, args, { encoding: 'utf8', ...opts });
  if (r.status !== 0 && !opts.allowFail) {
    throw new Error(`${cmd} ${args.join(' ')} exit=${r.status}\n${(r.stdout || '').slice(-1500)}${(r.stderr || '').slice(-1500)}`);
  }
  return r;
}

export function freePort() {
  return new Promise((res, rej) => {
    const s = createServer();
    s.listen(0, '127.0.0.1', () => { const p = s.address().port; s.close(() => res(p)); });
    s.on('error', rej);
  });
}

export function spawnLogged(name, cmd, args, env, cwd) {
  mkdirSync(join(LOCAL, 'logs'), { recursive: true });
  const out = openSync(join(LOCAL, 'logs', name + '.log'), 'a');
  const child = spawn(cmd, args, { env, cwd, stdio: ['ignore', out, out], detached: false });
  return child;
}

export const readState = () => (existsSync(STATE_FILE) ? JSON.parse(readFileSync(STATE_FILE, 'utf8')) : null);
export const writeState = s => { mkdirSync(LOCAL, { recursive: true }); writeFileSync(STATE_FILE, JSON.stringify(s, null, 2)); };

// Minimal JSON client with a CA pin. Never follows redirects.
export function makeClient({ base, ca, origin, adminToken }) {
  const u = new URL(base);
  const req = u.protocol === 'https:' ? httpsRequest : httpRequest;
  async function call(method, path, { body, cookie, headers = {}, admin = false, raw = false } = {}) {
    const payload = body === undefined ? undefined : JSON.stringify(body);
    const h = { Accept: 'application/json', ...headers };
    if (payload !== undefined) { h['Content-Type'] = 'application/json'; h['Content-Length'] = Buffer.byteLength(payload); }
    if (method !== 'GET' && method !== 'HEAD') h.Origin = origin;
    if (cookie) h.Cookie = cookie;
    if (admin) h['X-Whippet-Admin-Token'] = adminToken;
    return new Promise((res, rej) => {
      const r = req({ host: u.hostname, port: u.port, path, method, headers: h, ca, rejectUnauthorized: !!ca || u.protocol === 'http:' ? true : true }, resp => {
        const chunks = [];
        resp.on('data', c => chunks.push(c));
        resp.on('end', () => {
          const buf = Buffer.concat(chunks);
          const text = buf.toString('utf8');
          let json; try { json = JSON.parse(text); } catch { json = undefined; }
          res({ status: resp.statusCode, headers: resp.headers, text, json, buf: raw ? buf : undefined });
        });
      });
      r.setTimeout(60000, () => r.destroy(new Error('timeout ' + method + ' ' + path)));
      r.on('error', rej);
      if (payload !== undefined) r.write(payload);
      r.end();
    });
  }
  return { call };
}
