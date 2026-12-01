import { chmod, lstat, mkdir, rename, rm, writeFile } from "node:fs/promises";
import { createServer } from "node:http";
import { join } from "node:path";
import { randomUUID } from "node:crypto";
import { crc32 } from "node:zlib";
import {
  MAX_PNG_BASE64_BYTES, MAX_REPORT_ITEMS, MAX_SCREENSHOT_PIXELS, reportEvent,
  type CaptureIssue, type CustomReportItem, type CustomReportSettings, type ReportEvent,
} from "./custom-report-protocol.js";
import { renderCustomReport } from "./custom-report-html.js";
import { screenshotArtifact, SCREENSHOT_LIMITS } from "./report-artifacts.js";
import type { WorkerResult } from "./result.js";

export const CUSTOM_REPORT_HTML = "custom-report.html";
export const CUSTOM_REPORT_INDEX = "custom-report.json";
const MAX_EVENT_BYTES = MAX_PNG_BASE64_BYTES + 16 * 1024;
const MAX_INDEX_BYTES = 1024 * 1024;

type Metadata = {
  runId: string;
  attemptId: string;
  testId?: string | null;
  versionId?: string;
  revision?: number;
};
type ItemReason = CaptureIssue | "step_not_run" | "step_failed" | "capture_interrupted" |
  "screenshot_quota" | "screenshot_unavailable" | "screenshot_write_failed";
type SavedItem = Pick<CustomReportItem, "id" | "stepId" | "timing" | "title" | "description" | "capture"> & {
  status: "complete" | "partial" | "missing" | "not_run";
  reason?: ItemReason;
  artifact?: string;
};
type Step = {
  stepId: string;
  status: "not_run" | "running" | "succeeded" | "failed" | "interrupted";
  error?: string;
  assertion?: { expected?: string; actual?: string };
};
export type ReportIndex = Omit<Metadata, "testId"> & {
  testId?: string;
  schemaVersion: 1;
  status: "complete" | "partial";
  startedAt: string;
  finishedAt?: string;
  testStatus: WorkerResult["status"] | null;
  testError?: string;
  items: SavedItem[];
  steps: Step[];
};
export type ReportOutcome = { status: ReportIndex["status"] } | { status: "failed"; error: string };

async function replace(path: string, data: string | Buffer): Promise<void> {
  const temporary = `${path}.${randomUUID()}.tmp`;
  try {
    await writeFile(temporary, data, { flag: "wx", mode: 0o600 });
    await rename(temporary, path);
  } finally {
    await rm(temporary, { force: true });
  }
}

export class CustomReport {
  private readonly startedAt = new Date().toISOString();
  private readonly items = new Map<string, SavedItem>();
  private readonly steps = new Map<string, Step>();
  private readonly screenshots = new Map<string, { bytes: number; width: number; height: number }>();
  private captureUnavailable = false;

  constructor(metadata: Metadata, settings: CustomReportSettings, private readonly outputDir: string,
    private readonly redact: (value: string) => string) {
    this.metadata = {
      runId: metadata.runId, attemptId: metadata.attemptId, testId: metadata.testId ?? undefined,
      versionId: metadata.versionId, revision: metadata.revision,
    };
    for (const { id, stepId, timing, title, description, capture } of settings.items) {
      this.items.set(id, { id, stepId, timing, title, description, capture, status: "not_run", reason: "step_not_run" });
      if (!this.steps.has(stepId)) this.steps.set(stepId, { stepId, status: "not_run" });
    }
  }

  private readonly metadata: Omit<Metadata, "testId"> & { testId?: string };

