// Test driver for the Bridge login components (AA-09). Reads one JSON request
// from stdin (so no secret or Bearer ever appears in argv) and prints a JSON
// result built from fixed codes and a one-way fingerprint only.
import { createHash } from 'node:crypto';
import { existsSync } from 'node:fs';
import { workerDir } from '../../../runtimes/agent-bridge/dist/resident.js';
import { createLoginComponents, CredentialClient, LoginError } from '../../../runtimes/agent-bridge/dist/login/index.js';

const chunks = [];
for await (const c of process.stdin) chunks.push(c);
const input = JSON.parse(Buffer.concat(chunks).toString('utf8'));
const lease = input.lease;
const out = r => process.stdout.write(JSON.stringify(r) + '\n');
const fingerprint = s => createHash('sha256').update(s).digest('hex');
try {
  const comps = createLoginComponents({ baseURL: input.baseURL, credential: () => input.credential, workerDir: workerDir(), stateDir: input.stateDir, hostIsolated: input.hostIsolated !== false });
  const client = new CredentialClient({ baseURL: input.baseURL, credential: () => input.credential });
  if (input.action === 'tool') {
    out({ result: await comps.tool.login(lease, input.accountId, input.origin) });
    await comps.closeAll();
  } else if (input.action === 'direct') {
    const info = await comps.direct.deliver(lease, input.accountId, input.origin);
    const p = comps.direct.consume(info.channelId);
    out({ fingerprint: fingerprint(p.username + ':' + p.password), loginOrigin: p.loginOrigin, wiped: !existsSync(info.path) });
  } else if (input.action === 'grant') {
    out({ grant: await client.grant(lease, input.accountId, input.origin, input.recipient) });
  } else if (input.action === 'redeem') {
    const d = await client.redeem(lease, input.accountId, input.origin, input.recipient, input.grantId);
    out({ fingerprint: fingerprint(d.credential.username + ':' + d.credential.password), mode: d.mode, recipient: d.recipient });
  } else throw new Error('unknown action');
} catch (e) {
  out(e instanceof LoginError ? { error: e.code, reason: e.reason ?? '' } : { error: 'driver_failed' });
}
