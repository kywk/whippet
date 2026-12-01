import { z } from "zod";
import { parseCustomReport, type CustomReportSettings } from "../custom-report-protocol.js";
import { UUID } from "../live/files.js";

export const CUSTOM_REPORT_TOOLS = ["propose_custom_report", "request_custom_report_preview", "read_custom_report_preview"] as const;

export function isCustomReportTool(name: string): boolean {
  return (CUSTOM_REPORT_TOOLS as readonly string[]).includes(name);
}

const authorReport = z.strictObject({
  draftRevision: z.int().min(1),
  stateRevision: z.int().min(0),
  validationReady: z.boolean(),
  behaviorConfirmed: z.boolean(),
  decision: z.enum(["undecided", "configure", "skip"]),
  candidate: z.unknown().optional(),
  latestPreviewId: z.string().regex(UUID).optional(),
  previewRequestId: z.string().regex(UUID).optional(),
});

export type AuthorCustomReport = Omit<z.infer<typeof authorReport>, "candidate"> & { candidate?: CustomReportSettings };

export function validAuthorCustomReport(value: unknown, baseRevision: number): value is AuthorCustomReport {
  const result = authorReport.safeParse(value);
  if (!result.success || result.data.draftRevision !== baseRevision) return false;
  try {
    parseCustomReport(result.data.candidate);
    return true;
  } catch {
    return false;
  }
}
