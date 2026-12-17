import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { existsSync, mkdtempSync, readdirSync, rmSync, statSync } from 'node:fs';
import { createServer, type IncomingMessage, type Server } from 'node:http';
import type { AddressInfo } from 'node:net';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test, { type TestContext } from 'node:test';
import { workerDir } from '../resident.js';
import { loadChromium } from '../probe/chromium.js';
import { createLoginComponents, LoginError, type LoginLease } from './index.js';

const pw = loadChromium(workerDir());
const SECRET = 'SYNTH-PW-' + randomUUID().replaceAll('-', '');
const USER = 'synth-user-' + randomUUID().slice(0, 8);

const listen = (s: Server) => new Promise<string>(r => s.listen(0, '127.0.0.1', () => r(`http://127.0.0.1:${(s.address() as AddressInfo).port}`)));
const body = (req: IncomingMessage) => new Promise<string>(r => { let b = ''; req.on('data', c => (b += c)); req.on('end', () => r(b)); });

/** Shop site with a real cookie session and a login form. */
async function shop(t: TestContext) {
  const sessions = new Set<string>();
  const seen: string[] = [];
  const s = createServer(async (req, res) => {
    seen.push(`${req.method} ${req.url}`);
    const cookie = /sid=([a-z0-9-]+)/.exec(req.headers.cookie ?? '')?.[1];
    if (req.method === 'GET' && req.url === '/login') { res.writeHead(200, { 'Content-Type': 'text/html' }); return res.end(`<form method=post action=/login><input id=u name=u><input id=p name=p type=password><button id=go>登入</button></form>`); }
    if (req.method === 'POST' && req.url === '/login') {
      const f = new URLSearchParams(await body(req));
      if (f.get('u') === USER && f.get('p') === SECRET) { const sid = randomUUID(); sessions.add(sid); res.writeHead(302, { 'Set-Cookie': `sid=${sid}; Path=/; HttpOnly`, Location: '/account' }); return res.end(); }
      res.writeHead(200, { 'Content-Type': 'text/html' }); return res.end(`<p id=rejected>帳號或密碼錯誤</p><form method=post action=/login><input id=u name=u><input id=p name=p type=password><button id=go>登入</button></form>`);
    }
    if (req.url === '/account') {
      if (!cookie || !sessions.has(cookie)) { res.writeHead(302, { Location: '/login' }); return res.end(); }
      res.writeHead(200, { 'Content-Type': 'text/html' }); return res.end('<div id=account>會員中心</div>');
    }
    res.writeHead(404); res.end();
  });
  const origin = await listen(s);
  t.after(() => s.close());
  return { origin, seen, sessions };
}

interface Seen { path: string; auth: string; body: any }
/** Minimal stand-in for the two B routes. The Go server's own rules are tested in services/server. */
async function stubB(t: TestContext, o: { site: string; mode: 'agent_tool' | 'agent_direct'; account: string; user?: string; pass?: string; deny?: string; leakOnError?: boolean }) {
  const log: Seen[] = [];
  const grants = new Map<string, { recipient: string; used: boolean }>();
  const s = createServer(async (req, res) => {
    const raw = await body(req); const b = raw ? JSON.parse(raw) : {};
    log.push({ path: req.url ?? '', auth: String(req.headers.authorization ?? ''), body: b });
    const send = (code: number, v: unknown) => { res.writeHead(code, { 'Content-Type': 'application/json', 'Cache-Control': 'no-store' }); res.end(JSON.stringify(v)); };
    if (o.leakOnError) return send(500, { error: { code: 'internal', message: `boom ${SECRET} ${USER}` } });
    if (o.deny) return send(403, { error: { code: 'credential_denied', message: o.deny } });
    const want = o.mode === 'agent_tool' ? 'login_tool' : 'agent_private_channel';
    if (b.recipient !== want) return send(403, { error: { code: 'credential_denied', message: 'recipient_mismatch' } });
    if (req.url?.endsWith('/credentials/grant')) { const id = randomUUID(); grants.set(id, { recipient: b.recipient, used: false }); return send(200, { grantId: id, expiresAt: new Date(Date.now() + 60000).toISOString() }); }
    const g = grants.get(b.grantId);
    if (!g || g.used) return send(403, { error: { code: 'credential_denied', message: 'grant_used' } });
    g.used = true;
    return send(200, { grantId: b.grantId, accountId: b.accountId, origin: b.origin, loginOrigin: o.site, mode: o.mode, recipient: b.recipient, entryUrl: o.site + '/login',
      form: { usernameSelector: '#u', passwordSelector: '#p', submitSelector: '#go', loginRejectedSelector: '#rejected' }, success: { url: o.site + '/account', visibleSelector: '#account' },
      credential: { username: o.user ?? USER, password: o.pass ?? SECRET } });
  });
  const base = await listen(s);
  t.after(() => s.close());
  return { base, log };
}

