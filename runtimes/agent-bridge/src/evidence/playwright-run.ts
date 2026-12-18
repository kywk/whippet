import { spawn } from 'node:child_process';
import { mkdtemp, readFile, rm, mkdir } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { pathToFileURL } from 'node:url';
import { startScopeProxy } from '../../../worker/dist/scope-proxy.js';
import { writePlaywrightTask } from '../../../worker/dist/playwright-task.js';
import type { EvidenceRecord } from '../../../worker/dist/evidence-reporter.js';
import type { WorkspaceConfig } from '../../../worker/dist/workspace-context.js';
import { EvidenceError, type EvidenceTest, type ValidationTask } from './types.js';

export interface PlaywrightRun { record: EvidenceRecord; tests: EvidenceTest[]; startedAt: number }

const MAX_RESULT_BYTES = 1024 * 1024;

/**
 * Runs the sealed Playwright bundle on this host with the worker's own runner configuration (same fixture
 * bridge, origin gate and reporters), through a scope proxy that only reaches the approved origins, and maps what
 * Playwright really executed onto the test/assertion ids Whippet froze before the run. Nothing the script prints
 * or the host says takes part: the per-test record comes from a reporter running inside Playwright.
 */
export async function runPlaywrightBundle(task: ValidationTask, workerDir: string, signal: AbortSignal, deadlineAt: number): Promise<PlaywrightRun> {
  const { record, startedAt } = await recordPlaywright({ runId: task.runId, script: task.script, files: task.files, origins: task.executionScope.origins, timeoutMs: task.timeoutMs }, workerDir, signal, deadlineAt);
  return { record, tests: mapRecord(task, record), startedAt };
}

export interface PlaywrightInput { runId: string; script: string; files?: ValidationTask['files']; origins: string[]; timeoutMs: number }
/** Runs a bundle on this host and returns the reporter's own per-test record (shared by formal validation and trials). */
export async function recordPlaywright(task: PlaywrightInput, workerDir: string, signal: AbortSignal, deadlineAt: number): Promise<{ record: EvidenceRecord; startedAt: number }> {
  if (signal.aborted) throw new EvidenceError('deadline_exceeded');
  const taskRoot = await mkdtemp(join(tmpdir(), 'whippet-bridge-pw-'));
  const taskDir = join(taskRoot, 'test');
  let proxy: Awaited<ReturnType<typeof startScopeProxy>> | undefined;
  try {
    await mkdir(taskDir, { mode: 0o700 });
    const origins = task.origins;
    const scope: WorkspaceConfig = {
      name: 'delegated validation', purpose: '', backgroundSummary: '', exclusions: '', excludedOrigins: [], loginRoles: [], dependencies: [],
      targets: origins.map((origin, i) => ({ name: `origin-${i + 1}`, purpose: 'approved origin', origin })), defaultTestUrl: origins[0]!, timeoutMs: task.timeoutMs,
    };
    proxy = await startScopeProxy(scope);
    const recordPath = join(taskDir, 'evidence-record.json');
    const reporter = pathToFileURL(join(workerDir, 'dist/evidence-reporter.js')).pathname;
    const timeoutMs = Math.max(1000, Math.min(task.timeoutMs, deadlineAt - Date.now()));
    const prepared = await writePlaywrightTask({
      taskDir, scope, networkIsolated: false, proxy: { server: proxy.url }, grantAccess: async () => undefined, reportSocket: join(taskRoot, 'report.sock'),
      input: { runId: task.runId, attemptId: task.runId, script: task.script, files: task.files, timeoutMs },
      extraReporters: [[reporter, { path: recordPath }]],
    });
    const startedAt = Date.now();
    const child = spawn(process.execPath, [join(prepared.packageDir, 'cli.js'), 'test', '--config', prepared.configPath], {
      cwd: taskDir, detached: true, stdio: process.env.WHIPPET_BRIDGE_PW_DEBUG ? 'inherit' : ['ignore', 'ignore', 'ignore'],
      env: { PATH: process.env.PATH ?? '', HOME: process.env.HOME ?? taskDir, PLAYWRIGHT_BROWSERS_PATH: process.env.PLAYWRIGHT_BROWSERS_PATH ?? '', CI: '1', FORCE_COLOR: '0',
        HTTP_PROXY: proxy.url, HTTPS_PROXY: proxy.url, http_proxy: proxy.url, https_proxy: proxy.url, NO_PROXY: '', no_proxy: '', NODE_USE_ENV_PROXY: '1',
        ...(process.env.WHIPPET_BROWSER_EXECUTABLE_PATH ? { WHIPPET_BROWSER_EXECUTABLE_PATH: process.env.WHIPPET_BROWSER_EXECUTABLE_PATH } : {}) },
    });
    const kill = () => { try { if (child.pid) process.kill(-child.pid, 'SIGKILL'); } catch { /* gone */ } };
    const stop = setTimeout(kill, timeoutMs + 10_000); stop.unref?.();
    signal.addEventListener('abort', kill, { once: true });
    await new Promise<number | null>(done => { child.once('error', () => done(null)); child.once('close', c => done(c)); });
    clearTimeout(stop); signal.removeEventListener('abort', kill); kill();
    if (signal.aborted) throw new EvidenceError('deadline_exceeded');
    let record: EvidenceRecord;
    try {
      const raw = await readFile(recordPath);
      if (raw.length > MAX_RESULT_BYTES) throw new Error('too large');
      record = JSON.parse(raw.toString('utf8')) as EvidenceRecord;
    } catch { throw new EvidenceError('browser_unavailable'); }
    return { record, startedAt };
  } finally {
    await proxy?.close().catch(() => undefined);
    await rm(taskRoot, { recursive: true, force: true }).catch(() => undefined);
  }
}

/** Positional mapping onto the frozen ids (t1..tn / a1..ak). A script that executes more expect() calls than the
 *  frozen count cannot be compared with what Whippet fixed, so it is refused instead of guessed at. */
export function mapRecord(task: ValidationTask, record: EvidenceRecord): EvidenceTest[] {
  const frozen = task.expectedTests;
  if (!Array.isArray(record.cases) || record.cases.length > frozen.length) throw new EvidenceError('expectation_mismatch');
  return frozen.map((t, i) => {
    const c = record.cases[i];
    const ran = c?.expects ?? [];
    if (ran.length > t.assertions.length) throw new EvidenceError('expectation_mismatch');
    const assertions = t.assertions.map((id, k) => ({ id, status: (ran[k] ?? 'skipped') as 'passed' | 'failed' | 'skipped' }));
    const ok = c !== undefined && c.status === 'passed' && c.expected === 'passed' && assertions.every(a => a.status === 'passed');
    return { id: t.id, status: ok ? 'passed' : 'failed', assertions } as EvidenceTest;
  });
}
