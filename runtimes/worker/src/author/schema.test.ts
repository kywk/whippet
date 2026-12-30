import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import { assertSchema, matchesSchema, type JsonSchema } from "./schema.js";

// The Server and Manager run the same cases against their own validators.
const { cases } = JSON.parse(readFileSync(new URL("../../../../contracts/testdata/tool-schema.json", import.meta.url), "utf8")) as {
  cases: { name: string; schema: JsonSchema; accept: unknown[]; reject: unknown[] }[];
};
for (const { name, schema, accept, reject } of cases) test(`shared schema cases: ${name}`, () => {
  assertSchema(schema);
  for (const value of accept) assert.equal(matchesSchema(schema, value), true, JSON.stringify(value));
  for (const value of reject) assert.equal(matchesSchema(schema, value), false, JSON.stringify(value));
});
