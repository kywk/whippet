import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { readFileSync } from "node:fs";
import { PassThrough } from "node:stream";
import test from "node:test";
import { readAIConfig } from "../ai/config.js";
import { CUSTOM_REPORT_TOOLS, type AuthorCustomReport } from "./custom-report.js";
import { HarnessClient } from "./harness.js";
import { runAuthor } from "./loop.js";
import { loadToolRegistry, sha256 } from "./registry.js";
import { call, envelope, text } from "./test-support/fixture.js";
import { explorationBrowser } from "./tools.js";
import { validateAuthorInput, type AuthorInput } from "./types.js";

const draftRevision = 3;
const settings = { schemaVersion: 1, items: [{ id: "total", stepId: "submit-order", timing: "after", title: "訂單金額", capture: "element", target: "#receipt", highlight: "#total" }] } as const;
const script = `import { test, expect } from '@playwright/test';
import { reportStep } from 'whippet/report';
test('order', async ({ page }) => {
  await page.setContent('<section id="receipt"><div id="total">42</div></section>');
  const total = await reportStep(page, 'submit-order', async () => {
    await expect(page.locator('#total')).toHaveText('42', { timeout: 500 });
    return await page.locator('#total').textContent();
  });
  expect(total).toBe('42');
});`;

function authorInput(): AuthorInput {
  const root = new URL("../../skills/test-author/", import.meta.url);
  const bytes = readFileSync(new URL("manifest.json", root));
  const manifest = JSON.parse(bytes.toString());
  const registry = loadToolRegistry();
  const customReport: AuthorCustomReport = {
    draftRevision, stateRevision: 7, validationReady: true, behaviorConfirmed: true, decision: "configure",
    previewRequestId: randomUUID(),
  };
  return { kind: "author", scriptOrigin: "ai", runId: randomUUID(), attemptId: randomUUID(), script, timeoutMs: 30000, author: {
    conversationId: randomUUID(), editingSessionId: randomUUID(), contextRevision: 1, baseRevision: draftRevision,
    skillId: "test-author", skillVersion: "1", sourceVersion: null, conversationSummary: null,
    messages: [{ role: "user", content: "請依照已確認的選項試跑客製報告" }], customReport,
    allowedTools: [...CUSTOM_REPORT_TOOLS], budget: manifest.budget, model: manifest.model,
    skills: [{ id: manifest.id, version: manifest.version, manifestSha256: sha256(bytes), sha256: sha256(readFileSync(new URL("SKILL.md", root))),
      referenceHashes: Object.fromEntries(manifest.references.map((ref: { id: string; sha256: string }) => [ref.id, ref.sha256])) }],
    toolRegistryVersion: registry.version, toolRegistrySha256: registry.sha256,
  } };
}

test("CR2 author snapshot matches its primary skill and current draft", () => {
  const input = authorInput();
  assert.equal(validateAuthorInput(input), input);
  const original = input.author.customReport!;
  for (const customReport of [undefined, null, { ...original, draftRevision: draftRevision - 1 },
    { ...original, stateRevision: -1 }, { ...original, candidate: { ...settings, schemaVersion: 2 } },
    { ...original, previewRequestId: "not-an-id" }, { ...original, authorizedBy: "model" }]) {
    assert.throws(() => validateAuthorInput({ ...input, author: { ...input.author, customReport } }), { code: "invalid_input" });
  }
  assert.throws(() => validateAuthorInput({ ...input, author: { ...input.author, skillId: "module-authoring" } }), { code: "invalid_input" });
});

for (const engine of ["builtin", "pi", "vercel"] as const) test(`CR2 ${engine} forwards proposals and handles a refused preview over the Harness`, async () => {
  const input = validateAuthorInput(authorInput());
  const state = input.author.customReport!;
  const preview = { id: randomUUID(), draftRevision, evidenceRunId: randomUUID(), settings, status: "ready", runStatus: "succeeded" };
  const confirmedRequest = { stateRevision: state.stateRevision, requestId: state.previewRequestId };
  const refusedRequest = { ...confirmedRequest, requestId: randomUUID() };
  const proposal = { stateRevision: state.stateRevision, settings };
  const calls = [
    call("propose_custom_report", "propose", proposal),
    call("request_custom_report_preview", "refused", refusedRequest),
    call("request_custom_report_preview", "authorized", confirmedRequest),
    call("read_custom_report_preview", "read", { previewId: preview.id }),
  ];
  const read = new PassThrough(), write = new PassThrough();
  const harness = new HarnessClient(input, { read, write });
  const forwarded: Record<string, unknown>[] = [];
  write.on("data", chunk => {
    const frame = JSON.parse(chunk.toString());
    forwarded.push(frame);
    const header = { kind: "tool_response", requestId: frame.requestId, attemptId: frame.attemptId };
    const reply = frame.name === "propose_custom_report" ? { result: { ...state, candidate: settings } } :
      frame.arguments.requestId === refusedRequest.requestId ? { error: "tool_unavailable" } : { result: preview };
    read.write(JSON.stringify({ ...header, ...reply }) + "\n");
  });
  const config = readAIConfig({ WHIPPET_AI_ENABLED: "true", WHIPPET_AI_ENGINE: engine, OPENCODE_API_KEY: "synthetic-cr2-never-live" });
  const bodies: Record<string, any>[] = [];
  try {
    const result = await runAuthor(input, config, undefined, { harness, fetcher: async (_url, init) => {
      bodies.push(JSON.parse(String(init?.body)));
      return Response.json(envelope([calls[bodies.length - 1] ?? text('{"message":"預覽已可開啟"}')]));
    } });
    assert.equal(result.message, "預覽已可開啟");
    assert.equal(result.requestValidation, false);
    assert.deepEqual(forwarded.map(frame => frame.name), calls.map(call => call.name));
    assert.deepEqual(forwarded.map(frame => frame.arguments), calls.map(call => JSON.parse(call.arguments)));
    assert.ok(forwarded.every(frame => frame.attemptId === input.attemptId));
    assert.equal(new Set(forwarded.map(frame => frame.requestId)).size, 4);
    const first = bodies[0]!;
    assert.deepEqual(first.tools.map((tool: { name: string }) => tool.name).sort(), [...CUSTOM_REPORT_TOOLS].sort());
    assert.equal(first.tools.find((tool: { name: string }) => tool.name === "propose_custom_report").strict, false);
    assert.match(first.instructions, /validationReady.*behaviorConfirmed/);
    assert.match(first.instructions, /whippet\/report/);
    assert.match(JSON.stringify(first.input), new RegExp(state.previewRequestId!));
    assert.match(JSON.stringify(bodies[2]!.input), /tool_failed/);
    assert.match(JSON.stringify(bodies.at(-1)!.input), new RegExp(preview.evidenceRunId));
  } finally {
    harness.close();
    read.destroy();
    write.destroy();
  }
});

test("CR2 author self-test runs reportStep callbacks and preserves assertion failures", {
  skip: process.env.WHIPPET_CUSTOM_REPORT_BROWSER_TEST !== "1", timeout: 35000,
}, async () => {
  const browser = explorationBrowser(process.env);
  try {
    assert.ok(browser.verifyDraft);
    assert.equal((await browser.verifyDraft(script)).passed, true);
    const failed = await browser.verifyDraft(script.replace("toHaveText('42'", "toHaveText('99'"));
    assert.equal(failed.passed, false);
    assert.match(failed.error ?? "", /Expected[\s\S]*99/);
  } finally { await browser.close(); }
});
