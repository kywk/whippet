import test from "node:test";
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { createHash, randomUUID } from "node:crypto";
import { mkdir, mkdtemp, readFile, readdir, rm, writeFile } from "node:fs/promises";
import { createRequire } from "node:module";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { fileURLToPath } from "node:url";
import { parseCustomReport, type CustomReportItem } from "./custom-report-protocol.js";
import { CustomReport, type ReportIndex } from "./custom-report.js";
import type { WorkerResult } from "./result.js";

const { PNG } = createRequire(import.meta.url)("playwright-core/lib/utilsBundle") as {
  PNG: { sync: { read(body: Buffer): { width: number; height: number; data: Buffer } } };
};
const runId = randomUUID();
const testId = randomUUID();
const versionId = randomUUID();
const before: CustomReportItem = { id: "before", stepId: "submit", timing: "before", title: "提交前", capture: "page", highlight: "#total" };
const after: CustomReportItem = { id: "after", stepId: "submit", timing: "after", title: '<img src=x onerror="alert(1)">',
  capture: "element", target: "#card", highlight: "#total" };

test("custom report validates the opt-in dispatch and supports summary-only mode", async () => {
  assert.equal(parseCustomReport(undefined), undefined);
  assert.deepEqual(parseCustomReport({ schemaVersion: 1, items: [before, after] })?.items, [before, after]);
  for (const invalid of [false, null, { schemaVersion: 2, items: [] }, { schemaVersion: 1, items: [before, before] },
    { schemaVersion: 1, items: [{ ...before, capture: "element" }] },
    { schemaVersion: 1, items: [{ ...before, capture: undefined }] }]) {
    assert.throws(() => parseCustomReport(invalid), /invalid_custom_report/);
  }

  const root = await mkdtemp(join(tmpdir(), "whippet-cr1-unit-"));
  try {
    const report = new CustomReport({ runId, attemptId: randomUUID(), testId, revision: 4 }, { schemaVersion: 1, items: [] },
      root, (text) => text.replaceAll("fixture secret", "[redacted]"));
    const result: WorkerResult = { status: "failed", error: "fixture secret" };
    assert.deepEqual(await report.finish(result), { status: "complete" });
    const html = await readFile(join(root, "custom-report.html"), "utf8");
    assert.match(html, /草稿 revision 4/);
    assert.match(html, /\[redacted\]/);
    assert.doesNotMatch(html, /fixture secret/);
    assert.doesNotMatch(await readFile(join(root, "custom-report.json"), "utf8"), /fixture secret/);
    assert.deepEqual((await readdir(root)).sort(), ["custom-report.html", "custom-report.json"]);

    await rm(join(root, "custom-report.html"));
    await mkdir(join(root, "custom-report.html"));
    assert.deepEqual(await report.finish({ status: "succeeded" }), { status: "failed", error: "custom_report_write_failed" });
  } finally { await rm(root, { recursive: true, force: true }); }
});

const markup = `<style>
body { margin: 0; min-height: 1500px; background: #f0f0f0 }
#card { position: absolute; left: 40px; top: 720px; width: 220px; height: 120px; background: #dbeafe }
#total { position: absolute; left: 50px; top: 30px; width: 100px; height: 24px; background: white }
#submit { position: absolute; left: 50px; top: 70px }
</style>
<section id="card"><output id="total">0</output><button id="submit" onclick="document.querySelector('#total').textContent='42'">送出</button><span class="duplicate"></span><span class="duplicate"></span></section>`;

type Case = "success" | "failed" | "disabled" | "cancelled" | "quota";
function script(mode: Case): string {
  return `import { test, expect } from '@playwright/test';
import { reportStep } from 'whippet/report';
test.use({ viewport: { width: 320, height: 240 }, deviceScaleFactor: 2 });
test('checkout', async ({ page }, testInfo) => {
  await page.setContent(${JSON.stringify(markup)});
  await page.evaluate(() => window.scrollTo(0, 700));
  const outcome = await reportStep(page, 'submit', async () => {
    ${mode === "cancelled" ? "await new Promise(resolve => setTimeout(resolve, 30000));" : ""}
    await page.locator('#submit').click();
    return 'submitted';
  });
  expect(outcome).toBe('submitted');
  await reportStep(page, 'verify', async () => {
    expect(await page.locator('#total').textContent()).toBe('${mode === "failed" ? "99" : "42"}');
  });
  await reportStep(page, 'later', async () => {});
  ${mode === "quota" ? `
  const { PNG } = require('playwright-core/lib/utilsBundle');
  for (let i = 0; i < 32; i++) {
    const body = PNG.sync.write({ width: 1, height: 1, data: Buffer.from([i, 0, 0, 255]) });
    await testInfo.attach('existing-' + i, { body, contentType: 'image/png' });
  }` : ""}
});`;
}

