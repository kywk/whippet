import { BridgeError } from '../safety.js';
import { closeBrowser, launchBrowser, type BrowserLike, type Launcher } from '../probe/chromium.js';
import type { BrowserFacts } from '../probe/types.js';
import { fingerprint, isAssertion } from './plan.js';
import { ExecutorError, type AssertionResult, type BatchReport, type ExecutionScope, type Plan, type Step, type StepResult } from './types.js';

const STEP_TIMEOUT_MS = 10_000;
const sleep = (ms: number, signal?: AbortSignal) => new Promise<void>(r => { const t = setTimeout(r, ms); signal?.addEventListener('abort', () => { clearTimeout(t); r(); }, { once: true }); });

/**
 * One real Chromium for one attempt. Every step of a plan runs here, in this process, back to back:
 * nothing is sent to the platform between steps. All requests outside the approved origins are aborted,
 * and a main-frame navigation out of scope stops the plan.
 */
export class LocalBrowserSession {
  private browser?: BrowserLike; private context?: any; private page?: any;
  readonly facts: BrowserFacts = { name: 'chromium', version: '', launched: false, closed: false };
  blocked = 0; escaped = false;
  actions = 0; batches = 0; assertions: AssertionResult[] = [];
  private closing?: Promise<void>;
  private get closed() { return !!this.closing; }
  constructor(private readonly launcher: Launcher | undefined, private readonly scope: ExecutionScope, private readonly signal: AbortSignal) {
    signal.addEventListener('abort', () => { void this.close(); }, { once: true });
  }
  private async start() {
    if (this.page) return;
    const { browser, facts } = await launchBrowser(this.launcher);
    Object.assign(this.facts, facts);
    if (!browser) throw new ExecutorError('browser_unavailable');
    this.browser = browser;
    if (this.closed) { await closeBrowser(browser, this.facts); throw new BridgeError('cancelled'); } // cancelled while Chromium was launching
    this.context = await browser.newContext({ acceptDownloads: false, serviceWorkers: 'block', permissions: [] });
    await this.context.route('**/*', async (route: any) => {
      const req = route.request();
      const nav = req.isNavigationRequest() && req.frame() === this.page?.mainFrame();
      const deny = () => { this.blocked++; if (nav) this.escaped = true; return route.abort('blockedbyclient').catch(() => undefined); };
      let origin = '';
      try { origin = new URL(req.url()).origin; } catch { /* opaque */ }
      if (!this.scope.origins.includes(origin)) return deny();
      // Redirects are resolved here, never by the network stack, so an out-of-scope Location is never requested.
      let response: any;
      try { response = await route.fetch({ maxRedirects: 0 }); } catch { return route.abort('failed').catch(() => undefined); }
      const location = response.headers()['location'];
      if (response.status() >= 300 && response.status() < 400 && location) {
        let target = ''; try { target = new URL(location, req.url()).origin; } catch { /* malformed */ }
        if (!this.scope.origins.includes(target)) return deny();
      }
      return route.fulfill({ response }).catch(() => undefined);
    });
    this.page = await this.context.newPage();
    if (this.closed) { await closeBrowser(this.browser, this.facts); throw new BridgeError('cancelled'); }
  }
  private remaining() { return Math.min(this.scope.deadlineAt - Date.now(), STEP_TIMEOUT_MS); }

  async runBatch(plan: Plan): Promise<BatchReport> {
    this.signal.throwIfAborted();
    await this.start();
    const report: BatchReport = { batch: ++this.batches, status: 'passed', steps: [] };
    for (let i = 0; i < plan.steps.length; i++) {
      const step = plan.steps[i]!;
      if (report.status !== 'passed') { report.steps.push({ index: i, op: step.op, status: 'skipped', durationMs: 0 }); continue; }
      const t0 = Date.now(), r: StepResult = { index: i, op: step.op, status: 'passed', durationMs: 0, ...(isAssertion(step) ? { id: step.id } : {}) };
      try {
        if (this.signal.aborted) throw new BridgeError('cancelled');
        if (this.remaining() <= 0) throw new ExecutorError('deadline_exceeded');
        this.actions++;
        await this.exec(step);
        if (this.escaped) throw new ExecutorError('scope_violation');
      } catch (error) {
        if (this.signal.aborted) throw new BridgeError('cancelled');
        r.status = 'failed';
        const code = error instanceof ExecutorError ? error.code : this.escaped ? 'scope_violation' : 'step_failed';
        r.reason = code;
        report.status = code === 'scope_violation' || code === 'deadline_exceeded' ? 'aborted' : 'failed'; report.reason = code;
      }
      r.durationMs = Date.now() - t0; report.steps.push(r);
      if (isAssertion(step)) { const a: AssertionResult = { id: step.id, fingerprint: fingerprint(step), status: r.status === 'passed' ? 'passed' : 'failed' }; this.assertions.push(a); }
    }
    return report;
  }
  private origin(step: Extract<Step, { op: 'goto' }>) {
    const o = step.origin ?? this.scope.origins[0]!;
    if (!this.scope.origins.includes(o)) throw new ExecutorError('scope_violation');
    return o;
  }
  private async exec(step: Step) {
    const p = this.page, timeout = Math.max(1, this.remaining());
    switch (step.op) {
      case 'goto': await p.goto(this.origin(step) + step.path, { waitUntil: 'domcontentloaded', timeout }); break;
      case 'click': await p.locator(step.selector).first().click({ timeout }); break;
      case 'fill': await p.locator(step.selector).first().fill(step.value, { timeout }); break;
      case 'press': await p.locator(step.selector).first().press(step.key, { timeout }); break;
      case 'select': await p.locator(step.selector).first().selectOption(step.value, { timeout }); break;
      case 'wait': await sleep(Math.min(step.ms, Math.max(0, this.scope.deadlineAt - Date.now())), this.signal); break;
      case 'expectVisible': await p.locator(step.selector).first().waitFor({ state: 'visible', timeout: Math.min(timeout, 3000) }); break;
      case 'expectText': {
        const end = Date.now() + Math.min(timeout, 3000);
        for (;;) {
          const text = await p.locator(step.selector).first().innerText({ timeout: Math.max(1, end - Date.now()) }).catch(() => '');
          if (text.includes(step.text)) break;
          if (Date.now() >= end) throw new Error('assertion_failed');
          await sleep(100, this.signal);
        }
        break;
      }
      case 'expectUrl': {
        const end = Date.now() + Math.min(timeout, 3000);
        for (;;) {
          let path = ''; try { path = new URL(p.url()).pathname; } catch { /* about:blank */ }
          if (path === step.path) break;
          if (Date.now() >= end) throw new Error('assertion_failed');
          await sleep(100, this.signal);
        }
        break;
      }
    }
  }
  /** Idempotent and shared: every caller waits for the same close. A browser that cannot be closed reports closed=false. */
  close(): Promise<void> {
    this.closing ??= (async () => {
      try { await this.context?.close(); } catch { /* browser close below */ }
      await closeBrowser(this.browser, this.facts);
      if (!this.browser) this.facts.closed = true;
    })();
    return this.closing;
  }
}
