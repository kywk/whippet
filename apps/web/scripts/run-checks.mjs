// Run every Web check against a private production preview of dist/.
// Output goes to WHIPPET_TEST_OUT; checks use synthetic APIs only.
import { spawn } from 'node:child_process';
import { mkdir, mkdtemp } from 'node:fs/promises';
import { homedir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { preview } from 'vite';

const checks = [
  ['units', 'check-units.mjs'], ['diff', 'check-diff.mjs'], ['api', 'check-workspace-api.mjs'],
  ['accounts', 'check-workspace-test-accounts.mjs'], ['live', 'check-live-sensitive.mjs'], ['polling', 'check-corgi-polling.mjs'],
  // Longest first, so parallel slots finish together.
  ['chat-workspace', 'check-chat-plan.mjs', '--workspace'], ['retry', 'check-stage-retry.mjs'], ['qa-flow', 'check-qa-w206.mjs'],
  ['publish', 'check-publish-settle.mjs'], ['report', 'check-custom-report-ui.mjs'], ['history', 'check-test-history.mjs'],
  ['added-language', 'check-added-language.mjs'],
  ['navigation', 'check-navigation.mjs'], ['site-locale', '../../../scripts/site/check-locale.mjs'], ['overview', 'check-workspace-overview.mjs'], ['chat', 'check-chat-plan.mjs'],
];
const filter = process.argv.slice(2);
const selected = filter.length ? checks.filter(([name]) => filter.includes(name)) : checks;
if (!selected.length) throw new Error(`Unknown check. Choose from: ${checks.map(([name]) => name).join(', ')}`);

const root = process.env.WHIPPET_TEST_OUT ?? join(homedir(), 'workspace/tests/whippet');
await mkdir(root, { recursive: true });
const output = await mkdtemp(join(root, 'web-'));
await Promise.all(['screens/review', 'qa'].map(name => mkdir(join(output, name), { recursive: true })));
const web = fileURLToPath(new URL('..', import.meta.url));
const server = await preview({ root: web, logLevel: 'error', preview: { host: '127.0.0.1', port: 0 } });
const origin = `http://127.0.0.1:${server.httpServer.address().port}`;
const env = { PLAYWRIGHT_MODULE: fileURLToPath(new URL('../../../runtimes/worker/node_modules/playwright/index.mjs', import.meta.url)),
  ...process.env, WEB_URL: origin, WHIPPET_FIXTURE_ORIGIN: origin, UI_SCREENS: join(output, 'screens'),
  REVIEW_OUT: join(output, 'screens/review'), WHIPPET_QA_LOCAL: join(output, 'qa') };

const run = ([name, file, ...args]) => new Promise(resolve => {
  const started = performance.now();
  let log = '';
  const child = spawn(process.execPath, [join(web, 'scripts', file), ...args], { cwd: web, env });
  child.stdout.on('data', chunk => { log += chunk; });
  child.stderr.on('data', chunk => { log += chunk; });
  child.on('close', code => {
    console.log(`${code ? 'FAIL' : 'PASS'} ${name} (${Math.round((performance.now() - started) / 1000)}s)`);
    if (code) console.log(log.trimEnd());
    resolve(!code);
  });
});

const queue = [...selected];
const passed = [];
const slots = Math.min(Number(process.env.WHIPPET_TEST_JOBS ?? 4), queue.length);
await Promise.all(Array.from({ length: slots }, async () => {
  for (let next = queue.shift(); next; next = queue.shift()) passed.push(await run(next));
}));
await server.close();
console.log(`${passed.filter(Boolean).length}/${selected.length} checks passed. Screens and data: ${output}`);
process.exitCode = passed.every(Boolean) ? 0 : 1;
