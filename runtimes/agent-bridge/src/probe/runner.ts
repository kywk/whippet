import { closeBrowser, launchBrowser, type Launcher } from './chromium.js';
import { probeDirectory } from './directory.js';
import { probeSite, validSite } from './site.js';
import type { ProbeChallenge, ProbeResult, SiteFacts } from './types.js';

export interface ProbeOptions {
  roots: Readonly<Record<string, string>>;      // install-time rootId -> absolute path (the only registry)
  launcher: Launcher | undefined; playwright: string; bridgeVersion: string;
  isolatedBase?: string; now?: () => number;
}
export type ProbeSubmit = (probeId: string, body: ProbeResult) => Promise<void>;

export function parseChallenge(raw: unknown): ProbeChallenge | undefined {
  const c = raw as ProbeChallenge;
  if (!c || typeof c !== 'object' || typeof c.probeId !== 'string' || typeof c.challenge !== 'string' || typeof c.environmentHash !== 'string' || typeof c.expiresAt !== 'string' ||
    !Number.isSafeInteger(c.scopeRevision) || !c.directory || !['existing', 'isolated'].includes(c.directory.mode) || !['read', 'read_write'].includes(c.directory.access) || !Array.isArray(c.sites)) return undefined;
  return c;
}

/**
 * Runs one challenge against the real environment. Returns undefined (and answers nothing) when the
 * challenge is expired or the local environment hash no longer matches: the server voids those itself.
 */
export async function runProbe(c: ProbeChallenge, currentEnvironmentHash: string, o: ProbeOptions): Promise<ProbeResult | undefined> {
  const now = o.now ?? Date.now, started = now();
  if (Date.parse(c.expiresAt) <= started || c.environmentHash !== currentEnvironmentHash) return undefined;
  const directory = probeDirectory(c.directory, o.roots, o.isolatedBase);
  const { browser, facts } = await launchBrowser(o.launcher);
  const sites: SiteFacts[] = [];
  try {
    for (const s of c.sites) {
      if (!browser) { sites.push({ origin: s.origin, finalOrigin: '', status: 0, markerChecked: !!s.marker, markerFound: false, redirectedOut: false, reason: 'browser_unavailable' }); continue; }
      if (!validSite(s)) { sites.push({ origin: s.origin, finalOrigin: '', status: 0, markerChecked: !!s.marker, markerFound: false, redirectedOut: false, reason: 'invalid_site' }); continue; }
      try { sites.push(await probeSite(browser, s)); }
      catch { sites.push({ origin: s.origin, finalOrigin: '', status: 0, markerChecked: !!s.marker, markerFound: false, redirectedOut: false, reason: 'site_probe_failed' }); }
    }
  } finally { await closeBrowser(browser, facts); }
  return { challenge: c.challenge, environmentHash: c.environmentHash, scopeRevision: c.scopeRevision, durationMs: Math.max(0, now() - started),
    browser: facts, versions: { bridge: o.bridgeVersion, playwright: o.playwright, node: process.version }, directory, sites };
}

/** Handles the probes[] of one check-in: each valid challenge is run once and its result sent once. */
export async function answerProbes(raw: unknown, currentEnvironmentHash: string, o: ProbeOptions, submit: ProbeSubmit, done = new Set<string>()): Promise<number> {
  if (!Array.isArray(raw)) return 0;
  let n = 0;
  for (const item of raw.slice(0, 4)) {
    const c = parseChallenge(item);
    if (!c || done.has(c.probeId)) continue;
    done.add(c.probeId);
    const result = await runProbe(c, currentEnvironmentHash, o);
    if (!result) continue;
    try { await submit(c.probeId, result); n++; } catch { /* the server expires unanswered challenges; the next one is issued by the administrator */ }
  }
  if (done.size > 256) done.clear();
  return n;
}
