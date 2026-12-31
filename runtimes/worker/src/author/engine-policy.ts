import type { EngineItem, EngineResult, EngineRun, EnginePartial } from "./engine.js";
import { AuthorError } from "./types.js";
import type { ModelRequestFailureStage } from "./module-diagnostics.js";
import { workerNotice } from "./notices.js";

// Only structural values enter diagnostics, never provider text. A truncation
// classification alone does not authorize recovery (error/checkpoint still gate it).
export function modelResponseFailureStage(raw: unknown): ModelRequestFailureStage {
  if (!raw || typeof raw !== "object" || Array.isArray(raw) || (raw as EngineItem).status !== "incomplete") return "ENVELOPE_INVALID";
  const details = (raw as EngineItem).incomplete_details;
  const reason = details && typeof details === "object" && !Array.isArray(details) ? (details as EngineItem).reason : undefined;
  return reason === "max_output_tokens" ? "INCOMPLETE_MAX_OUTPUT_TOKENS" : reason === "content_filter" ? "INCOMPLETE_CONTENT_FILTER" : "INCOMPLETE_UNKNOWN";
}

export function reportUsage(input: EngineRun, raw: EngineItem) {
  const usage = raw.usage as EngineItem | undefined;
  if (usage && [usage.input_tokens, usage.output_tokens].every(n => Number.isSafeInteger(n) && Number(n) >= 0))
    input.onEvent?.(`author:usage:${usage.input_tokens}:${usage.output_tokens}`);
}

type ResponseToolCall = EngineItem & { name: string; call_id: string; arguments: string };

// Check identities across the entire response before dispatching any calls.
export function responseToolCalls(output: EngineItem[], seen: ReadonlySet<string>): ResponseToolCall[] {
  const batch = new Set<string>();
  const calls: ResponseToolCall[] = [];
  for (const item of output) {
    if (item.type !== "function_call") continue;
    const { call_id, name, arguments: args } = item;
    if (typeof call_id !== "string" || !call_id || seen.has(call_id) || batch.has(call_id) ||
        typeof name !== "string" || typeof args !== "string") throw new AuthorError("invalid_response");
    batch.add(call_id);
    calls.push(item as ResponseToolCall);
  }
  return calls;
}

export function outputTokenLimit(input: EngineRun): number {
  const budget = input.budget, limit = budget.maxOutputTokens === undefined ? 8192 : budget.maxOutputTokens;
  if (!Number.isSafeInteger(budget.modelRequests) || budget.modelRequests < 1 || !Number.isSafeInteger(budget.toolExecutions) || budget.toolExecutions < 0 ||
      !Number.isSafeInteger(limit) || limit < 1 || limit > 16384) throw new AuthorError("invalid_input");
  return limit;
}

// All engines use the same delivery reserve, without increasing total budgets.
export function requestSettings(input: EngineRun, request: number, count: number) {
  const { budget } = input;
  const finish = request === budget.modelRequests - 1 || budget.toolExecutions - count <= 2;
  const remaining = budget.modelRequests - request;
  const delivery = input.tools.some(tool => tool.name === "update_draft") ? "update_draft" :
    input.tools.some(tool => tool.name === "propose_plan") ? "propose_plan" :
    input.tools.some(tool => tool.name === "edit_module_candidate") ? "edit_module_candidate" :
    input.tools.some(tool => tool.name === "commit_module_candidate") ? "commit_module_candidate" : undefined;
  const deliveryTurns = delivery === "commit_module_candidate" ? 5 : 3;
  const deliveryTools = delivery === "commit_module_candidate" || delivery === "edit_module_candidate" ? ["stage_module_candidate_part", "commit_module_candidate", "edit_module_candidate", "read_module_candidate_part", "read_author_snapshot"] : [delivery, "read_author_snapshot"];
  const reserve = delivery && remaining <= deliveryTurns
    ? `\nCandidate delivery reserve: ${remaining} model requests remaining, ${budget.toolExecutions - count} tool executions remaining. ${delivery === "commit_module_candidate" ? "Stage script and harness with stage_module_candidate_part, then call commit_module_candidate; reserve two turns to stage a self-test repair and commit it again. " : ""}Use ${delivery} now when the collected evidence is sufficient. Preserve every requested assertion. Reserve the following turns for inspecting self-test feedback and repairing the candidate. Do not repeat exploration already covered by tool results. If essential evidence is missing, obtain only that evidence; never invent it or claim unverified success.` : "";
  return {
    instructions: input.instructions + reserve + (finish ? "\nBudget nearly exhausted: finish now with the verified candidate and explain remaining next steps. Do not start new exploration." : ""),
    tools: delivery && remaining <= deliveryTurns && !input.checkpoint() ? input.tools.filter(tool => deliveryTools.includes(tool.name)) : input.tools,
  };
}

export function partialResult(input: EngineRun, reason: EnginePartial["reason"]): EngineResult {
  const checkpoint = input.checkpoint();
  const nextStep = reason === "context_capacity"
    ? workerNotice("worker_next_reduce_input")
    : reason === "output_truncated"
      ? workerNotice("worker_next_reduce_output")
      : input.pendingWork?.() ?? (checkpoint
        ? workerNotice("worker_next_check_candidate")
        : input.tools.some(tool => tool.name === "update_draft")
          ? workerNotice("worker_next_try_candidate")
          : workerNotice("worker_next_no_candidate"));
  return { finalText: "", partial: { reason, nextStep, ...(checkpoint ? { checkpoint } : {}) } };
}

// A final whole-body hook has a distinct shape from the context hook.
export function guardRequest(input: EngineRun, body: EngineItem): EngineItem {
  const clean = input.prepareRequest ? input.prepareRequest(body) : body;
  if (!clean || typeof clean !== "object" || Array.isArray(clean)) throw new AuthorError("invalid_input");
  return clean;
}

export async function withAbort<T>(operation: Promise<T>, signal: AbortSignal): Promise<T> {
  if (signal.aborted) throw new AuthorError("cancelled");
  let abort = () => {};
  try {
    return await Promise.race([operation, new Promise<never>((_resolve, reject) => {
      abort = () => reject(new AuthorError("cancelled"));
      signal.addEventListener("abort", abort, { once: true });
      if (signal.aborted) abort();
    })]);
  } finally { signal.removeEventListener("abort", abort); }
}
