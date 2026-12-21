import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtemp, readdir, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { PassThrough } from "node:stream";
import { awaitClaim } from "./blank.js";

test("blank author accepts only one activation byte and releases stdin", async t => {
  const dir = await mkdtemp(join(tmpdir(), "blank-"));
  t.after(() => rm(dir, { recursive: true, force: true }));
  const input = new PassThrough();
  const stop = new AbortController();
  const ready = awaitClaim(dir, input, stop.signal);
  input.write(Buffer.from([1]));
  await ready;
  assert.equal(input.listenerCount("data"), 0);
  assert.deepEqual(await readdir(dir), [".blank-ready"]);
  await writeFile(join(dir, "input.json"), "previous");
  await assert.rejects(awaitClaim(dir, input, stop.signal), /dirty/);
});

for (const mode of ["cancel", "invalid", "eof"]) {
  test("blank author rejects " + mode, async t => {
    const dir = await mkdtemp(join(tmpdir(), "blank-"));
    t.after(() => rm(dir, { recursive: true, force: true }));
    const input = new PassThrough();
    const stop = new AbortController();
    const ready = awaitClaim(dir, input, stop.signal);
    if (mode === "cancel") stop.abort();
    else if (mode === "invalid") input.write(Buffer.from([1, 1]));
    else input.end();
    await assert.rejects(ready);
    assert.equal(input.listenerCount("data"), 0);
  });
}
