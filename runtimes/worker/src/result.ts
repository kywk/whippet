import { failureClass, repairCandidate } from "./repair.js";
import type { RetestObservation } from "./deployment-retest.js";
import type { ReportOutcome } from "./custom-report.js";

export type Status = "succeeded" | "failed" | "timed_out" | "cancelled";

export interface WorkerResult {
  status: Status;
  error?: string;
  assertion?: string;
  targetOrigin?: string;
  retest?: RetestObservation;
  customReport?: ReportOutcome;
}

export interface RuntimeSummary {
  status: string;
  passed: number;
  failed: number;
  timedOut: number;
  interrupted: number;
  errors: string[];
  selectorProof?: string;
  assertion?: string;
  retestChecks?: RetestObservation["checks"];
}

export interface Evidence {
  exitCode: number | null;
  cancelled: boolean;
  watchdogExpired: boolean;
  reportReady: boolean;
  json: unknown;
  summary?: RuntimeSummary;
  launchError?: string;
  script?: string;
}

export function decideResult(evidence: Evidence): WorkerResult {
  if (evidence.cancelled) {
    return { status: "cancelled", error: "Worker received a termination signal" };
  }
  const summary = evidence.summary;
  if (evidence.watchdogExpired || summary?.status === "timedout" || (summary?.timedOut ?? 0) > 0) {
    return { status: "timed_out", error: "Playwright exceeded the execution timeout" };
  }
  if (evidence.launchError) {
    return { status: "failed", error: evidence.launchError };
  }
  const json = evidence.json as { stats?: { expected?: number; unexpected?: number }; errors?: unknown[] } | undefined;
  if (
    evidence.exitCode === 0 &&
    evidence.reportReady &&
    summary?.status === "passed" &&
    summary.passed > 0 &&
    summary.failed === 0 &&
    summary.interrupted === 0 &&
    summary.errors.length === 0 &&
    typeof json?.stats?.expected === "number" &&
    json.stats.expected > 0 &&
    json.stats.unexpected === 0 &&
    Array.isArray(json.errors) &&
    json.errors.length === 0
  ) {
    return { status: "succeeded" };
  }
  const detail = summary?.errors[0] ?? "A passing, nonempty Playwright run and both real reports are required";
  let reason = failureClass(summary?.errors ?? [], summary?.selectorProof);
  if ((reason === "syntax" || reason.startsWith("selector ")) &&
      (!evidence.reportReady || !evidence.script || !repairCandidate(evidence.script, reason))) reason = "unknown";
  const assertion = evidence.exitCode === 1 && summary?.status === "failed" &&
    typeof summary.assertion === "string" && /^[a-f0-9]{64}$/.test(summary.assertion) ? summary.assertion : undefined;
  return {
    status: "failed",
    error: `[wp09 ${reason}] Playwright exit=${String(evidence.exitCode)}: ${detail}`.slice(0, 8192),
    ...(assertion ? { assertion } : {}),
  };
}
