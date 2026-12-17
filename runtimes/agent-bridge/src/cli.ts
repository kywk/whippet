import { pathToFileURL } from 'node:url';
import { readAIConfig } from '../../worker/dist/ai/config.js';
import { runOnce } from './client.js';
import { BridgeError } from './safety.js';
import { loadConfig, pair, startResident } from './resident.js';

async function resident(args: string[]): Promise<number> {
  const controller = new AbortController();
  process.once('SIGINT', () => controller.abort()); process.once('SIGTERM', () => controller.abort());
  try {
    const flags = new Map<string, string>();
    for (let i = 1; i < args.length; i += 2) { if (!args[i]?.startsWith('--') || !args[i + 1] || flags.has(args[i]!)) throw new BridgeError('invalid_input'); flags.set(args[i]!, args[i + 1]!); }
    const config = loadConfig(flags.get('--config') ?? '');
    if (args[0] === 'pair') { process.stdout.write(JSON.stringify({ state: 'paired', instanceId: await pair(config, flags.get('--code-file') ?? '') }) + '\n'); return 0; }
    await startResident(config, controller.signal);
    return 0;
  } catch (error) {
    process.stdout.write(JSON.stringify({ state: 'stopped', code: error instanceof BridgeError ? error.code : 'worker_failed' }) + '\n');
    return controller.signal.aborted ? 130 : 1;
  }
}

export async function main(args = process.argv.slice(2)): Promise<number> {
  if (args.length === 1 && args[0] === '--help') {
    process.stdout.write('Usage: npm start -- pair --config <private.json> --code-file <private-file> | run --config <private.json>   (resident Bridge)\n       npm start -- --mcp-url <HTTPS-or-loopback/mcp> --token-file <private-file> --state-file <private-journal> [--engine vercel|pi]\nOne test-author task per invocation. The default engine is Vercel.\n');
    return 0;
  }
  if (args[0] === 'pair' || args[0] === 'run') return resident(args);
  const controller = new AbortController();
  const cancel = () => controller.abort();
  process.once('SIGINT', cancel); process.once('SIGTERM', cancel);
  try {
    const values = new Map<string, string>();
    for (let index = 0; index < args.length; index += 2) {
      const name = args[index], value = args[index + 1];
      if (!name || !['--mcp-url', '--token-file', '--state-file', '--engine'].includes(name) || values.has(name) || !value) throw new BridgeError('invalid_input');
      values.set(name, value);
    }
    if (!['--mcp-url', '--token-file', '--state-file'].every(name => values.has(name))) throw new BridgeError('invalid_input');
    const engine = values.get('--engine') ?? 'vercel';
    if (engine !== 'pi' && engine !== 'vercel') throw new BridgeError('invalid_input');
    const config = readAIConfig({ ...process.env, WHIPPET_AI_ENGINE: engine });
    const result = await runOnce({ url: values.get('--mcp-url')!, tokenFile: values.get('--token-file')!, stateFile: values.get('--state-file')!, config, signal: controller.signal });
    process.stdout.write(JSON.stringify(result) + '\n');
    return 0;
  } catch (error) {
    // Never print exception text, stack, task content, env or response bodies.
    process.stdout.write(JSON.stringify({ state: 'stopped', code: error instanceof BridgeError ? error.code : 'worker_failed' }) + '\n');
    return controller.signal.aborted ? 130 : 1;
  } finally { process.removeListener('SIGINT', cancel); process.removeListener('SIGTERM', cancel); }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) process.exitCode = await main();
