import { once } from "node:events";
import { readdir, writeFile } from "node:fs/promises";
import { join } from "node:path";
import type { Readable } from "node:stream";

// Docker attach must own stdin/stdout before any gateway frame can be sent.
// The first byte is consumed exactly once, before AttemptIO takes over.
export async function awaitClaim(dir: string, input: Readable, signal: AbortSignal): Promise<void> {
  signal.throwIfAborted();
  if ((await readdir(dir)).length) throw new Error("dirty blank worker");
  await writeFile(join(dir, ".blank-ready"), "", { flag: "wx", mode: 0o600 });
  const eof = new AbortController();
  const ended = () => eof.abort();
  input.once("end", ended);
  try {
    const [byte] = await once(input, "data", { signal: AbortSignal.any([signal, eof.signal]) });
    signal.throwIfAborted();
    if (!Buffer.isBuffer(byte) || byte.length !== 1 || byte[0] !== 1) throw new Error("invalid claim");
  } finally {
    input.off("end", ended);
  }
}
