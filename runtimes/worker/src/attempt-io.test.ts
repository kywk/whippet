import assert from "node:assert/strict";
import { PassThrough } from "node:stream";
import test from "node:test";
import { attemptIO, MAX_ATTEMPT_FRAME } from "./attempt-io.js";

test("attempt stdin joins fragments only at a newline and preserves adjacent frames", (t) => {
  const read = new PassThrough(), write = new PassThrough();
  const transport = attemptIO({ read, write });
  const histories: unknown[] = [];
  const stop = transport.subscribe("history_response", frame => histories.push(frame.history), () => assert.fail("transport closed"));
  t.after(() => { stop(); read.destroy(); write.destroy(); });

  const first = Buffer.from('{"kind":"history_response","history":"繁體"}');
  const split = first.indexOf("繁") + 1;
  const concat = t.mock.method(Buffer, "concat");
  read.write(first.subarray(0, split));
  read.write(first.subarray(split));
  assert.deepEqual(histories, []);
  assert.equal(concat.mock.callCount(), 0);

  read.write('\n{"kind":"history_response","history":"下一行"}\n{"kind":"history_response","history":"');
  assert.deepEqual(histories, ["繁體", "下一行"]);
  assert.equal(concat.mock.callCount(), 1);

  read.write('尾端"}\n');
  assert.deepEqual(histories, ["繁體", "下一行", "尾端"]);
  assert.equal(concat.mock.callCount(), 2);
});

test("attempt stdin includes the newline in the cumulative frame limit", (t) => {
  const read = new PassThrough(), write = new PassThrough();
  const transport = attemptIO({ read, write });
  let delivered = 0, failures = 0;
  transport.subscribe("history_response", () => { delivered++; }, () => { failures++; });
  t.after(() => { read.destroy(); write.destroy(); });

  const payload = Buffer.from('{"kind":"history_response"}'.padEnd(MAX_ATTEMPT_FRAME - 1));
  read.write(payload.subarray(0, 32));
  read.write(payload.subarray(32));
  assert.equal(delivered, 0);
  read.write("\n");
  assert.equal(delivered, 1);
  assert.equal(failures, 0);

  read.write(payload);
  assert.equal(failures, 0);
  read.write(" ");
  assert.equal(failures, 1);
  assert.equal(read.listenerCount("data"), 0);
});

const invalidCredentials = [
  {
    reason: "invalid UTF-8",
    parts: [
      Buffer.from('{"kind":"credential_response","credentials":{"username":"'),
      Buffer.from([0xc3]),
      Buffer.from('("}}\n'),
    ],
  },
  {
    reason: "duplicate decoded keys",
    parts: [
      Buffer.from('{"kind":"credential_response","credentials":{"username":"one",'),
      Buffer.from('"\\u0075sername":"two"}}\n'),
    ],
  },
];

for (const { reason, parts } of invalidCredentials) {
  test("attempt stdin rejects fragmented credentials with " + reason, (t) => {
    const read = new PassThrough(), write = new PassThrough();
    const transport = attemptIO({ read, write });
    let delivered = 0, failures = 0;
    transport.subscribe("credential_response", () => { delivered++; }, () => { failures++; });
    t.after(() => { read.destroy(); write.destroy(); });

    for (const part of parts) read.write(part);
    assert.equal(delivered, 0);
    assert.equal(failures, 1);
    assert.equal(read.listenerCount("data"), 0);
  });
}
