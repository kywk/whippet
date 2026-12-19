// QA-W2: shared helpers for Bridge end-to-end (real Server/Manager/Worker/PG/Chromium; simulated model only for interview + CLI/A2A hosts).
import { spawn } from 'node:child_process';
import { chmodSync, mkdirSync, mkdtempSync, readFileSync, writeFileSync, openSync } from 'node:fs';
import { createServer, request as httpRequest } from 'node:http';
import { request as httpsRequest } from 'node:https';
import { join } from 'node:path';
import { st, api, as, login, expect, eq, rid, uuid, psql, sleep, log, result, save } from './e2e-lib.mjs';
import { HERE, REPO, freePort } from './lib.mjs';

export const BRIDGE_DIR = join(REPO, 'runtimes/agent-bridge');
export const ca = readFileSync(st.ca);
export const priv = (dir, name, text) => { const p = join(dir, name); writeFileSync(p, text, { mode: 0o600 }); chmodSync(p, 0o600); return p; };
export const workDir = () => { const d = mkdtempSync(join(st.dir, 'bridge-')); chmodSync(d, 0o700); return d; };

/** Raw B/* call (what a foreign client or an attacker would do). */
export function bcall(method, path, { token, body, base = st.serverOrigin, headers = {} } = {}) {
  const u = new URL(base + path);
  return new Promise((res, rej) => {
    const payload = body === undefined ? undefined : JSON.stringify(body);
    const r = (u.protocol === 'https:' ? httpsRequest : httpRequest)({ host: u.hostname, port: u.port, path: u.pathname + u.search, method, ca,
      headers: { Accept: 'application/json', ...(payload ? { 'Content-Type': 'application/json', 'Content-Length': Buffer.byteLength(payload) } : {}), ...(token ? { Authorization: 'Bearer ' + token } : {}), ...headers } }, resp => {
      const c = []; resp.on('data', d => c.push(d)); resp.on('end', () => { const text = Buffer.concat(c).toString(); let json; try { json = JSON.parse(text); } catch {} res({ status: resp.statusCode, headers: resp.headers, text, json }); });
    });
    r.on('error', rej); r.setTimeout(30000, () => r.destroy(new Error('timeout'))); if (payload) r.write(payload); r.end();
  });
}

/** Loopback fault proxy: Bridge -> http://127.0.0.1:P -> HTTPS Server. Logs every request; can drop a response after forwarding. */
export async function faultProxy() {
  const port = await freePort(); const seen = []; const rules = [];
  const srv = createServer((req, res) => {
    const chunks = []; req.on('data', c => chunks.push(c));
    req.on('end', () => {
      const body = Buffer.concat(chunks); const u = new URL(st.serverOrigin);
      const line0 = req.method + ' ' + req.url; const rule = rules.find(r => r.n > 0 && (typeof r.match === 'string' ? r.match === line0 : r.match.test(line0)));
      const entry = { t: Date.now(), line: req.method + ' ' + req.url, body: body.toString(), rule: rule?.mode };
      seen.push(entry);
      if (rule?.mode === 'refuse') { rule.n--; req.socket.destroy(); return; }
      const up = httpsRequest({ host: u.hostname, port: u.port, path: req.url, method: req.method, ca, headers: { ...req.headers, host: u.host } }, ur => {
        const out = []; ur.on('data', d => out.push(d)); ur.on('end', () => {
          entry.status = ur.statusCode; entry.resp = Buffer.concat(out).toString();
          if (rule?.mode === 'drop-response') { rule.n--; req.socket.destroy(); return; } // server applied it, client never hears
          res.writeHead(ur.statusCode, ur.headers); res.end(Buffer.concat(out));
        });
      });
      up.on('error', () => req.socket.destroy()); up.end(body);
    });
  });
  await new Promise(r => srv.listen(port, '127.0.0.1', r));
  return { url: `http://127.0.0.1:${port}/api/agent/v1`, seen, rules, close: () => srv.close(), count: re => seen.filter(s => re.test(s.line)).length };
}

/** Spawn the REAL Bridge process (node dist/cli.js) with a 0600 config. */
export function spawnBridge(dir, name, config, { env = {} } = {}) {
  const cfg = priv(dir, name + '.json', JSON.stringify(config));
  const out = openSync(join(st.dir, name + '.log'), 'a');
  const child = spawn('node', [join(BRIDGE_DIR, 'dist/cli.js'), 'run', '--config', cfg], { env: { PATH: process.env.PATH, HOME: process.env.HOME, NODE_EXTRA_CA_CERTS: st.ca, ...env }, stdio: ['ignore', out, out] });
  child.logFile = join(st.dir, name + '.log');
  return child;
}
export function pairBridge(dir, config, code) {
  const cfg = priv(dir, 'pair-config.json', JSON.stringify(config)); const cf = priv(dir, 'pair-code', code + '\n');
  return new Promise(resolve => {
    const c = spawn('node', [join(BRIDGE_DIR, 'dist/cli.js'), 'pair', '--config', cfg, '--code-file', cf], { env: { PATH: process.env.PATH, HOME: process.env.HOME, NODE_EXTRA_CA_CERTS: st.ca } });
    let out = ''; c.stdout.on('data', d => out += d); c.on('close', code => resolve({ code, out: out.trim() }));
  });
}
export const stop = c => new Promise(r => { if (c.exitCode !== null) return r(); c.once('exit', r); c.kill('SIGTERM'); setTimeout(() => c.kill('SIGKILL'), 5000).unref(); });
export async function until(fn, what, ms = 90000, every = 500) {
  const end = Date.now() + ms; let last;
  while (Date.now() < end) { try { const v = await fn(); if (v) return v; } catch (e) { last = e; } await sleep(every); }
  throw new Error('timeout: ' + what + (last ? ' (' + last.message + ')' : ''));
}
export { st, api, as, login, expect, eq, rid, uuid, psql, sleep, log, result, save, HERE, REPO };

