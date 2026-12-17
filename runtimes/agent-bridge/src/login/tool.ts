import { launchBrowser, closeBrowser, type BrowserLike, type Launcher } from '../probe/chromium.js';
import { CredentialClient } from './client.js';
import { LoginError, type Delivery, type LoginLease, type LoginResult } from './types.js';

export interface LoginToolOptions {
  client: CredentialClient;
  /** Playwright's chromium launcher from loadChromium(); undefined when not installed. */
  launcher: Launcher | undefined;
  /**
   * Declared by the installation: the model host cannot reach this process's
   * memory, browser contexts or files. When false, agent_tool refuses before it
   * asks the server for anything (contract §2 item 4).
   */
  hostIsolated: boolean;
  navTimeoutMs?: number;
}

/** A logged-in browser context kept for in-process use by the Bridge's own tools. Not reachable by the model. */
export interface LoginSession { readonly accountId: string; readonly origin: string; readonly context: any }

interface Held { attemptId: string; key: string; browser: BrowserLike; context: any; facts: Parameters<typeof closeBrowser>[1] }

const validOrigin = (v: string) => { try { return new URL(v).origin === v; } catch { return false; } };

/**
 * The registered login tool: the only place agent_tool credentials are used. It
 * receives the secret inside this process, types it into the approved form in a
 * storage-less browser context confined to the approved origins, and returns a
 * result. The result, every error and every log line is built from fixed codes,
 * so the secret never reaches the model-facing channel.
 */
export class LoginTool {
  private readonly held = new Map<string, Held>();
  constructor(private readonly o: LoginToolOptions) {}

  async login(lease: LoginLease, accountId: string, origin: string, signal?: AbortSignal): Promise<LoginResult> {
    if (!this.o.hostIsolated) throw new LoginError('isolation_unavailable');
    if (!this.o.launcher) throw new LoginError('browser_unavailable');
    const grant = await this.o.client.grant(lease, accountId, origin, 'login_tool', signal);
    let delivery: Delivery | undefined = await this.o.client.redeem(lease, accountId, origin, 'login_tool', grant.grantId, signal);
    try {
      return await this.perform(lease, delivery, signal);
    } finally {
      // Drop the only references this process kept to the secret fields.
      delivery.credential.username = ''; delivery.credential.password = ''; delivery = undefined;
    }
  }

  private async perform(lease: LoginLease, d: Delivery, signal?: AbortSignal): Promise<LoginResult> {
    const allowed = new Set([d.origin, d.loginOrigin]);
    let entry: URL, landing: URL;
    try { entry = new URL(d.entryUrl); landing = new URL(d.success.url); } catch { throw new LoginError('invalid_response'); }
    if (![...allowed].every(validOrigin) || entry.origin !== d.loginOrigin || !allowed.has(landing.origin)) throw new LoginError('origin_blocked');
    const result = (ok: boolean, reason?: string): LoginResult => ({ ok, accountId: d.accountId, origin: d.origin, ...(reason ? { reason } : {}) });
    const { browser, facts } = await launchBrowser(this.o.launcher);
    if (!browser) throw new LoginError('browser_unavailable');
    let keep = false;
    const timeout = this.o.navTimeoutMs ?? 15000;
    try {
      const context = await browser.newContext({ acceptDownloads: false, serviceWorkers: 'block', permissions: [] });
      let blocked = false;
      await context.route('**/*', async (route: any) => {
        let origin = '';
        try { origin = new URL(route.request().url()).origin; } catch { /* abort below */ }
        if (allowed.has(origin)) return route.continue();
        blocked = true;
        return route.abort('blockedbyclient');
      });
      const page = await context.newPage();
      try {
        if (signal?.aborted) throw new LoginError('login_failed');
        await page.goto(d.entryUrl, { waitUntil: 'domcontentloaded', timeout });
        await page.fill(d.form.usernameSelector, d.credential.username, { timeout });
        await page.fill(d.form.passwordSelector, d.credential.password, { timeout });
        await Promise.all([page.waitForLoadState('domcontentloaded', { timeout }).catch(() => undefined), page.click(d.form.submitSelector, { timeout })]);
        await page.waitForLoadState('networkidle', { timeout }).catch(() => undefined);
        if (d.form.mfaSelector && await page.locator(d.form.mfaSelector).first().isVisible().catch(() => false)) return result(false, 'mfa_required');
        if (d.form.loginRejectedSelector && await page.locator(d.form.loginRejectedSelector).first().isVisible().catch(() => false)) return result(false, 'login_rejected');
        // The protected page must show what only a signed-in user sees.
        await page.goto(d.success.url, { waitUntil: 'domcontentloaded', timeout });
        const seen = await page.locator(d.success.visibleSelector).first().waitFor({ state: 'visible', timeout }).then(() => true, () => false);
        if (!seen) return result(false, blocked ? 'origin_blocked' : 'success_not_seen');
        if (!allowed.has(new URL(page.url()).origin)) return result(false, 'origin_blocked');
      } catch (e) {
        if (e instanceof LoginError) throw e;
        return result(false, blocked ? 'origin_blocked' : 'login_failed');
      } finally {
        await page.close().catch(() => undefined);
      }
      const ok = result(true);
      const key = `${lease.attemptId}|${d.accountId}|${d.origin}`;
      this.held.get(key) && await this.drop(key);
      this.held.set(key, { attemptId: lease.attemptId, key, browser, context, facts });
      keep = true;
      assertNoSecret(ok, d);
      return ok;
    } finally {
      if (!keep) await closeBrowser(browser, facts);
    }
  }

  /** In-process access for the Bridge's own browser tools. The model has no handle to this. */
  session(attemptId: string, accountId: string, origin: string): LoginSession | undefined {
    const h = this.held.get(`${attemptId}|${accountId}|${origin}`);
    return h && { accountId, origin, context: h.context };
  }

  private async drop(key: string) {
    const h = this.held.get(key); this.held.delete(key);
    if (h) { await h.context.close().catch(() => undefined); await closeBrowser(h.browser, h.facts); }
  }

  /** Lease ended or revoked: close every login of the attempt. */
  async closeAttempt(attemptId: string): Promise<void> {
    for (const [key, h] of [...this.held]) if (h.attemptId === attemptId) await this.drop(key);
  }
  async closeAll(): Promise<void> { for (const key of [...this.held.keys()]) await this.drop(key); }
}

function assertNoSecret(result: LoginResult, d: Delivery) {
  const text = JSON.stringify(result);
  for (const s of [d.credential.username, d.credential.password]) if (s && text.includes(s)) throw new LoginError('login_failed');
}
