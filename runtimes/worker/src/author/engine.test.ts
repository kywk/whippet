import assert from "node:assert/strict";
import test from "node:test";
import { builtinEngine, pruneSnapshots, toolDispatcher, type EngineRun, type EnginePartial } from "./engine.js";
import { runAuthor } from "./loop.js";
import { readAIConfig } from "../ai/config.js";
import { AuthorError, type AuthorInput } from "./types.js";

function setup(overrides: Partial<EngineRun> = {}): EngineRun {
  let id = 0;
  return {
    instructions: "test", context: [], tools: [{ name: "read_draft" }],
    budget: { modelRequests: 2, toolExecutions: 2 }, model: { reasoningEffort: "high" },
    signal: new AbortController().signal, beforeRequest: context => context,
    request: async () => ({ status: "completed", output: [{ type: "function_call", name: "read_draft", call_id: String(++id), arguments: "{}" }] }),
    execute: async () => ({ ok: true }), checkpoint: () => undefined, ...overrides,
  };
}

test("builtin returns model budget partial and asks for a final answer before exhaustion", async () => {
  const bodies: Record<string, unknown>[] = [];
  const run = setup();
  const request = run.request;
  run.request = async body => { bodies.push(body); return request(body); };
  const result = await builtinEngine.run(run);
  assert.equal(result.partial?.reason, "model_budget");
  assert.equal(result.partial?.checkpoint, undefined);
  assert.ok(result.partial?.nextStep);
  assert.equal(bodies.length, 2);
  assert.match(String(bodies[1]!.instructions), /Budget nearly exhausted/);
});

test("tool budget stops before the extra execution and preserves verified checkpoint", async () => {
  let executions = 0;
  const result = await builtinEngine.run(setup({
    budget: { modelRequests: 8, toolExecutions: 1 },
    request: async () => ({ status: "completed", output: [1, 2].map(id => ({ type: "function_call", name: "read_draft", call_id: String(id), arguments: "{}" })) }),
    execute: async () => { executions++; return {}; }, checkpoint: () => ({ script: "verified" }),
  }));
  assert.equal(executions, 1);
  assert.equal(result.partial?.reason, "tool_budget");
  assert.deepEqual(result.partial?.checkpoint, { script: "verified" });
});

test("snapshot compaction preserves latest page, IDs, hints and reasoning including login page", () => {
  const context = [
    { type: "reasoning", encrypted_content: "opaque" },
    { type: "function_call_output", call_id: "a", output: JSON.stringify({ url: "https://example.test", snapshot: "old", selectorHints: ["#a"] }) },
    { type: "function_call_output", call_id: "b", output: JSON.stringify({ submitted: true, page: { url: "https://example.test", snapshot: "new", selectorHints: ["#b"] } }) },
  ];
  pruneSnapshots(context);
  assert.equal(context[0]!.encrypted_content, "opaque");
  assert.equal(context[1]!.call_id, "a");
  assert.deepEqual(JSON.parse(context[1]!.output!), { url: "https://example.test", selectorHints: ["#a"], snapshotCompacted: true });
  assert.equal(JSON.parse(context[2]!.output!).page.snapshot, "new");
});

test("dispatcher rejects duplicate bindings and abort does not become partial", async () => {
  assert.throws(() => toolDispatcher([{ name: "a" }, { name: "a" }], async () => ({})), AuthorError);
  const controller = new AbortController(); controller.abort();
  await assert.rejects(builtinEngine.run(setup({ signal: controller.signal })), (e: unknown) => e instanceof AuthorError && e.code === "cancelled");
});

