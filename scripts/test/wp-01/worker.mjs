import { spawn } from 'node:child_process';
import { once } from 'node:events';
import { mkdtempSync, writeFileSync, readFileSync, rmSync } from 'node:fs';
import { resolve } from 'node:path';
import { createInterface } from 'node:readline';

const { managedTask } = await import(resolve('dist/author/seed.js'));
const seed = JSON.stringify(managedTask('builtin'));
const bytes = value => Buffer.byteLength(JSON.stringify(value));
for (let i = 0; i < 100; i++) {
  const dir = mkdtempSync(resolve('trial-'));
  writeFileSync(resolve(dir, 'input.json'), seed);
  const start = performance.now();
  const worker = spawn(process.execPath, ['dist/author/main.js', '--agent-gateway'], {
    env: { TMPDIR: process.env.TMPDIR, WHIPPET_WORK_DIR: dir },
    timeout: 15000, stdio: ['pipe', 'pipe', 'ignore'],
  });
  const closed = once(worker, 'close');
  const calls = [];
  for await (const line of createInterface({ input: worker.stdout })) {
    const { kind, request, requestId, attemptId } = JSON.parse(line);
    if (kind === 'log') continue;
    if (kind !== 'gateway_model_request') throw Error('unexpected relay frame');
    calls.push({
      receivedMs: performance.now() - start, requestBytes: bytes(request),
      systemBytes: bytes(request.messages.filter(m => m.role === 'system')),
      conversationBytes: bytes(request.messages.filter(m => m.role !== 'system')),
      toolsBytes: bytes(request.tools),
    });
    const result = { id: 'offline', model: 'offline', choices: [
      { finish_reason: 'stop', message: { role: 'assistant', content: '{"message":"完成"}' } },
    ] };
    worker.stdin.write(JSON.stringify({ kind: 'gateway_response', requestId, attemptId, result }) + '\n');
  }
  const [code, signal] = await closed;
  const elapsedMs = performance.now() - start;
  const ok = code === 0 && JSON.parse(readFileSync(resolve(dir, 'output/author.json'))).message === '完成';
  console.log(JSON.stringify({ calls, elapsedMs, outcome: ok ? 'ok' : signal === 'SIGTERM' ? 'timeout' : 'error' }));
  rmSync(dir, { recursive: true });
  if (!ok && i === 0) throw Error('worker smoke failed');
}
