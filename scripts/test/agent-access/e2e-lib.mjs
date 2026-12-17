// Step recorder + API session helpers for the E2E driver.
import { readFileSync, writeFileSync, appendFileSync } from 'node:fs';
import { join } from 'node:path';
import { makeClient, readState, log, sleep, sh } from './lib.mjs';

export const st = readState();
export const api = makeClient({ base: st.serverOrigin, ca: readFileSync(st.ca), origin: st.serverOrigin, adminToken: st.secrets.admin });
export const fakeHttp = (path, opts) => fetch(`http://127.0.0.1:${st.ports.fakeHttp}${path}`, opts).then(r => r.json());

export const result = { startedAt: new Date().toISOString(), classification: {}, steps: [], ids: {}, facts: {} };
// kind: real = real component exercised; sim = simulated model/mocked part; fail = observed defect
export async function step(id, title, kind, fn) {
  const t0 = Date.now();
  const rec = { id, title, kind, ok: null, ms: 0, notes: [] };
  result.steps.push(rec);
  try {
    rec.data = await fn(rec) ?? undefined;
    rec.ok = true;
    log('PASS', id, title);
  } catch (e) {
    rec.ok = false; rec.error = String(e.message || e);
    log('FAIL', id, title, '->', rec.error.slice(0, 400));
    rec.ms = Date.now() - t0; save();
    throw e;
  }
  rec.ms = Date.now() - t0; save();
}
export const save = () => writeFileSync(join(st.dir, 'result.json'), JSON.stringify(result, null, 2));
export const expect = (cond, msg) => { if (!cond) throw new Error('expectation failed: ' + msg); };
export const eq = (a, b, msg) => { if (JSON.stringify(a) !== JSON.stringify(b)) throw new Error(`${msg}: expected ${JSON.stringify(b)} got ${JSON.stringify(a)}`); };

let uid = 0;
export const rid = p => `${p}-${Date.now().toString(36)}-${(++uid)}`;
export const uuid = () => crypto.randomUUID();

export async function login(user) {
  const r = await api.call('POST', '/api/dev-login', { body: { userId: user }, admin: true });
  expect(r.status === 200, `login ${user} ${r.status} ${r.text}`);
  return r.headers['set-cookie'][0].split(';')[0];
}
export const as = cookie => ({
  get: (p, o = {}) => api.call('GET', p, { cookie, ...o }),
  post: (p, body, o = {}) => api.call('POST', p, { cookie, body, ...o }),
  put: (p, body, o = {}) => api.call('PUT', p, { cookie, body, ...o }),
  patch: (p, body, o = {}) => api.call('PATCH', p, { cookie, body, ...o }),
});
export const psql = sql => sh('docker', ['exec', '-i', 'whippet-aa-testdb', 'psql', '-U', 'whippet', '-d', st.db, '-At', '-F', '|', '-c', sql]).stdout.trim();
export { sleep, log };

// Record every Worker container Manager creates: env keys, cmd, concurrency.
export function watchWorkers() {
  const seen = new Map(); let peak = 0; let stop = false;
  const loop = (async () => {
    while (!stop) {
      const ids = sh('docker', ['ps', '-q', '--filter', 'label=whippet.manager.id=aa-qa-w1-manager'], { allowFail: true }).stdout.split(/\s+/).filter(Boolean);
      peak = Math.max(peak, ids.length);
      for (const id of ids) {
        if (seen.has(id)) continue;
        const j = JSON.parse(sh('docker', ['inspect', id], { allowFail: true }).stdout || '[]')[0];
        if (!j) continue;
        seen.set(id, { id: id.slice(0, 12), name: j.Name, runId: j.Config.Labels['whippet.run.id'], attemptId: j.Config.Labels['whippet.attempt.id'], cmd: j.Config.Cmd, envKeys: (j.Config.Env || []).map(e => e.split('=')[0]), envText: (j.Config.Env || []).join('\n'), image: j.Config.Image });
      }
      await sleep(250);
    }
  })();
  return { seen, peak: () => peak, currentCount: () => sh('docker', ['ps', '-q', '--filter', 'label=whippet.manager.id=aa-qa-w1-manager'], { allowFail: true }).stdout.split(/\s+/).filter(Boolean).length, stop: async () => { stop = true; await loop; } };
}