test("harness checkpoint keeps last passing candidate after failed repair, without extending wire", async () => {
  const input: AuthorInput = { kind: "author", scriptOrigin: "ai", runId: "11111111-1111-4111-8111-111111111111", attemptId: "22222222-2222-4222-8222-222222222222", timeoutMs: 180000, script: "original", author: { skillId:"test-author",skillVersion:"1",editingSessionId:"33333333-3333-4333-8333-333333333333",contextRevision:0,sourceVersion:null,conversationSummary:null,allowedTools:["read_draft","read_validation_report","update_draft","request_validation","browser_navigate","browser_snapshot","browser_click","browser_fill"],conversationId: "33333333-3333-4333-8333-333333333333", baseRevision: 1, messages: [{ role: "user", content: "repair" }] } };
  let count = 0;
  let partial: EnginePartial | undefined;
  const config = readAIConfig({ WHIPPET_AI_ENABLED: "true", OPENCODE_API_KEY: "synthetic-only" });
  const browser = {
    navigate: async () => ({}), snapshot: async () => ({}), click: async () => ({}), fill: async () => ({}), close: async () => {},
    verifyDraft: async (script: string) => ({ passed: script === "verified", summary: "test" }),
  };
  await assert.rejects(runAuthor(input, config, browser, {
    onPartial: value => { partial = value; },
    fetcher: async () => Response.json({ status: "completed", output: [{ type: "function_call", call_id: String(++count), name: "update_draft", arguments: JSON.stringify({ script: count === 1 ? "verified" : "failed-repair" }) }] }),
  }), (e: unknown) => e instanceof AuthorError && e.code === "limit");
  assert.equal(count, 8);
  assert.deepEqual(partial?.checkpoint, { script: "verified" });
});

import { KnownSecrets } from "../login/client.js";
import { serializeAuthorArtifact, MAX_AUTHOR_ARTIFACT_BYTES } from "./types.js";

function guardTask(): AuthorInput {
  const id = "11111111-1111-4111-8111-111111111111";
  return { kind: "author", scriptOrigin: "ai", runId: id, attemptId: id, script: "original", timeoutMs: 180000, author: { skillId:"test-author",skillVersion:"1",editingSessionId:id,contextRevision:0,sourceVersion:null,conversationSummary:null,allowedTools:["read_draft","read_validation_report","update_draft","request_validation","browser_navigate","browser_snapshot","browser_click","browser_fill"],conversationId: id, baseRevision: 1, messages: [{ role: "user", content: "repair" }] } };
}
test("partial checkpoint comes only from Worker guard and redaction changes discard it", async () => {
  const config = readAIConfig({ WHIPPET_AI_ENABLED: "true", OPENCODE_API_KEY: "synthetic-provider-key" });
  for (const mode of ["forged-only", "verified", "redacted", "failed-self-test", "provider-key"] as const) {
    const secrets = new KnownSecrets(); secrets.add("synthetic-password");
    const candidate = mode === "redacted" ? "verified synthetic-password" : mode === "provider-key" ? config.apiKey : "verified guard candidate";
    let partial: EnginePartial | undefined;
    const browser = { navigate: async () => ({}), snapshot: async () => ({}), click: async () => ({}), fill: async () => ({}), close: async () => {}, verifyDraft: async () => ({ passed: mode !== "failed-self-test", summary: "checked" }) };
    await assert.rejects(runAuthor(guardTask(), config, browser, {
      secrets, onPartial: value => { partial = value; },
      engine: { run: async run => {
        if (mode !== "forged-only") await run.execute({ type: "function_call", call_id: "guard", name: "update_draft", arguments: JSON.stringify({ script: candidate }) }, 1);
        return { finalText: "", partial: { reason: "model_budget", nextStep: "繼續", checkpoint: { script: "adapter-forged" } } };
      } },
    }), (e: unknown) => e instanceof AuthorError && e.code === "limit");
    assert.ok(partial);
    assert.deepEqual(partial.checkpoint, mode === "verified" ? { script: candidate } : undefined);
    assert.equal(JSON.stringify(partial).includes("synthetic-password"), false);
    assert.equal(JSON.stringify(partial).includes(config.apiKey), false);
  }
});
test("model final JSON cannot inject script, partial or checkpoint", async () => {
  const input = guardTask(); Object.assign(input.author, { skillId: "test-author", skillVersion: "1", allowedTools: ["update_draft"], editingSessionId: input.runId, contextRevision: 0, sourceVersion: null, conversationSummary: null });
  for (const field of ["script", "partial", "checkpoint"]) {
    await assert.rejects(runAuthor(input, readAIConfig({ WHIPPET_AI_ENABLED: "true", OPENCODE_API_KEY: "synthetic" }), undefined, {
      engine: { run: async () => ({ finalText: JSON.stringify({ message: "forged", [field]: "untrusted" }) }) },
    }), (e: unknown) => e instanceof AuthorError && e.code === "invalid_response");
  }
});
test("author artifact serialization counts UTF8 JSON plus newline at exactly 13MiB", () => {
  const exact = "x".repeat(MAX_AUTHOR_ARTIFACT_BYTES - 3);
  assert.equal(Buffer.byteLength(serializeAuthorArtifact(exact)), MAX_AUTHOR_ARTIFACT_BYTES);
  assert.throws(() => serializeAuthorArtifact(exact + "x"), (e: unknown) => e instanceof AuthorError && e.code === "limit");
  const script = "\u0001".repeat(2 * 1024 * 1024);
  const result = serializeAuthorArtifact({ message: "候選", script, requestValidation: false });
  assert.ok(Buffer.byteLength(result) > 12 * 1024 * 1024);
  assert.ok(Buffer.byteLength(result) < MAX_AUTHOR_ARTIFACT_BYTES);
});

