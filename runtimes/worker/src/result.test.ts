import { failureClass, RepairGuard, repairCandidate } from "./repair.js";
import assert from "node:assert/strict";
import test from "node:test";
import { decideResult, type Evidence } from "./result.js";

const passing: Evidence = {
  exitCode: 0, cancelled: false, watchdogExpired: false, reportReady: true,
  json: { stats: { expected: 1, unexpected: 0 }, errors: [] },
  summary: { status: "passed", passed: 1, failed: 0, timedOut: 0, interrupted: 0, errors: [] },
};

test("success requires a real passing run, both reports and zero exit code", () => {
  assert.equal(decideResult(passing).status, "succeeded");
  assert.equal(decideResult({ ...passing, reportReady: false }).status, "failed");
  assert.equal(decideResult({ ...passing, json: undefined }).status, "failed");
  assert.equal(decideResult({ ...passing, exitCode: 1 }).status, "failed");
  assert.equal(decideResult({ ...passing, summary: { ...passing.summary!, passed: 0 } }).status, "failed");
  assert.equal(decideResult({ ...passing, summary: { ...passing.summary!, failed: 1 } }).status, "failed");
});

test("assertion failure, timeout and cancellation never become success", () => {
  assert.equal(decideResult({ ...passing, json: { stats: { expected: 0, unexpected: 1 }, errors: [] } }).status, "failed");
  assert.equal(decideResult({ ...passing, watchdogExpired: true }).status, "timed_out");
  assert.equal(decideResult({ ...passing, cancelled: true }).status, "cancelled");
});


test("failure priority and exact repair replay", () => {
  const proof = "selector button a save";
  const wait = "locator.click: Timeout waiting for locator('button[data-testid=save]')";
  for (const [error, reason] of [
    ["401 Expected: " + wait, "auth"], ["403", "auth"], ["Expected: 5 Received: 4 " + wait, "business"],
    ["browserType.launch", "environment"], ["ECONNRESET", "network"], ["SyntaxError: Unexpected token", "syntax"],
    ["ECONNRESET " + wait, "unknown"], ["unclassified", "unknown"], [wait, proof],
  ] as const) assert.equal(failureClass([error], proof), reason);
  assert.equal(failureClass([wait]), "unknown");
  const source = "await page.locator('button[data-testid=save]').click(); await expect(total).toBe(5);";
  const next = source.replace("button[", "a[");
  const failure = decideResult({...passing, script: source, exitCode: 1,
    summary: {...passing.summary!, status: "failed", passed: 0, failed: 1, errors: [wait], selectorProof: proof}});
  assert.equal(failure.error, "[wp09 selector button a save] Playwright exit=1: " + wait);
  const guard = new RepairGuard(source, {status: "failed", error: "reserved " + failure.error});
  for (const bad of [next.replace("5","4"), next.split(";")[1]!, next.replace("click()", "click().catch(()=>{})")])
    assert.equal(guard.allow(bad), false);
  assert.ok(guard.allow(next));
  assert.equal(guard.allow(next), false);
  const local = new RepairGuard("");
  local.failed(source, proof);
  assert.ok(local.allow(next));
  local.failed(next, "selector a button save");
  assert.ok(local.allow(source));
  local.failed(source, proof);
  assert.equal(local.allow(next), false);
  assert.equal(repairCandidate(source.replace("page.", "page.."), "syntax"), source);
});