  async listen(path: string, grantAccess: (path: string) => Promise<void>): Promise<(() => Promise<void>) | undefined> {
    let pending: Promise<unknown> = Promise.resolve();
    const server = createServer({ maxHeaderSize: 2048 }, async (req, res) => {
      try {
        const bytes = Number(req.headers["content-length"]);
        if (req.method !== "POST" || !Number.isSafeInteger(bytes) || bytes < 1 || bytes > MAX_EVENT_BYTES) {
          res.writeHead(400, { Connection: "close" }).end();
          return;
        }
        const chunks: Buffer[] = [];
        for await (const chunk of req) chunks.push(chunk);
        const message = reportEvent.safeParse(JSON.parse(Buffer.concat(chunks).toString("utf8")));
        if (!message.success) { res.writeHead(400).end(); return; }
        const operation = pending.then(() => this.record(message.data));
        pending = operation.catch(() => undefined);
        res.writeHead(await operation ? 204 : 409).end();
      } catch {
        if (!res.destroyed) res.writeHead(500).end();
      }
    });
    server.maxConnections = 8;
    server.maxRequestsPerSocket = 1;
    server.setTimeout(4000);
    const close = async () => {
      await new Promise<void>((resolve) => {
        server.close(() => resolve());
        server.closeAllConnections();
      });
      await pending;
    };
    try {
      await this.publish();
      await new Promise<void>((resolve, reject) => {
        server.once("error", reject);
        server.listen(path, () => { server.off("error", reject); resolve(); });
      });
      await chmod(path, 0o600);
      await grantAccess(path);
      return close;
    } catch {
      this.captureUnavailable = true;
      await close();
    }
  }

  private async record(event: ReportEvent): Promise<boolean> {
    if (event.type === "start") {
      const step = this.steps.get(event.stepId);
      if (step ? step.status !== "not_run" : this.steps.size >= MAX_REPORT_ITEMS) return false;
      this.steps.set(event.stepId, { stepId: event.stepId, status: "running" });
      for (const item of this.items.values()) {
        if (item.stepId === event.stepId) item.reason = "capture_interrupted";
      }
    } else if (event.type === "end") {
      const step = this.steps.get(event.stepId);
      if (step?.status !== "running") return false;
      step.status = event.error === undefined ? "succeeded" : "failed";
      step.error = event.error;
      step.assertion = event.assertion;
      if (step.status === "failed") {
        for (const item of this.items.values()) {
          if (item.stepId === event.stepId && item.timing === "after") item.reason = "step_failed";
        }
      }
    } else {
      const item = this.items.get(event.id);
      if (!item || item.status !== "not_run" || item.reason !== "capture_interrupted") return false;
      const stepStatus = this.steps.get(item.stepId)?.status;
      if (stepStatus !== (item.timing === "before" ? "running" : "succeeded")) return false;
      const screenshot = event.png && item.capture ? await this.saveScreenshot(Buffer.from(event.png, "base64")) : undefined;
      item.artifact = screenshot?.artifact;
      item.reason = screenshot?.reason ?? event.issue;
      if (item.capture && !item.artifact) item.reason ??= "screenshot_failed";
      item.status = item.reason ? item.artifact ? "partial" : "missing" : "complete";
    }
    await this.publish();
    return true;
  }

  private async saveScreenshot(png: Buffer): Promise<{ artifact?: string; reason?: ItemReason }> {
    const artifact = screenshotArtifact(png);
    if (!artifact || png.length < 33 || png.readUInt32BE(8) !== 13 || png.toString("ascii", 12, 16) !== "IHDR" ||
      png[24] !== 8 || png[25] !== 2 && png[25] !== 6 || png[26] !== 0 || png[27] !== 0 || png[28] !== 0 ||
      crc32(png.subarray(12, 29)) !== png.readUInt32BE(29)) return { reason: "screenshot_failed" };
    if (this.screenshots.has(artifact)) return { artifact };
    const width = png.readUInt32BE(16);
    const height = png.readUInt32BE(20);
    if (!width || !height || width * height > MAX_SCREENSHOT_PIXELS) return { reason: "screenshot_too_large" };
    const total = [...this.screenshots.values()].reduce((bytes, entry) => bytes + entry.bytes, 0);
    if (this.screenshots.size >= SCREENSHOT_LIMITS.count || total + png.length > SCREENSHOT_LIMITS.totalBytes) {
      return { reason: "screenshot_quota" };
    }
    try {
      const directory = join(this.outputDir, "data");
      await mkdir(directory, { recursive: true });
      if (!(await lstat(directory)).isDirectory()) throw new Error("unsafe_screenshot_directory");
      await replace(join(this.outputDir, artifact), png);
      this.screenshots.set(artifact, { bytes: png.length, width, height });
      return { artifact };
    } catch {
      return { reason: "screenshot_write_failed" };
    }
  }

