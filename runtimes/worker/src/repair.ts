import * as nodeModule from "node:module";

// The only supported selector change replaces a stale tag, retaining a
// unique test id. Never interpret arbitrary diagnostic text as a patch.
const selector = /^selector ([a-z]{1,20}) ([a-z]{1,20}) ([a-zA-Z_][\w-]{0,63})$/;
export function repairCandidate(script: string, proof: string): string | undefined {
  const match = selector.exec(proof);
  if (match && match[1] !== match[2]) {
    const [, from, to, id] = match;
    const old = `await page.locator('${from}[data-testid=${id}]').click(`;
    if (script.split(old).length === 2) return script.replace(old, `await page.locator('${to}[data-testid=${id}]').click(`);
  }
  if (proof === "syntax" && script.split("page..locator(").length === 2) {
    // Older Node images without the TypeScript parser must stop.
    const parse = Reflect.get(nodeModule, "stripTypeScriptTypes");
    if (typeof parse !== "function") return;
    try { parse(script); return; } catch (error) {
      if ((error as NodeJS.ErrnoException).code !== "ERR_INVALID_TYPESCRIPT_SYNTAX") return;
    }
    const next = script.replace("page..locator(", "page.locator(");
    try { parse(next); return next; } catch { return; }
  }
}

export function failureClass(errors: string[], proof?: string): string {
  const message = errors.join("\n");
  if (/\b(401|403|unauthorized|forbidden|login|loginAs|permission denied)\b|登入|權限/i.test(message)) return "auth";
  if (/expect\(|expected:|received:|assertion|預期|業務/i.test(message)) return "business";
  if (errors.length !== 1) return "unknown";
  const m = proof && selector.exec(proof);
  const confirmed = m && message.includes(`waiting for locator('${m[1]}[data-testid=${m[3]}]')`) && /locator\.click: Timeout/.test(message);
  const causes = [
    /browserType\.launch|browser has been closed|executable doesn't exist|test_harness_unavailable/i.test(message) && "environment",
    /ERR_CONNECTION_RESET|ETIMEDOUT|ECONNRESET|\b(429|503)\b/i.test(message) && "network",
    /SyntaxError:|Unexpected token/i.test(message) && "syntax",
    /waiting for locator\(/i.test(message) && (confirmed ? proof : "unknown"),
  ].filter(Boolean);
  return causes.length === 1 ? String(causes[0]) : "unknown";
}

// One formal repair reservation permits one candidate. For an initial draft,
// freeze the first failed self-test before returning its error to the engine.
export class RepairGuard {
  private expected?: string;
  private frozen = false;
  private selectors = 0;
  private syntax = 0;
  private formal = false;

  constructor(script: string, validation?: {status: string; error?: string} | null) {
    if (validation && ["failed","timed_out","interrupted"].includes(validation.status)) {
      this.formal = this.frozen = true;
      const proof = /^reserved \[wp09 (.+?)\] Playwright exit=1: /.exec(validation.error ?? "")?.[1];
      if (proof) this.expected = repairCandidate(script, proof);
    }
  }

  allow(next: string): boolean {
    if (!this.frozen) return true;
    if (next !== this.expected) return false;
    this.expected = undefined;
    return true;
  }

  failed(script: string, proof?: string): void {
    this.frozen = true;
    this.expected = undefined;
    if (this.formal || !proof) return;
    if (proof === "syntax" ? ++this.syntax > 1 : ++this.selectors > 2) return;
    this.expected = repairCandidate(script, proof);
  }
}
