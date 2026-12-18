import assert from "node:assert/strict";
import test from "node:test";
import { assertionFingerprint, baselineSetDigest } from "./assertion-fingerprint.js";

test("fingerprint covers what is checked and ignores key order", () => {
  const a = assertionFingerprint({ op: "expectText", selector: "#total", text: "$10" });
  assert.equal(a, assertionFingerprint({ text: "$10", selector: "#total", op: "expectText" }));
  assert.notEqual(a, assertionFingerprint({ op: "expectText", selector: "#total", text: "$1" }));
  assert.notEqual(a, assertionFingerprint({ op: "expectVisible", selector: "#total" }));
});
test("baseline digest is order independent and changes when an item is dropped", () => {
  const x = { id: "a", fingerprint: "sha256:1" }, y = { id: "b", fingerprint: "sha256:2" };
  assert.equal(baselineSetDigest([x, y]), baselineSetDigest([y, x]));
  assert.notEqual(baselineSetDigest([x, y]), baselineSetDigest([x]));
});
