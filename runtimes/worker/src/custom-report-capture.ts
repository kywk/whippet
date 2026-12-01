import { request } from "node:http";
import { createRequire } from "node:module";
import { inspect, stripVTControlCharacters } from "node:util";
import type { Page } from "@playwright/test";
import { MAX_SCREENSHOT_PIXELS, type CaptureIssue, type CustomReportItem, type CustomReportSettings, type ReportEvent } from "./custom-report-protocol.js";
import { SCREENSHOT_LIMITS } from "./report-artifacts.js";

type Box = { x: number; y: number; width: number; height: number };
type Pixels = { width: number; height: number; data: Buffer };
// Like the report ZIP handling, use the codec bundled with the pinned Playwright release.
const { PNG } = createRequire(import.meta.url)("playwright-core/lib/utilsBundle") as {
  PNG: { sync: { read(data: Buffer): Pixels; write(image: Pixels): Buffer } };
};
const TIMEOUT_MS = 2000;

function crop(box: Box, area: Box): Box | undefined {
  const x = Math.max(Math.floor(box.x), area.x);
  const y = Math.max(Math.floor(box.y), area.y);
  const right = Math.min(Math.ceil(box.x + box.width), area.x + area.width);
  const bottom = Math.min(Math.ceil(box.y + box.height), area.y + area.height);
  if (box.width <= 0 || box.height <= 0 || right <= x || bottom <= y) return;
  return { x, y, width: right - x, height: bottom - y };
}

function sameBox(a: Box, b?: Box): boolean {
  return !!b && a.x === b.x && a.y === b.y && a.width === b.width && a.height === b.height;
}

async function locate(page: Page, selector: string, kind: "target" | "highlight", scroll = false): Promise<{ box: Box } | { issue: CaptureIssue }> {
  const locator = page.locator(selector);
  try {
    const count = await locator.count();
    if (count === 0) return { issue: `${kind}_not_found` };
    if (count !== 1) return { issue: `${kind}_ambiguous` };
    if (!(await locator.isVisible())) return { issue: `${kind}_not_visible` };
    if (scroll) await locator.scrollIntoViewIfNeeded({ timeout: TIMEOUT_MS });
    const box = await locator.boundingBox({ timeout: TIMEOUT_MS });
    return box ? { box } : { issue: `${kind}_not_visible` };
  } catch {
    return { issue: `${kind}_locator_failed` };
  }
}

function drawOutline(png: Buffer, box: Box, area: Box): Buffer {
  const image = PNG.sync.read(png);
  if (image.width !== area.width || image.height !== area.height) throw new Error("screenshot_size_changed");
  const x0 = box.x - area.x;
  const y0 = box.y - area.y;
  const x1 = x0 + box.width - 1;
  const y1 = y0 + box.height - 1;
  for (let y = y0; y <= y1; y++) {
    for (let x = x0; x <= x1; x++) {
      const distance = Math.min(x - x0, y - y0, x1 - x, y1 - y);
      if (distance >= 3) continue;
      // Red with a white inner edge stays visible against light and dark fields.
      const offset = (y * image.width + x) * 4;
      image.data[offset] = distance === 2 ? 255 : 220;
      image.data[offset + 1] = distance === 2 ? 255 : 38;
      image.data[offset + 2] = distance === 2 ? 255 : 38;
      image.data[offset + 3] = 255;
    }
  }
  return PNG.sync.write(image);
}

