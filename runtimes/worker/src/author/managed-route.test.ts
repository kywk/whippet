import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { PassThrough } from "node:stream";
import { runAuthor } from "./loop.js";
import { loadToolRegistry, sha256 } from "./registry.js";
import { validateAuthorInput, type AuthorInput } from "./types.js";
import { managedModelConfig, runtimeDigest, type AuthorRuntime } from "./runtime.js";
import { GatewayAuthorTransport } from "./gateway-transport.js";
import { assertManagedRoute } from "./managed-route.js";

const golden: AuthorRuntime = JSON.parse(readFileSync(new URL("../../../../contracts/testdata/agent-runtime.json", import.meta.url), "utf8"));
const SOURCE_ID = "5b0f1d52-6f55-4c53-9a1e-0d1f7f0c2a11";

function signed(engine: AuthorRuntime["engine"]): AuthorRuntime {
  const r = { ...golden, engine, profileId: engine }; return { ...r, sha256: runtimeDigest(r) };
}

// Same shape the Server freezes for a direct source: companyAgent carries only
// the source id and engine, with no instructions, and the relay flag is set.
function managedTask(engine: AuthorRuntime["engine"]): AuthorInput {
  const id = "11111111-1111-4111-8111-111111111111", registry = loadToolRegistry();
  const root = new URL("../../skills/test-author/", import.meta.url), bytes = readFileSync(new URL("manifest.json", root)), manifest = JSON.parse(bytes.toString());
  return { kind: "author", scriptOrigin: "ai", runId: id, attemptId: id, script: "", timeoutMs: 180000, workspaceId: id, testId: id, agentGateway: true, author: {
    conversationId: id, baseRevision: 1, messages: [{ role: "user", content: "說明目前測試" }], skillId: "test-author", skillVersion: "1",
    editingSessionId: id, contextRevision: 0, sourceVersion: null, conversationSummary: null, allowedTools: ["read_draft"],
    skills: [{ id: "test-author", version: "1", sha256: sha256(readFileSync(new URL("SKILL.md", root))), manifestSha256: sha256(bytes), referenceHashes: Object.fromEntries(manifest.references.map((r: { id: string; sha256: string }) => [r.id, r.sha256])) }],
    budget: manifest.budget, model: manifest.model, toolRegistryVersion: registry.version, toolRegistrySha256: registry.sha256, runtime: signed(engine),
    companyAgent: { id: SOURCE_ID, harness: engine, domainInstructions: "" },
  } };
}

test("managed route needs the relay flag, no provider credential and a pinned matching engine", () => {
  const ok = managedTask("vercel");
  assertManagedRoute(ok, true);
  assert.throws(() => assertManagedRoute(ok, false), { code: "security_unavailable" });
  const noFlag = managedTask("pi"); delete noFlag.agentGateway;
  assert.throws(() => assertManagedRoute(noFlag, true), { code: "security_unavailable" });
  const keyed = managedTask("builtin"); keyed.modelCredential = { keyId: "k" } as never;
  assert.throws(() => assertManagedRoute(keyed, true), { code: "security_unavailable" });
  const drift = managedTask("pi"); drift.author.companyAgent!.harness = "builtin";
  assert.throws(() => assertManagedRoute(drift, true), { code: "security_unavailable" });
  const unpinned = managedTask("pi"); delete unpinned.author.companyAgent;
  assert.throws(() => assertManagedRoute(unpinned, true), { code: "security_unavailable" });
});

for (const engine of ["builtin", "vercel", "pi"] as const) test(`managed direct source respects the ${engine} Harness`, async () => {
  const input = managedTask(engine);
  // The Worker accepts the exact JSON the Server writes into input.json.
  validateAuthorInput(JSON.parse(JSON.stringify(input)));
  assertManagedRoute(input, true);
  const config = managedModelConfig(input.author.runtime!, "whippet-gateway-transport");
  for (const name of ["read_draft", "read_validation_report"]) {
    const read = new PassThrough(), write = new PassThrough();
    const transport = new GatewayAuthorTransport(input.attemptId, { read, write });
    const requests: any[] = [], grants: string[] = [];
    write.on("data", chunk => {
      const frame = JSON.parse(chunk.toString());
      let result: Record<string, unknown>;
      if (frame.kind === "gateway_tool_request") { grants.push(frame.name); result = { authorized: true }; }
      else {
        requests.push(frame.request);
        const first = requests.length === 1;
        result = { id: `m_${requests.length}`, model: "any", created: 1, usage: { prompt_tokens: 9, completion_tokens: 3, total_tokens: 12 },
          choices: [{ finish_reason: first ? "tool_calls" : "stop", message: first
            ? { role: "assistant", content: null, tool_calls: [{ id: "call_1", type: "function", function: { name, arguments: "{}" } }] }
            : { role: "assistant", content: '{"message":"完成"}' } }] };
      }
      read.write(JSON.stringify({ kind: "gateway_response", requestId: frame.requestId, attemptId: frame.attemptId, result }) + "\n");
    });
    try {
      const run = runAuthor(input, config, undefined, { fetcher: transport.fetch, authorizeTool: transport.authorize });
      const allowed = name === "read_draft";
      if (allowed || engine === "builtin") assert.equal((await run).message, "完成");
      else await assert.rejects(run, { code: "invalid_response" });
      // Allowed tool: one grant. Tool outside the task's list: never granted.
      assert.deepEqual(grants, allowed ? ["read_draft"] : []);
      assert.deepEqual(requests[0].tools.map((t: any) => t.function.name), ["read_draft"]);
      // Only the transport placeholder reaches the wire; no provider key or Corgi material.
      assert.doesNotMatch(JSON.stringify(requests), /sk-|apiKey|Bearer|corgi/i);
    } finally { transport.close(); read.destroy(); write.destroy(); }
  }
});
