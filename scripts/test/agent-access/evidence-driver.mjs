// Test driver for the formal-validation collector (AA-11). It runs the real Bridge daemon (real HTTP client,
// real Chromium collector) against a base URL given on stdin. Nothing secret appears in argv.
//   action "environment": print this Bridge's environment hash (the server must be seeded with it first)
//   action "run":         one tick: check-in, claim, collect evidence, upload, submit
import { mkdirSync, mkdtempSync } from 'node:fs';
import { join } from 'node:path';
import { tmpdir } from 'node:os';
import { BridgeAPI } from '../../../runtimes/agent-bridge/dist/bridge-api.js';
import { BridgeDaemon } from '../../../runtimes/agent-bridge/dist/daemon.js';
import { detectEnvironment } from '../../../runtimes/agent-bridge/dist/environment.js';
import { createEvidenceCollector } from '../../../runtimes/agent-bridge/dist/evidence/index.js';
import { SeatPool, createExecutorOptions } from '../../../runtimes/agent-bridge/dist/executor/index.js';
import { BridgeJournal } from '../../../runtimes/agent-bridge/dist/journal.js';
import { workerDir } from '../../../runtimes/agent-bridge/dist/resident.js';

const chunks = [];
for await (const c of process.stdin) chunks.push(c);
const input = JSON.parse(Buffer.concat(chunks).toString('utf8'));
const out = r => process.stdout.write(JSON.stringify(r) + '\n');
const dir = mkdtempSync(join(tmpdir(), 'evidence-driver-'));
const journal = new BridgeJournal(join(dir, 'journal.json'));
journal.open();
try {
  const api = new BridgeAPI({ baseURL: input.baseURL }, input.credential);
  const env = detectEnvironment(workerDir());
  let daemon;
  const executor = createExecutorOptions({ qa: input.rootDir }, workerDir(), () => daemon.checkInBody([]).environmentHash, new SeatPool(1));
  daemon = new BridgeDaemon({ api, journal, routes: {}, hosts: [], instanceId: input.instanceId, version: '0.2.0', env, heartbeatMs: 200,
    evidence: createEvidenceCollector({ executor, workerDir: workerDir(), playwrightVersion: () => env.playwright ?? '' }) });
  if (input.action === 'environment') out({ environmentHash: daemon.checkInBody([]).environmentHash, browsers: env.browsers.map(b => b.name), playwright: env.playwright });
  else out({ result: await daemon.tick(), seatsBusy: executor.seats.busy });
} catch (e) {
  out({ error: e?.code ?? 'driver_failed', message: String(e?.message ?? e).slice(0, 200) });
} finally { journal.close(); }