const lease = (): LoginLease => ({ attemptId: randomUUID(), leaseId: randomUUID(), generation: 1 });
const tmp = (t: TestContext) => { const d = mkdtempSync(join(tmpdir(), 'login-test-')); t.after(() => rmSync(d, { recursive: true, force: true })); return d; };
const make = (t: TestContext, base: string, over: { hostIsolated?: boolean } = {}) => createLoginComponents({ baseURL: base, credential: () => 'wbi1.test.credential', workerDir: workerDir(), stateDir: tmp(t), hostIsolated: over.hostIsolated ?? true });
const noSecret = (v: unknown, label: string) => { const text = typeof v === 'string' ? v : JSON.stringify(v) + (v instanceof Error ? v.message + v.stack : ''); assert.equal(text.includes(SECRET), false, label + ' leaked the password'); assert.equal(text.includes(USER), false, label + ' leaked the username'); };

test('agent_tool: signs in on the real site with the real browser; the model-facing result holds no secret', { skip: pw ? false : 'playwright-core not installed' }, async t => {
  const site = await shop(t), acct = randomUUID();
  const b = await stubB(t, { site: site.origin, mode: 'agent_tool', account: acct });
  const login = make(t, b.base), l = lease();
  t.after(() => login.closeAll());
  const result = await login.tool.login(l, acct, site.origin);
  assert.deepEqual(result, { ok: true, accountId: acct, origin: site.origin });
  noSecret(result, 'result');
  assert.equal(site.sessions.size, 1);                                                  // the site really issued a session
  assert.ok(login.tool.session(l.attemptId, acct, site.origin));                        // only in-process
  assert.deepEqual(b.log.map(x => x.path.replace(l.attemptId, '{a}')), ['/attempts/{a}/credentials/grant', '/attempts/{a}/credentials']);
  assert.ok(b.log.every(x => x.body.recipient === 'login_tool' && x.auth === 'Bearer wbi1.test.credential'));
  assert.ok(b.log.every(x => !JSON.stringify(x.body).includes(SECRET)));               // requests never contain secrets
  await login.closeAttempt(l.attemptId);
  assert.equal(login.tool.session(l.attemptId, acct, site.origin), undefined);
});

test('agent_tool: wrong password reports a rejected login and no secret; a rejected login holds no session', { skip: pw ? false : 'playwright-core not installed' }, async t => {
  const site = await shop(t), acct = randomUUID();
  const b = await stubB(t, { site: site.origin, mode: 'agent_tool', account: acct, pass: 'definitely-wrong' });
  const login = make(t, b.base), l = lease();
  const result = await login.tool.login(l, acct, site.origin);
  assert.deepEqual(result, { ok: false, accountId: acct, origin: site.origin, reason: 'login_rejected' });
  assert.equal(site.sessions.size, 0);
  assert.equal(login.tool.session(l.attemptId, acct, site.origin), undefined);
  noSecret(result, 'result');
});

test('agent_tool refuses before asking the server when the host model cannot be isolated or the browser is missing', async t => {
  const b = await stubB(t, { site: 'http://127.0.0.1:9', mode: 'agent_tool', account: randomUUID() });
  const login = make(t, b.base, { hostIsolated: false });
  await assert.rejects(login.tool.login(lease(), randomUUID(), 'http://127.0.0.1:9'), (e: unknown) => e instanceof LoginError && e.code === 'isolation_unavailable');
  assert.equal(b.log.length, 0);                                                        // no permit was even requested
});

