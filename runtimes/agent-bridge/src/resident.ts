import { randomUUID } from 'node:crypto';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { BridgeAPI, bridgeBase } from './bridge-api.js';
import { CredentialStore } from './credentials.js';
import { BridgeDaemon } from './daemon.js';
import { bridgeEnvironmentHash, detectEnvironment } from './environment.js';
import { A2AHost, type A2AHostConfig } from './host-a2a.js';
import { CliHost, type CliHostConfig } from './host-cli.js';
import type { HostAdapter } from './host-types.js';
import { BridgeJournal } from './journal.js';
import { BridgeError, object, strictJSON } from './safety.js';
import { isMainSkill, type SkillRoutes } from './skills.js';
import { readPrivate } from './state.js';
import { createProbeHandler } from './probe/index.js';
import { createExecutorOptions, withLocalExecution } from './executor/index.js';
import { createEvidenceCollector } from './evidence/index.js';
import { createLoginComponents } from './login/index.js';

export const BRIDGE_VERSION = '0.2.0';
export interface ResidentConfig {
  baseURL: string; credentialFile: string; journalFile: string;
  routes: SkillRoutes; cli?: CliHostConfig[]; a2a?: A2AHostConfig[];
  /** Install-time registry for execution probes: rootId -> absolute directory. Never sent to the server. */
  probeRoots?: Record<string, string>;
  /** Credential rotation period; default 24h. */
  rotateSeconds?: number;
  /** Installation declares the model host cannot reach this process (required for agent_tool login). */
  hostIsolated?: boolean;
}
/** The config file is an install-time artifact (0600, owner-only): it is the only place hosts are approved. */
export function loadConfig(path: string): ResidentConfig {
  const c = object(strictJSON(readPrivate(path, 256 * 1024)));
  const allowed = ['baseURL', 'credentialFile', 'journalFile', 'routes', 'cli', 'a2a', 'probeRoots', 'rotateSeconds', 'hostIsolated'];
  if (Object.keys(c).some(k => !allowed.includes(k)) || typeof c.credentialFile !== 'string' || typeof c.journalFile !== 'string') throw new BridgeError('invalid_input');
  bridgeBase(c.baseURL);
  const routes = object(c.routes);
  for (const [skill, r] of Object.entries<any>(routes)) if (!isMainSkill(skill) || !['cli', 'a2a', 'mcp'].includes(r?.host) || typeof r.target !== 'string') throw new BridgeError('invalid_input');
  return c as unknown as ResidentConfig;
}
export function buildHosts(config: ResidentConfig): HostAdapter[] {
  const hosts: HostAdapter[] = [...(config.cli ?? []).map(c => new CliHost(c)), ...(config.a2a ?? []).map(c => new A2AHost(c))];
  for (const r of Object.values(config.routes)) if (r!.host !== 'mcp' && !hosts.some(h => h.kind === r!.host && h.id === r!.target)) throw new BridgeError('invalid_input');
  return hosts;
}
export async function pair(config: Pick<ResidentConfig, 'baseURL' | 'credentialFile'> & { routes?: ResidentConfig['routes'] }, codeFile: string, fetcher?: typeof fetch, env = detectEnvironment(workerDir())) {
  const code = readPrivate(codeFile, 4096).trim();
  const store = new CredentialStore(config.credentialFile);
  if (store.read()) throw new BridgeError('pairing_failed'); // never overwrite a live identity; revoke and remove it first
  const api = new BridgeAPI({ baseURL: config.baseURL, fetcher });
  const routes = config.routes ?? {};
  const installId = `inst-${randomUUID()}`;
  const r = await api.pair({ code, installationId: installId, version: BRIDGE_VERSION, environmentHash: bridgeEnvironmentHash(BRIDGE_VERSION, env, Object.values(routes).map(r => `${r!.host}:${r!.target}`)),
    capabilities: { skills: Object.keys(routes), playwright: env.playwright, browsers: [...new Set(env.browsers.map(b => b.name))] }, capacity: 1 });
  store.write({ schemaVersion: 1, baseURL: api.base, instanceId: r.instanceId, installId, credential: r.credential, generation: r.generation, rotatedAt: new Date().toISOString() });
  return r.instanceId;
}
export function workerDir() { return join(dirname(fileURLToPath(import.meta.url)), '../../worker'); }
export async function startResident(config: ResidentConfig, signal: AbortSignal, fetcher?: typeof fetch) {
  const store = new CredentialStore(config.credentialFile), stored = store.read();
  if (!stored || stored.baseURL !== bridgeBase(config.baseURL)) throw new BridgeError('credential_unavailable');
  const journal = new BridgeJournal(config.journalFile); journal.open();
  try {
    const api = new BridgeAPI({ baseURL: config.baseURL, fetcher }, stored.credential);
    const login = createLoginComponents({ baseURL: api.base, credential: () => api.currentCredential(), workerDir: workerDir(), stateDir: dirname(config.journalFile), hostIsolated: config.hostIsolated === true });
    const executor = createExecutorOptions(config.probeRoots ?? {}, workerDir(), () => daemon.checkInBody([]).environmentHash);
    const daemon: BridgeDaemon = new BridgeDaemon({ api, login, probe: createProbeHandler(api, config.probeRoots ?? {}, workerDir(), BRIDGE_VERSION), journal, evidence: createEvidenceCollector({ executor, workerDir: workerDir(), playwrightVersion: () => detectEnvironment(workerDir()).playwright ?? '' }), routes: config.routes, hosts: buildHosts(config).map(h => withLocalExecution(h, executor)),
      instanceId: stored.instanceId, version: BRIDGE_VERSION, env: detectEnvironment(workerDir()), store, stored, secrets: [stored.credential], log: e => process.stdout.write(JSON.stringify({ t: new Date().toISOString(), ...e }) + '\n'), rotateMs: (Number.isSafeInteger(config.rotateSeconds) && config.rotateSeconds! >= 5 ? config.rotateSeconds! : 24 * 3600) * 1000 });
    try { await daemon.run(signal); } finally { await login.closeAll().catch(() => undefined); }
  } finally { journal.close(); }
}
