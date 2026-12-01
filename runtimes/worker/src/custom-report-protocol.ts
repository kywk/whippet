import { z } from "zod";
import { SCREENSHOT_LIMITS } from "./report-artifacts.js";

export const disabledReportStepModule = "exports.reportStep = async (_page, _id, action) => action();\n";

const id = z.string().regex(/^[\w.:-]{1,128}$/);
const selector = z.string().min(1).max(1024);
const item = z.strictObject({
  id,
  stepId: id,
  timing: z.enum(["before", "after"]),
  title: z.string().max(256).refine((value) => value.trim().length > 0),
  description: z.string().max(2048).optional(),
  capture: z.enum(["page", "element"]).optional(),
  target: selector.optional(),
  highlight: selector.optional(),
}).refine((value) => (value.capture !== "element" || !!value.target?.trim()) &&
  (value.capture !== undefined || value.target === undefined && value.highlight === undefined));

export const MAX_REPORT_ITEMS = 64;
export const MAX_SCREENSHOT_PIXELS = 16_000_000;
const settings = z.strictObject({ schemaVersion: z.literal(1), items: z.array(item).max(MAX_REPORT_ITEMS) })
  .refine(({ items }) => new Set(items.map(({ id }) => id)).size === items.length);

export type CustomReportSettings = z.infer<typeof settings>;
export type CustomReportItem = z.infer<typeof item>;

export function parseCustomReport(value: unknown): CustomReportSettings | undefined {
  if (value === undefined) return;
  const result = settings.safeParse(value);
  if (!result.success) throw new Error("invalid_custom_report");
  return result.data;
}

const captureIssue = z.enum([
  "target_not_found", "target_ambiguous", "target_not_visible", "target_locator_failed", "target_moved",
  "highlight_not_found", "highlight_ambiguous", "highlight_not_visible", "highlight_locator_failed", "highlight_moved",
  "screenshot_failed", "screenshot_too_large",
]);
export type CaptureIssue = z.infer<typeof captureIssue>;

const text = z.string().max(4096);
const assertion = z.strictObject({ expected: text.optional(), actual: text.optional() });
export const MAX_PNG_BASE64_BYTES = Math.ceil(SCREENSHOT_LIMITS.fileBytes / 3) * 4;
export const reportEvent = z.discriminatedUnion("type", [
  z.strictObject({ type: z.literal("start"), stepId: id }),
  z.strictObject({ type: z.literal("end"), stepId: id, error: text.optional(), assertion: assertion.optional() }),
  z.strictObject({ type: z.literal("capture"), id, issue: captureIssue.optional(), png: z.string().max(MAX_PNG_BASE64_BYTES).optional() }),
]);
export type ReportEvent = z.infer<typeof reportEvent>;