async function capture(page: Page, item: CustomReportItem): Promise<{ png?: Buffer; issue?: CaptureIssue }> {
  if (!item.capture) return {};
  try {
    const selector = item.capture === "element" ? item.target : undefined;
    const viewport = { x: 0, y: 0, ...(page.viewportSize() ?? await page.evaluate(() => ({
      width: window.innerWidth,
      height: window.innerHeight,
    }))) };
    let area = viewport;
    if (selector) {
      const target = await locate(page, selector, "target", true);
      if ("issue" in target) return target;
      const visible = crop(target.box, viewport);
      if (!visible) return { issue: "target_not_visible" };
      area = visible;
    }
    if (area.width * area.height > MAX_SCREENSHOT_PIXELS) return { issue: "screenshot_too_large" };
    const highlight = item.highlight ? await locate(page, item.highlight, "highlight") : undefined;
    const png = await page.screenshot({
      type: "png", scale: "css", timeout: TIMEOUT_MS, clip: selector ? area : undefined,
      mask: [page.locator('input[type="password"], [data-whippet-private]')], maskColor: "#333333",
    });
    if (png.length > SCREENSHOT_LIMITS.fileBytes) return { issue: "screenshot_too_large" };
    if (selector) {
      const target = await locate(page, selector, "target");
      if ("issue" in target || !sameBox(area, crop(target.box, viewport))) return { issue: "target_moved" };
    }
    if (highlight && item.highlight) {
      if ("issue" in highlight) return { png, ...highlight };
      const box = crop(highlight.box, area);
      if (!box) return { png, issue: "highlight_not_visible" };
      const after = await locate(page, item.highlight, "highlight");
      if ("issue" in after || !sameBox(box, crop(after.box, area))) return { png, issue: "highlight_moved" };
      const outlined = drawOutline(png, box, area);
      if (outlined.length > SCREENSHOT_LIMITS.fileBytes) return { png, issue: "screenshot_too_large" };
      return { png: outlined };
    }
    return { png };
  } catch {
    return { issue: "screenshot_failed" };
  }
}

function record(socketPath: string, event: ReportEvent): Promise<boolean> {
  return new Promise((resolve) => {
    const body = JSON.stringify(event);
    const req = request({
      socketPath, method: "POST", agent: false,
      headers: { "Content-Length": Buffer.byteLength(body) },
    }, (res) => {
      res.resume();
      res.on("end", () => resolve(res.statusCode === 204));
      res.on("error", () => resolve(false));
    });
    req.on("error", () => resolve(false));
    req.setTimeout(TIMEOUT_MS, () => req.destroy());
    req.end(body);
  });
}

function failedStep(stepId: string, error: unknown): ReportEvent {
  const event: ReportEvent = { type: "end", stepId, error: "步驟拋出錯誤" };
  try {
    const format = (value: unknown) => stripVTControlCharacters(typeof value === "string" ? value :
      inspect(value, { depth: 2, maxArrayLength: 20, maxStringLength: 2048, customInspect: false })).slice(0, 4096);
    event.error = format(error instanceof Error ? error.message : error);
    const details = (error as { matcherResult?: { expected?: unknown; actual?: unknown } } | null)?.matcherResult;
    if (details && (details.expected !== undefined || details.actual !== undefined)) event.assertion = {
      ...(details.expected !== undefined ? { expected: format(details.expected) } : {}),
      ...(details.actual !== undefined ? { actual: format(details.actual) } : {}),
    };
  } catch { /* Preserve the original exception if its details are inaccessible. */ }
  return event;
}

export function createReportStep(socketPath: string, settings: CustomReportSettings) {
  return async function reportStep<T>(page: Page, stepId: string, action: () => T | Promise<T>): Promise<T> {
    if (!(await record(socketPath, { type: "start", stepId }))) return action();
    const items = settings.items.filter((item) => item.stepId === stepId);
    const takeEvidence = async (timing: CustomReportItem["timing"]) => {
      for (const item of items.filter((item) => item.timing === timing)) {
        const { png, issue } = await capture(page, item);
        await record(socketPath, { type: "capture", id: item.id, issue, png: png?.toString("base64") });
      }
    };
    await takeEvidence("before");
    let value: T;
    try {
      value = await action();
    } catch (error) {
      await record(socketPath, failedStep(stepId, error));
      throw error;
    }
    await record(socketPath, { type: "end", stepId });
    await takeEvidence("after");
    return value;
  };
}