test("CR1 actual Chromium preserves report evidence through the Worker runner", {
  skip: process.env.WHIPPET_CUSTOM_REPORT_BROWSER_TEST !== "1", timeout: 90_000,
}, async (t) => {
  for (const mode of ["success", "failed", "disabled", "cancelled", "quota"] as const) {
    await t.test(mode, async () => {
      const root = await mkdtemp(join(tmpdir(), "whippet-cr1-"));
      const output = join(root, "output");
      const attemptId = randomUUID();
      const items: CustomReportItem[] = mode === "quota" ? [before] : [after, before];
      if (mode === "failed") items.push(
        { ...after, id: "missing-highlight", highlight: "#disappeared" },
        { ...before, id: "ambiguous-highlight", highlight: ".duplicate" },
        { ...after, id: "missing-target", target: "#no-card" },
        { ...after, id: "skipped-after-assertion", stepId: "verify" },
        { id: "later", stepId: "later", timing: "after", title: "未執行的摘要" },
      );
      await writeFile(join(root, "input.json"), JSON.stringify({
        runId, testId, versionId, attemptId, scriptOrigin: "manual", script: script(mode), timeoutMs: 35_000,
        ...(mode === "disabled" ? {} : { customReport: { schemaVersion: 1, items } }),
      }));
      const child = spawn(process.execPath, [fileURLToPath(new URL("./runner.js", import.meta.url))], {
        env: { ...process.env, WHIPPET_WORK_DIR: root },
        stdio: ["ignore", "pipe", "pipe"],
      });
      let logs = "";
      for (const stream of [child.stdout, child.stderr]) {
        stream.on("data", (bytes: Buffer) => { logs = (logs + bytes.toString()).slice(-8192); });
      }
      const completed = new Promise<number | null>((resolve) => child.once("close", resolve));
      const readIndex = async (): Promise<ReportIndex> => JSON.parse(await readFile(join(output, "custom-report.json"), "utf8"));
      try {
        if (mode === "cancelled") {
          let checkpoint: ReportIndex | undefined;
          for (let i = 0; i < 240 && child.exitCode === null; i++) {
            checkpoint = await readIndex().catch(() => undefined);
            if (checkpoint?.items.find((item) => item.id === "before")?.artifact) break;
            await delay(50);
          }
          assert.ok(checkpoint?.items.find((item) => item.id === "before")?.artifact, logs);
          assert.equal(checkpoint.testStatus, null);
          assert.equal(checkpoint.status, "partial");
          assert.equal(child.kill("SIGTERM"), true);
        }
        const status = mode === "failed" || mode === "cancelled" ? mode : "succeeded";
        assert.equal(await completed, { succeeded: 0, failed: 1, cancelled: 130 }[status], logs);
        const result: WorkerResult = JSON.parse(await readFile(join(output, "result.json"), "utf8"));
        assert.equal(result.status, status, logs);
        if (mode !== "cancelled") assert.ok((await readFile(join(output, "report.html"))).length > 0);
        if (mode === "disabled") {
          assert.equal(result.customReport, undefined);
          assert.equal((await readdir(output)).some((name) => name.startsWith("custom-report")), false);
          return;
        }

        const index = await readIndex();
        const html = await readFile(join(output, "custom-report.html"), "utf8");
        assert.deepEqual([index.runId, index.attemptId, index.testId, index.versionId, index.testStatus],
          [runId, attemptId, testId, versionId, status]);
        assert.deepEqual(index.items.map((item) => item.id), items.map((item) => item.id));
        assert.equal(index.status, mode === "success" ? "complete" : "partial");
        assert.deepEqual(result.customReport, { status: index.status });
        assert.doesNotMatch(html, /<img src=x onerror=/);
        const evidence = new Map(index.items.map((item) => [item.id, item]));
        const savedImage = async (id: string) => {
          const artifact = evidence.get(id)?.artifact;
          assert.ok(artifact, `${id} reference missing`);
          const body = await readFile(join(output, artifact));
          assert.equal(artifact, `data/${createHash("sha1").update(body).digest("hex")}.png`);
          assert.ok(html.includes(`src="${artifact}"`));
          return PNG.sync.read(body);
        };

        if (mode === "quota") {
          assert.equal(evidence.get("before")?.reason, "screenshot_quota");
          assert.equal(evidence.get("before")?.artifact, undefined);
          assert.equal((await readdir(join(output, "data"))).filter((name) => name.endsWith(".png")).length, 32);
          return;
        }
        const pixel = (image: Awaited<ReturnType<typeof savedImage>>, x: number, y: number) =>
          [...image.data.subarray((y * image.width + x) * 4, (y * image.width + x) * 4 + 4)];
        const viewport = await savedImage("before");
        assert.deepEqual([viewport.width, viewport.height], [320, 240]);
        assert.deepEqual(pixel(viewport, 90, 50), [220, 38, 38, 255]);
        if (mode === "cancelled") {
          assert.equal(evidence.get("after")?.reason, "capture_interrupted");
          assert.equal(index.steps.find((step) => step.stepId === "submit")?.status, "interrupted");
          return;
        }
        const element = await savedImage("after");
        assert.deepEqual([element.width, element.height], [220, 120]);
        assert.deepEqual(pixel(element, 50, 30), [220, 38, 38, 255]);
        assert.deepEqual(pixel(element, 49, 29), [219, 234, 254, 255]);
        if (mode === "failed") {
          const step = index.steps.find((entry) => entry.stepId === "verify");
          assert.equal(step?.status, "failed");
          assert.deepEqual(step.assertion, { expected: "99", actual: "42" });
          assert.equal(evidence.get("later")?.reason, "step_not_run");
          assert.equal(evidence.get("skipped-after-assertion")?.reason, "step_failed");
          assert.equal(evidence.get("missing-target")?.reason, "target_not_found");
          assert.equal(evidence.get("missing-highlight")?.reason, "highlight_not_found");
          assert.equal(evidence.get("missing-highlight")?.status, "partial");
          assert.ok(evidence.get("missing-highlight")?.artifact);
          assert.equal(evidence.get("ambiguous-highlight")?.reason, "highlight_ambiguous");
        }
      } finally {
        if (child.exitCode === null && child.signalCode === null) child.kill("SIGTERM");
        await completed;
        await rm(root, { recursive: true, force: true });
      }
    });
  }
});
