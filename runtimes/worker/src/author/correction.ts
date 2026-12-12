import type { AgentEngine, EngineItem, EngineRun } from "./engine.js";
import { reportUsage, guardRequest, outputTokenLimit, withAbort } from "./engine-policy.js";
import { estimateInputTokens } from "./engines/context.js";
import { parseUniqueJSON } from "../strict-json.js";
import { AuthorError, InvalidOutputSource } from "./types.js";

type Format = "workspace-author" | "acceptance-summary" | "usecase-planner" | "external-test";
const required = {
  "workspace-author": ["message"],
  "acceptance-summary": ["message", "description", "backgroundSummary"],
  "usecase-planner": ["message"],
  "external-test": ["message", "requestValidation"],
};

function fieldHint(format: Format, value: unknown): string {
  if (!value || typeof value !== "object" || Array.isArray(value)) return "JSON object";
  for (const key of required[format]) if (!Object.hasOwn(value, key)) return key;
  if (format === "workspace-author" && "proposal" in value) {
    const p = value.proposal;
    if (p && typeof p === "object") {
      for (const key of ["name", "purpose", "backgroundSummary", "targets", "dependencies", "excludedOrigins",
        "exclusions", "loginRoles", "defaultTestUrl", "timeoutMs", "testAccounts"]) {
        if (!Object.hasOwn(p, key)) return "proposal." + key;
      }
      if ("targets" in p && Array.isArray(p.targets) && p.targets.some(t => t && !Object.hasOwn(t, "testScope"))) return "proposal.targets[].testScope";
    }
    return "proposal";
  }
  return "final JSON schema";
}

// Keep the last guarded transcript (including tool results), never the rejected
// answer. A correction is one transport request, with no dispatcher or SDK loop.
export async function runWithCorrection<T>(engine: AgentEngine, input: EngineRun, format: Format,
  validate: (value: unknown) => T, guard: (value: unknown) => void, failure: (code: "invalid_response" | "limit") => Error) {
  let last: EngineItem | undefined;
  let requests = 0;
  const result = await engine.run({ ...input, request: async body => {
    requests++;
    last = body;
    return input.request(body);
  } });
  const { signal, capacity } = input;
  if (signal.aborted) throw new AuthorError("cancelled");
  if (result.partial) throw failure("limit");

  let value: unknown;
  function parse(text: string) {
    guard(text);
    try { value = parseUniqueJSON(text); } catch { throw failure("invalid_response"); }
    guard(value);
    return validate(value);
  }
  try { return parse(result.finalText); }
  catch (error) {
    if (error instanceof InvalidOutputSource || !(error instanceof Error && "code" in error && error.code === "invalid_response") ||
        !last || !result.finalText || requests >= input.budget.modelRequests) throw error;
  }
  const instructions = input.instructions + "\nCorrect only the final response format. Invalid or missing: " +
    fieldHint(format, value) + ". Return one complete JSON object. No tools. Use only supplied facts and evidence. " +
    "Never invent settings, IDs, results or proof." + (format === "workspace-author"
      ? " If settings are unknown, ask in message and omit proposal." : "");
  const body = guardRequest(input, { ...last, instructions, tools: [], tool_choice: "none" });
  if (Buffer.byteLength(JSON.stringify(body)) > (input.maxRequestBytes ?? 4 * 1024 * 1024) ||
      capacity && estimateInputTokens(body) > Math.min(capacity.maxInputTokens,
        capacity.contextWindowTokens - outputTokenLimit(input) - capacity.safetyTokens)) throw failure("limit");
  if (signal.aborted) throw new AuthorError("cancelled");
  input.onEvent?.(`author:model:${requests + 1}:started`);
  if (signal.aborted) throw new AuthorError("cancelled");
  const raw = await withAbort(input.request(body), signal) as EngineItem;
  if (signal.aborted) throw new AuthorError("cancelled");
  if (!raw || raw.status !== "completed" || raw.error || !Array.isArray(raw.output)) throw failure("invalid_response");
  reportUsage(input, raw);
  const parts: string[] = [];
  for (const item of raw.output) {
    if (item?.type === "reasoning") continue;
    if (item?.type !== "message" || !Array.isArray(item.content)) throw failure("invalid_response");
    for (const part of item.content) {
      if (part?.type !== "output_text" || typeof part.text !== "string") throw failure("invalid_response");
      parts.push(part.text);
    }
  }
  input.onEvent?.(`author:model:${requests + 1}:succeeded`);
  const text = parts.join("\n");
  if (typeof raw.output_text === "string" && parts.length && raw.output_text !== text) throw failure("invalid_response");
  return parse(typeof raw.output_text === "string" ? raw.output_text : text);
}
