import type { BridgeAPI } from '../bridge-api.js';
import { loadChromium } from './chromium.js';
import { answerProbes } from './runner.js';

export { answerProbes, runProbe, parseChallenge, type ProbeOptions } from './runner.js';
export { probeDirectory, validRelativePath } from './directory.js';
export { probeSite } from './site.js';
export { loadChromium, launchBrowser, closeBrowser } from './chromium.js';
export type { ProbeChallenge, ProbeResult } from './types.js';

/** Wires the probe module to a daemon: roots come from the install-time config only. */
export function createProbeHandler(api: BridgeAPI, roots: Record<string, string>, workerDir: string, bridgeVersion: string) {
  const loaded = loadChromium(workerDir), done = new Set<string>();
  return (probes: unknown[], environmentHash: string, signal?: AbortSignal) =>
    answerProbes(probes, environmentHash, { roots, launcher: loaded?.launcher, playwright: loaded?.playwright ?? '', bridgeVersion },
      (id, body) => api.probeResult(id, body, signal), done).catch(() => 0); // a failed probe must never stop claiming
}
