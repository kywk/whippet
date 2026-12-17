import { createRequire } from 'node:module';
import { join } from 'node:path';
import type { BrowserFacts } from './types.js';

/** Minimal Playwright surface used by the probe, so tests can inject a stand-in for failure paths only. */
export interface BrowserLike {
  version(): string;
  newContext(options?: Record<string, unknown>): Promise<any>;
  close(): Promise<void>;
}
export interface Launcher { launch(options: Record<string, unknown>): Promise<BrowserLike> }

export function loadChromium(workerDir: string): { launcher: Launcher; playwright: string } | undefined {
  try {
    const req = createRequire(join(workerDir, 'package.json'));
    const lib = req('playwright-core');
    return { launcher: lib.chromium as Launcher, playwright: req('playwright-core/package.json').version as string };
  } catch { return undefined; }
}

/** Launch and later close a real Chromium. Raw error text can hold local paths, so only fixed codes leave the host. */
export async function launchBrowser(launcher: Launcher | undefined): Promise<{ browser?: BrowserLike; facts: BrowserFacts }> {
  const facts: BrowserFacts = { name: 'chromium', version: '', launched: false, closed: false };
  if (!launcher) return { facts: { ...facts, reason: 'playwright_missing' } };
  try {
    const browser = await launcher.launch({ headless: true, timeout: 20000 });
    facts.version = browser.version(); facts.launched = true;
    return { browser, facts };
  } catch (error) {
    facts.reason = /Executable doesn't exist|browserType\.launch.*install/i.test(String((error as Error)?.message)) ? 'chromium_not_installed' : 'chromium_launch_failed';
    return { facts };
  }
}
export async function closeBrowser(browser: BrowserLike | undefined, facts: BrowserFacts) {
  if (!browser) return;
  try { await browser.close(); facts.closed = true; } catch { facts.closed = false; }
}
