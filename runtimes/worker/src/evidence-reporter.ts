import { writeFile } from "node:fs/promises";
import type { FullResult, Reporter, TestCase, TestResult, TestStep } from "@playwright/test/reporter";

export interface EvidenceCaseRecord {
  title: string;
  status: "passed" | "failed" | "timedOut" | "skipped" | "interrupted";
  expected: string;
  /** Every expect() step in execution order: "passed" or "failed". */
  expects: ("passed" | "failed")[];
}
export interface EvidenceRecord { status: string; cases: EvidenceCaseRecord[]; errors: string[] }

/**
 * Records, per test, the real outcome and each expect() step Playwright executed. The Agent Bridge runs it next to
 * the sealed bundle so the evidence comes from the browser run itself, not from anything a script prints.
 * Not used by the container Worker.
 */
export default class EvidenceReporter implements Reporter {
  private readonly path: string;
  private readonly cases = new Map<string, EvidenceCaseRecord>();
  private readonly order: string[] = [];
  private errors: string[] = [];
  constructor(options: { path: string }) { this.path = options.path; }
  printsToStdio(): boolean { return false; }
  onTestBegin(test: TestCase): void {
    if (this.cases.has(test.id)) return;
    this.order.push(test.id);
    this.cases.set(test.id, { title: test.title, status: "skipped", expected: test.expectedStatus, expects: [] });
  }
  onStepEnd(test: TestCase, _result: TestResult, step: TestStep): void {
    if (step.category === "expect") this.cases.get(test.id)?.expects.push(step.error ? "failed" : "passed");
  }
  onTestEnd(test: TestCase, result: TestResult): void {
    const c = this.cases.get(test.id);
    if (c) c.status = result.status;
  }
  onError(error: { message?: string }): void { if (this.errors.length < 10) this.errors.push((error.message ?? "error").slice(0, 2000)); }
  async onEnd(result: FullResult): Promise<void> {
    const record: EvidenceRecord = { status: result.status, cases: this.order.map(id => this.cases.get(id)!), errors: this.errors };
    await writeFile(this.path, JSON.stringify(record), "utf8");
  }
}
