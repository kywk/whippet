import { createHash, randomUUID } from "node:crypto";
import type { Readable, Writable } from "node:stream";
import { attemptIO, MAX_GATEWAY_FRAME } from "../attempt-io.js";
import { AuthorError } from "./types.js";

type Wire = Record<string, unknown>;

function record(value: unknown): Wire {
  if (!value || typeof value !== "object" || Array.isArray(value)) throw new AuthorError("invalid_response");
  return value as Wire;
}

function textContent(value: unknown): string {
  if (typeof value === "string") return value;
  if (!Array.isArray(value)) throw new AuthorError("invalid_input");
  return value.map(part => {
    const p = record(part);
    if ((p.type !== "input_text" && p.type !== "output_text") || typeof p.text !== "string") throw new AuthorError("invalid_input");
    return p.text;
  }).join("\n");
}

type ChatMessage = { role: string; content?: string | null; tool_call_id?: string; tool_calls?: ChatToolCall[] };
type ChatToolCall = { id: string; type: "function"; function: { name: string; arguments: string } };

// Convert the engine's guarded Responses transcript at the local relay. Only
// function tools and text leave Whippet. Gateway picks the provider and model.
export function gatewayChatRequest(body: Wire): Wire {
  if (!Array.isArray(body.input) || typeof body.instructions !== "string" ||
      typeof body.max_output_tokens !== "number" || body.stream !== false) throw new AuthorError("invalid_input");
  const messages: ChatMessage[] = [{ role: "system", content: body.instructions }];
  const calls = new Set<string>();
  for (const entry of body.input) {
    const item = record(entry);
    if (item.type === "reasoning") continue;
    if (item.type === "function_call") {
      if (typeof item.call_id !== "string" || typeof item.name !== "string" || typeof item.arguments !== "string" || calls.has(item.call_id))
        throw new AuthorError("invalid_input");
      calls.add(item.call_id);
      let assistant = messages.at(-1);
      if (assistant?.role !== "assistant") {
        assistant = { role: "assistant", content: null };
        messages.push(assistant);
      }
      (assistant.tool_calls ??= []).push({ id: item.call_id, type: "function", function: { name: item.name, arguments: item.arguments } });
    } else if (item.type === "function_call_output") {
      if (typeof item.call_id !== "string" || !calls.has(item.call_id) || typeof item.output !== "string") throw new AuthorError("invalid_input");
      messages.push({ role: "tool", tool_call_id: item.call_id, content: item.output });
    } else {
      if ((item.type !== undefined && item.type !== "message") || (item.role !== "user" && item.role !== "assistant")) throw new AuthorError("invalid_input");
      messages.push({ role: item.role, content: textContent(item.content) });
    }
  }
  const tools = Array.isArray(body.tools) ? body.tools.map(tool => {
    const f = record(tool);
    if (f.type !== "function" || typeof f.name !== "string") throw new AuthorError("invalid_input");
    return { type: "function", function: { name: f.name, description: f.description, parameters: f.parameters } };
  }) : [];
  const reasoning = record(body.reasoning);
  return {
    messages, stream: false, store: false, max_completion_tokens: body.max_output_tokens,
    ...(typeof reasoning.effort === "string" ? { reasoning_effort: reasoning.effort } : {}),
    ...(tools.length ? { tools, parallel_tool_calls: false } : {}),
  };
}

