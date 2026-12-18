import type { BrowserLike } from './chromium.js';
import type { ProbeSite, SiteFacts } from './types.js';

const NAV_TIMEOUT_MS = 15000;
export function validSite(s: ProbeSite): boolean {
  try {
    const u = new URL(s.origin);
    return (u.protocol === 'https:' || u.protocol === 'http:') && u.origin === s.origin && s.path.startsWith('/') && !s.path.startsWith('//') && !/[\\\s]/.test(s.path) && (s.marker ?? '').length <= 128;
  } catch { return false; }
}

/**
 * Opens one approved page in a fresh, storage-less context. Only same-origin
 * requests are allowed; a main-frame navigation (including a redirect) to
 * another origin is aborted and reported as redirectedOut, never followed.
 * Only booleans about the page leave this function, not its text.
 */
export async function probeSite(browser: BrowserLike, s: ProbeSite): Promise<SiteFacts> {
  const facts: SiteFacts = { origin: s.origin, finalOrigin: '', status: 0, markerChecked: !!s.marker, markerFound: false, redirectedOut: false };
  if (!validSite(s)) return { ...facts, reason: 'invalid_site', redirectedOut: false };
  const context = await browser.newContext({ acceptDownloads: false, serviceWorkers: 'block', permissions: [] });
  try {
    let escapedTo: string | undefined;
    await context.route('**/*', async (route: any) => {
      const req = route.request();
      const origin = new URL(req.url()).origin;
      if (origin === s.origin) return route.continue();
      if (req.isNavigationRequest() && req.frame() === page.mainFrame()) escapedTo = origin;
      return route.abort('blockedbyclient');
    });
    const page = await context.newPage();
    try {
      const response = await page.goto(s.origin + s.path, { waitUntil: 'domcontentloaded', timeout: NAV_TIMEOUT_MS });
      facts.status = response?.status() ?? 0;
    } catch { if (!escapedTo) facts.reason = 'navigation_failed'; }
    if (escapedTo) { facts.finalOrigin = escapedTo; facts.redirectedOut = true; facts.reason = 'redirected_out_of_origin'; return facts; }
    let final = '';
    try { final = new URL(page.url()).origin; } catch { /* about:blank */ }
    facts.finalOrigin = final;
    if (final !== s.origin) { facts.redirectedOut = true; facts.reason ??= 'redirected_out_of_origin'; return facts; }
    if (s.marker && facts.status >= 200 && facts.status < 300) {
      const found = await page.evaluate((m: string) => (document.title + '\n' + (document.body?.innerText ?? '')).includes(m), s.marker).catch(() => false);
      facts.markerFound = found === true;
    }
    return facts;
  } finally { await context.close().catch(() => undefined); }
}