// --- host-reachable fixtures: container IPs are not routable from macOS, so publish on the LAN IP (reachable from host Chromium AND Worker containers).
import { spawnSync, execFileSync } from 'node:child_process';
import { writeState, readState } from './lib.mjs';
export function lanIP() {
  for (const i of ['en0', 'en1']) { const r = spawnSync('ipconfig', ['getifaddr', i], { encoding: 'utf8' }); if (r.status === 0 && r.stdout.trim()) return r.stdout.trim(); }
  throw new Error('no LAN IP');
}
export async function startShop(scenario, label) {
  const port = await freePort(); const name = `aa-qa-w2-shop-${label}-${st.id}`;
  execFileSync('docker', ['run', '-d', '--name', name, '--label', 'aa-qa=w1', '-p', `0.0.0.0:${port}:8080`, '-v', join(REPO, 'scripts/test') + ':/qa:ro', '-v', join(HERE, 'shop-relay.mjs') + ':/relay.mjs:ro', '--entrypoint', 'node', 'aa-qa-worker:w1', '/relay.mjs', scenario]);
  const s = readState(); s.containers.push(name); writeState(s); // so `stack.mjs down` removes it
  const origin = `http://${lanIP()}:${port}`;
  await until(async () => (await fetch(origin + '/')).ok, 'shop ' + label, 30000);
  return { origin, container: name, scenario };
}

/** Sockets of one process (lsof). */
export function sockets(pid) {
  const r = spawnSync('lsof', ['-a', '-p', String(pid), '-i', '-nP', '-F', 'n', '-F', 'ptn'], { encoding: 'utf8' });
  const out = []; let cur = {};
  for (const l of r.stdout.split('\n')) { if (l[0] === 'n') { out.push(l.slice(1)); } }
  return out;
}
export const listeners = pid => { const r = spawnSync('lsof', ['-a', '-p', String(pid), '-iTCP', '-sTCP:LISTEN', '-nP'], { encoding: 'utf8' }); return r.stdout.split('\n').slice(1).filter(Boolean); };
export function connections(pid) { const r = spawnSync('lsof', ['-a', '-p', String(pid), '-iTCP', '-sTCP:ESTABLISHED', '-nP'], { encoding: 'utf8' }); return r.stdout.split('\n').slice(1).filter(Boolean).map(l => l.split(/\s+/).slice(-2, -1)[0] || l); }

/** Restart the stack's Manager with browser seats enabled (WHIPPET_MANAGED_BROWSER=true) — same env as stack.mjs otherwise. */
import { spawnLogged, LOCAL } from './lib.mjs';
export async function restartManagerWithBrowserSeats() {
  const s = readState();
  try { process.kill(s.pids.manager, 'SIGTERM'); } catch {}
  await sleep(2500);
  const work = join(s.dir, 'work');
  const env = { PATH: process.env.PATH, HOME: process.env.HOME, SERVER_URL: s.serverOrigin, SERVER_CA_FILE: s.ca, MANAGER_TOKEN: s.secrets.manager, MANAGER_ID: 'aa-qa-w1-manager',
    WORKER_IMAGE: 'aa-qa-worker:w1', WORK_DIR: work, MAX_WORKERS: '2', WHIPPET_MANAGED_AUTHOR: 'true', WHIPPET_MANAGED_BROWSER: 'true',
    WHIPPET_TOOL_REGISTRY_PATH: join(REPO, 'contracts/tools/registry.json'),
    WHIPPET_AUTHOR_INTENT_BASE_URL: `https://127.0.0.1:${s.ports.fakeHttps}/intent/v1`, WHIPPET_AUTHOR_INTENT_MODEL: 'fake-intent', WHIPPET_AUTHOR_INTENT_API_KEY: s.secrets.intentKey, WHIPPET_AUTHOR_INTENT_CA_FILE: s.ca };
  const m = spawnLogged('manager2', join(LOCAL, 'bin/whippet-manager'), [], env);
  s.pids.manager = m.pid; writeState(s);
  m.unref(); // stack down owns cleanup, even after a --keep run.
  await until(async () => /manager connected/.test(readFileSync(join(LOCAL, 'logs/server.log'), 'utf8').split('\n').filter(l => l.includes('manager connected')).slice(-1)[0] || '') && Date.now() > 0, 'manager reconnect', 30000);
  await sleep(3000);
}

/** Every established TCP peer of the given pids, "pid -> local->remote". */
export function peersOf(pids) {
  const out = [];
  for (const pid of pids) { const r = spawnSync('lsof', ['-a', '-p', String(pid), '-iTCP', '-nP', '-F', 'n'], { encoding: 'utf8' }); for (const l of r.stdout.split('\n')) if (l.startsWith('n')) out.push({ pid, conn: l.slice(1) }); }
  return out;
}
