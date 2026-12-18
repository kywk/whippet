import { createHash } from 'node:crypto';
import { readdirSync, readFileSync } from 'node:fs';
import { homedir } from 'node:os';
import { join } from 'node:path';
import { canonical } from './safety.js';

export interface EnvironmentInfo { playwright: string | null; browsers: { name: string; build: string }[] }
/** Best-effort local probe. Missing pieces are reported as null/empty, never guessed. */
export function detectEnvironment(workerDir: string): EnvironmentInfo {
  let playwright: string | null = null;
  try { playwright = JSON.parse(readFileSync(join(workerDir, 'node_modules/playwright-core/package.json'), 'utf8')).version ?? null; } catch { /* not installed */ }
  const root = process.env.PLAYWRIGHT_BROWSERS_PATH ?? (process.platform === 'darwin' ? join(homedir(), 'Library/Caches/ms-playwright') : join(homedir(), '.cache/ms-playwright'));
  const browsers: EnvironmentInfo['browsers'] = [];
  try { for (const d of readdirSync(root)) { const m = /^(chromium|firefox|webkit)-(\d+)$/.exec(d); if (m) browsers.push({ name: m[1]!, build: m[2]! }); } } catch { /* none */ }
  return { playwright, browsers };
}
export function environmentHash(input: unknown): string {
  return 'sha256:' + createHash('sha256').update(canonical(input)).digest('hex');
}

/** The one definition used at pair AND at every check-in, so the server never sees a hash flip between them. */
export function bridgeEnvironmentHash(version: string, env: EnvironmentInfo, hosts: string[]): string {
  return environmentHash({ v: version, node: process.version, platform: process.platform, arch: process.arch, pw: env.playwright, br: env.browsers, hosts });
}