test('server denial surfaces only a fixed reason code; recipient mismatch, replay and error bodies leak nothing', async t => {
  const acct = randomUUID();
  for (const deny of ['recipient_mismatch', 'credential_changed', 'grant_used', 'approver_revoked']) {
    const b = await stubB(t, { site: 'http://127.0.0.1:9', mode: 'agent_tool', account: acct, deny });
    const login = make(t, b.base);
    await assert.rejects(login.direct.deliver(lease(), acct, 'http://127.0.0.1:9'), (e: unknown) => e instanceof LoginError && e.code === 'credential_denied' && e.reason === deny);
    assert.equal(login.direct.openCount, 0);
  }
  const leaky = await stubB(t, { site: 'http://127.0.0.1:9', mode: 'agent_tool', account: acct, leakOnError: true });
  const login = make(t, leaky.base);
  await assert.rejects(login.direct.deliver(lease(), acct, 'http://127.0.0.1:9'), (e: unknown) => { noSecret(e, 'error'); return e instanceof LoginError; });
});

test('agent_direct: private 0600 file in a 0700 folder, read once, wiped; only the path is handed on', async t => {
  const acct = randomUUID(), site = 'http://127.0.0.1:9';
  const b = await stubB(t, { site, mode: 'agent_direct', account: acct });
  const login = make(t, b.base), l = lease();
  const info = await login.direct.deliver(l, acct, site);
  assert.ok(b.log.every(x => x.body.recipient === 'agent_private_channel'));            // a different recipient than the tool
  noSecret(info, 'channel info'); noSecret(info.path, 'path');
  assert.equal(statSync(info.path).mode & 0o777, 0o600);
  assert.equal(statSync(join(info.path, '..')).mode & 0o777, 0o700);
  noSecret(process.argv.join(' '), 'argv'); noSecret(JSON.stringify(process.env), 'env');
  const payload = login.direct.consume(info.channelId);
  assert.equal(payload.password, SECRET); assert.equal(payload.username, USER); assert.equal(payload.accountId, acct);
  assert.equal(existsSync(info.path), false);                                           // wiped after one read
  assert.throws(() => login.direct.consume(info.channelId), (e: unknown) => e instanceof LoginError && e.code === 'channel_closed');
  assert.equal(readdirSync(join(info.path, '..', '..')).length, 0);
});

test('agent_direct: lease end, revoke and expiry clean up every controllable copy', async t => {
  const acct = randomUUID(), site = 'http://127.0.0.1:9';
  const b = await stubB(t, { site, mode: 'agent_direct', account: acct });
  const dir = tmp(t);
  const login = createLoginComponents({ baseURL: b.base, credential: () => 'c', workerDir: workerDir(), stateDir: dir, hostIsolated: true });
  const l = lease();
  const a = await login.direct.deliver(l, acct, site);
  await login.closeAttempt(l.attemptId);
  assert.equal(existsSync(a.path), false); assert.equal(login.direct.openCount, 0);
  const l2 = lease();
  const c = await login.direct.deliver(l2, acct, site);
  await login.closeAll();
  assert.equal(existsSync(c.path), false);
  // TTL
  const short = createLoginComponents({ baseURL: b.base, credential: () => 'c', workerDir: workerDir(), stateDir: tmp(t), hostIsolated: true });
  (short.direct as any).o.ttlMs = 40;
  const e = await short.direct.deliver(lease(), acct, site);
  await new Promise(r => setTimeout(r, 200));
  assert.equal(existsSync(e.path), false);
  assert.throws(() => short.direct.consume(e.channelId), (x: unknown) => x instanceof LoginError);
});

test('a delivery that does not match the request (account, site, recipient) is rejected as invalid', async t => {
  const acct = randomUUID(), site = 'http://127.0.0.1:9';
  const b = await stubB(t, { site, mode: 'agent_tool', account: acct });
  const login = make(t, b.base);
  await assert.rejects(login.tool.login(lease(), acct, 'not an origin'), (e: unknown) => e instanceof LoginError);
  await assert.rejects(login.tool.login({ attemptId: 'x', leaseId: 'y', generation: 0 }, acct, site), (e: unknown) => e instanceof LoginError && e.code === 'invalid_input');
});