  // Keep native Playwright output within the same Manager count and byte budget.
  async reserveScreenshots(native: ReadonlyMap<string, number>): Promise<ReadonlySet<string>> {
    let count = native.size;
    let total = [...native.values()].reduce((sum, bytes) => sum + bytes, 0);
    const remove: string[] = [];
    for (const [artifact, { bytes }] of this.screenshots) {
      if (native.has(artifact)) continue;
      if (count >= SCREENSHOT_LIMITS.count || total + bytes > SCREENSHOT_LIMITS.totalBytes) {
        this.forgetScreenshot(artifact, "screenshot_quota");
        remove.push(artifact);
      } else {
        count++;
        total += bytes;
      }
    }
    if (remove.length) {
      // Remove references before files so an interrupted Worker keeps a usable checkpoint.
      await this.publish().catch(() => undefined);
      for (const artifact of remove) await rm(join(this.outputDir, artifact), { force: true });
    }
    return new Set(this.screenshots.keys());
  }

  discardScreenshots(): void {
    for (const name of this.screenshots.keys()) this.forgetScreenshot(name, "screenshot_unavailable");
  }

  private forgetScreenshot(artifact: string, reason: ItemReason): void {
    this.screenshots.delete(artifact);
    for (const item of this.items.values()) {
      if (item.artifact !== artifact) continue;
      item.artifact = undefined;
      item.status = "missing";
      item.reason = reason;
    }
  }

  private async publish(result?: WorkerResult): Promise<ReportIndex["status"]> {
    const index: ReportIndex = {
      ...this.metadata, schemaVersion: 1, startedAt: this.startedAt,
      finishedAt: result ? new Date().toISOString() : undefined,
      testStatus: result?.status ?? null,
      status: result && !this.captureUnavailable && [...this.items.values()].every((item) => item.status === "complete")
        ? "complete" : "partial",
      items: [...this.items.values()].map((item) => ({ ...item,
        title: this.redact(item.title).slice(0, 256),
        description: item.description === undefined ? undefined : this.redact(item.description).slice(0, 2048),
      })),
      steps: [...this.steps.values()].map(({ stepId, status }) => ({ stepId, status })),
    };
    // Preserve every item and step within the attachment limit, then add the diagnostics that fit.
    let remaining = MAX_INDEX_BYTES - 1 - Buffer.byteLength(JSON.stringify(index));
    const diagnostic = (value: string | undefined) => {
      if (value === undefined || remaining < 72) return;
      let clean = this.redact(value);
      if (Buffer.byteLength(JSON.stringify(clean)) + 64 > remaining) {
        clean = `${clean.slice(0, Math.floor((remaining - 69) / 6))}…`;
      }
      remaining -= Buffer.byteLength(JSON.stringify(clean)) + 64;
      return clean;
    };
    for (const step of index.steps) {
      const observed = this.steps.get(step.stepId);
      step.error = diagnostic(observed?.error);
      const expected = diagnostic(observed?.assertion?.expected);
      const actual = diagnostic(observed?.assertion?.actual);
      if (expected !== undefined || actual !== undefined) step.assertion = { expected, actual };
    }
    index.testError = diagnostic(result?.error);
    await replace(join(this.outputDir, CUSTOM_REPORT_INDEX), `${JSON.stringify(index)}\n`);
    await replace(join(this.outputDir, CUSTOM_REPORT_HTML), renderCustomReport(index, this.screenshots));
    return index.status;
  }

  async finish(result: WorkerResult): Promise<ReportOutcome> {
    for (const step of this.steps.values()) {
      if (step.status === "running") step.status = "interrupted";
    }
    try {
      const status = await this.publish(result);
      if (!this.captureUnavailable) return { status };
      return { status: "failed", error: "custom_report_capture_unavailable" };
    } catch {
      return { status: "failed", error: "custom_report_write_failed" };
    }
  }
}