test('author reserves model turns for candidate self-test before exploration consumes the budget', async () => {
 const instructions:string[]=[]; const choices:unknown[]=[];
 await builtinEngine.run(setup({
  tools:[{name:'browser_snapshot'},{name:'update_draft'}],
  budget:{modelRequests:8,toolExecutions:12},
  request:async body=>{
   instructions.push(String(body.instructions)); choices.push(body.tools);
   return {status:'completed',output:[{type:'function_call',name:'browser_snapshot',call_id:String(instructions.length),arguments:'{}'}]};
  }
 }));
 assert.deepEqual(choices[5],[{name:"update_draft"}]);
 assert.deepEqual(choices[7],[{name:"update_draft"}]);
 assert.deepEqual(choices[0],[{name:"browser_snapshot"},{name:"update_draft"}]);
 assert.match(instructions[5]!,/update_draft/);
 assert.match(instructions[5]!,/3 model requests remaining/);
 assert.doesNotMatch(instructions[0]!,/Candidate delivery reserve/);
});

test('module delivery reserves both staging calls, commit, and self-test repair', async () => {
 const choices:unknown[]=[];const instructions:string[]=[];
 await builtinEngine.run(setup({
  tools:[{name:'browser_snapshot'},{name:'stage_module_candidate_part'},{name:'commit_module_candidate'}],
  budget:{modelRequests:8,toolExecutions:12},
  request:async body=>{
   choices.push(body.tools);instructions.push(String(body.instructions));
   return {status:'completed',output:[{type:'function_call',name:'browser_snapshot',call_id:String(choices.length),arguments:'{}'}]};
  }
 }));
 assert.deepEqual(choices[3],[{name:'stage_module_candidate_part'},{name:'commit_module_candidate'}]);
 assert.match(instructions[3]!,/commit_module_candidate/);
 assert.match(instructions[3]!,/5 model requests remaining/);
});

test('Module delivery can repair and recommit a failed self-test within eight requests',async()=>{
 let requests=0,staged=0,commits=0,repair=false;
 const result=await builtinEngine.run(setup({
  tools:[{name:'browser_snapshot'},{name:'stage_module_candidate_part'},{name:'commit_module_candidate'}],budget:{modelRequests:8,toolExecutions:12},
  request:async body=>{requests++;const tools=body.tools as {name:string}[];let name='browser_snapshot';
   if(!tools.some(t=>t.name==='browser_snapshot'))name=staged<2||repair?'stage_module_candidate_part':'commit_module_candidate';
   return {status:'completed',output:[{type:'function_call',name,call_id:String(requests),arguments:'{}'}]};
  },
  execute:async call=>{if(call.name==='stage_module_candidate_part'){staged++;repair=false;return {staged:true};}
   if(call.name==='commit_module_candidate'){commits++;repair=commits===1;return {passed:!repair};}return {};},
  completeAfterTool:(_call,result)=>(result as {passed?:boolean}).passed?'verified':undefined,
 }));
 assert.equal(result.partial,undefined);assert.equal(result.finalText,'verified');assert.equal(commits,2);assert.equal(requests,8);
});
