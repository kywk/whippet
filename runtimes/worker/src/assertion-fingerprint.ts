import { createHash } from "node:crypto";

/**
 * Shared by the managed Worker and the delegated Bridge executor (AA-10), so both sides name an assertion
 * the same way. The fingerprint covers what is checked, never the outcome: loosening a selector, expected
 * text or path changes it, which is how a repair that lowers an assertion is detected.
 */
export interface AssertionDefinition { op: string; selector?: string | null; text?: string | null; path?: string | null }

function canonical(value: unknown): string {
  if (Array.isArray(value)) return `[${value.map(canonical).join(",")}]`;
  if (value && typeof value === "object") {
    return `{${Object.entries(value).sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0)).map(([k, v]) => `${JSON.stringify(k)}:${canonical(v)}`).join(",")}}`;
  }
  return JSON.stringify(value);
}
export function assertionFingerprint(d: AssertionDefinition): string {
  return "sha256:" + createHash("sha256").update(canonical({ op: d.op, selector: d.selector ?? null, text: d.text ?? null, path: d.path ?? null })).digest("hex");
}
/** Digest of a baseline set, independent of order. */
export function baselineSetDigest(items: { id: string; fingerprint: string }[]): string {
  return "sha256:" + createHash("sha256").update(canonical([...items].sort((x, y) => (x.id < y.id ? -1 : x.id > y.id ? 1 : 0)))).digest("hex");
}
