import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";
import { workerNotice, workerNotices } from "./notices.js";
import { authorStage } from "./stage.js";
import type { AuthorInput } from "./types.js";

test("fixed sentences match the ones the Server names by code", async () => {
  const shared = JSON.parse(await readFile(new URL("../../../../contracts/testdata/worker-notices.json", import.meta.url), "utf8"));
  assert.deepEqual(workerNotices, shared);
  assert.equal(workerNotice("worker_model_requests_used", { used: 3, limit: 20 }), "本輪模型請求 3/20。");
});

test("the interface's repair prompts classify the same in every language", async () => {
  const shared: Record<string, { validation: string; plan: string }> = JSON.parse(await readFile(new URL("../../../../contracts/testdata/repair-prompts.json", import.meta.url), "utf8"));
  const stage = (content: string) => authorStage({ author: { skillId: "test-author", messages: [{ role: "user", content }] } } as AuthorInput);
  for (const [tag, prompts] of Object.entries(shared)) {
    assert.equal(stage(prompts.validation), "author", tag);
    assert.equal(stage(prompts.plan), "classify", tag);
  }
});