export function gatewayResponsesEnvelope(value: unknown): Wire {
  const completion = record(value);
  if (typeof completion.id !== "string" || typeof completion.model !== "string" ||
      !Array.isArray(completion.choices) || completion.choices.length !== 1) throw new AuthorError("invalid_response");
  const choice = record(completion.choices[0]);
  const message = record(choice.message);
  const incomplete = choice.finish_reason === "length" ? "max_output_tokens" : choice.finish_reason === "content_filter" ? "content_filter" : null;
  if (!incomplete && choice.finish_reason !== "stop" && choice.finish_reason !== "tool_calls") throw new AuthorError("invalid_response");
  if (message.content !== null && message.content !== undefined && typeof message.content !== "string") throw new AuthorError("invalid_response");
  const output: Wire[] = [];
  if (message.content) output.push({
    type: "message", id: "msg_" + completion.id, status: "completed", role: "assistant",
    content: [{ type: "output_text", text: message.content, annotations: [] }],
  });
  if (!incomplete && message.tool_calls !== undefined && message.tool_calls !== null) {
    if (!Array.isArray(message.tool_calls)) throw new AuthorError("invalid_response");
    for (const entry of message.tool_calls) {
      const call = record(entry);
      const fn = record(call.function);
      if (call.type !== "function" || typeof call.id !== "string" || typeof fn.name !== "string" || typeof fn.arguments !== "string") throw new AuthorError("invalid_response");
      output.push({ type: "function_call", id: "fc_" + call.id, status: "completed", call_id: call.id, name: fn.name, arguments: fn.arguments });
    }
  }
  const usage = completion.usage ? record(completion.usage) : {};
  const tokenCount = (n: unknown) => typeof n === "number" && Number.isSafeInteger(n) && n >= 0 ? n : 0;
  return {
    id: completion.id, object: "response", model: completion.model, created_at: tokenCount(completion.created), output,
    status: incomplete ? "incomplete" : "completed", incomplete_details: incomplete ? { reason: incomplete } : null,
    usage: {
      input_tokens: tokenCount(usage.prompt_tokens), output_tokens: tokenCount(usage.completion_tokens),
      total_tokens: tokenCount(usage.total_tokens), input_tokens_details: { cached_tokens: 0 }, output_tokens_details: { reasoning_tokens: 0 },
    },
  };
}

export class GatewayAuthorTransport {
  private readonly io: ReturnType<typeof attemptIO>;
  private readonly unsubscribe: () => void;
  private pending?: { id: string; settle(value?: unknown): void };
  private closed = false;

  constructor(private readonly attemptId: string, io?: {read: Readable; write: Writable}) {
    this.io = attemptIO(io);
    this.unsubscribe = this.io.subscribe("gateway_response", frame => {
      if (this.pending && frame.attemptId === this.attemptId && frame.requestId === this.pending.id) this.pending.settle(frame.result);
    }, () => this.pending?.settle());
  }

  private request(kind: string, fields: Wire, signal?: AbortSignal | null): Promise<unknown> {
    if (this.closed || this.pending || signal?.aborted) return Promise.reject(new AuthorError("cancelled"));
    const id = randomUUID();
    return new Promise((resolve, reject) => {
      const fail = () => this.pending?.settle();
      this.pending = { id, settle: value => {
        this.pending = undefined;
        clearTimeout(timer);
        signal?.removeEventListener("abort", fail);
        if (value === undefined) reject(new AuthorError(signal?.aborted ? "cancelled" : "tool_failed"));
        else resolve(value);
      } };
      const timer = setTimeout(fail, 75_000);
      signal?.addEventListener("abort", fail, { once: true });
      this.io.send({ kind, requestId: id, attemptId: this.attemptId, ...fields }, fail);
    });
  }

  fetch: typeof fetch = async (_url, init) => {
    if (init?.method !== "POST" || typeof init.body !== "string") throw new AuthorError("invalid_input");
    const request = gatewayChatRequest(record(JSON.parse(init.body)));
    if (Buffer.byteLength(JSON.stringify(request)) > MAX_GATEWAY_FRAME - 1024) throw new AuthorError("limit");
    const response = await this.request("gateway_model_request", { request }, init.signal);
    return Response.json(gatewayResponsesEnvelope(response));
  };

  authorize = async (name: string, args: Record<string, unknown>, signal: AbortSignal): Promise<void> => {
    const digest = createHash("sha256").update(JSON.stringify(args)).digest("hex");
    const result = record(await this.request("gateway_tool_request", { name, digest }, signal));
    if (result.authorized !== true) throw new AuthorError("tool_failed");
  };

  close(): void {
    this.closed = true;
    this.pending?.settle();
    this.unsubscribe();
  }
}
