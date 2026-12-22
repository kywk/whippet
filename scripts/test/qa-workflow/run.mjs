import { execFileSync, spawn } from 'node:child_process';
import { pathToFileURL } from 'node:url';
import { stripVTControlCharacters } from 'node:util';
import { once } from 'node:events';
import { mkdirSync, mkdtempSync, readFileSync, writeFileSync } from 'node:fs';
import { randomUUID } from 'node:crypto';
import { join, resolve } from 'node:path';
import { homedir } from 'node:os';
import { createRequire } from 'node:module';
import assert from 'node:assert/strict';
import { startSite } from './site.mjs';

process.chdir(import.meta.dirname);
process.umask(0o077);
const worker = resolve(process.argv[2] || '../../../runtimes/worker');
const require = createRequire(join(worker, 'package.json'));
const { chromium } = require('@playwright/test');
const read = file => readFileSync(file, 'utf8');
const baseline = JSON.parse(read('baseline.json'));
const source = execFileSync('git', ['rev-parse', 'HEAD'], { encoding: 'utf8' }).trim();
// Test outputs stay outside the repo (Dropbox-synced tree):
// default ~/workspace/tests/whippet/qa-workflow, override with WHIPPET_QA_LOCAL.
const localRoot = process.env.WHIPPET_QA_LOCAL
  ? resolve(process.env.WHIPPET_QA_LOCAL)
  : join(homedir(), 'workspace/tests/whippet/qa-workflow');
mkdirSync(localRoot, { recursive: true });
const round = mkdtempSync(resolve(localRoot, 'round-'));
console.log(round);

async function run(scenario) {
  const dir = join(round, scenario);
  mkdirSync(dir);
  const site = await startSite(scenario);
  const { origin, sha256, actions } = site;
  const start = Date.now();
  const workspaceId = randomUUID();
  const input = {
    workspaceId, testId: randomUUID(), runId: randomUUID(), attemptId: randomUUID(),
    timeoutMs: 30000, scriptOrigin: 'manual',
    script: read('cart.spec.ts').replace('__ORIGIN__', origin).replace('__STEPS__', JSON.stringify(baseline.steps)),
    workspaceContext: { schemaVersion: '1', workspaceId, settingsRevision: 1, roleRefs: [],
      config: { name: 'W1-06', purpose: '', backgroundSummary: '', targets: [{ name: '晴日小舖', origin, purpose: 'test' }],
        dependencies: [], excludedOrigins: [], exclusions: '', loginRoles: [], defaultTestUrl: origin, timeoutMs: 30000 } }
  };
  const row = {
    ticket: baseline.ticket, scenario, round: round.split('/').at(-1),
    started: new Date(start).toLocaleString('zh-TW', { timeZone: 'Asia/Taipei' }),
    source, node: process.version, playwright: require('@playwright/test/package.json').version,
    data: baseline.data, origin, sha256, workspaceId, testId: input.testId, runId: input.runId, attemptId: input.attemptId,
    entry: 'local Worker / manual / guest', check: 'UNVERIFIED',
    live: 'BLOCKED', missing: baseline.livePrerequisites,
    unavailable: '未接平台，無 QA 工作階段、受理、決策、重整、revision、task、回收對帳、發佈與正式報告'
  };
  try {
    assert.equal(sha256, baseline.sha256[scenario]);
    assert.deepEqual(baseline.steps.map(({quantity, total}) => [quantity, total]),
      [['0', 'NT$0'], ['1', 'NT$60'], ['2', 'NT$120']]);
    writeFileSync(join(dir, 'input.json'), JSON.stringify(input));
    const child = spawn(process.execPath, [join(worker, 'dist/runner.js')], {
      env: { PATH: process.env.PATH, HOME: process.env.HOME, WHIPPET_WORK_DIR: dir, WHIPPET_LOCAL_TEST_FIXTURES: '1' },
      stdio: 'inherit'
    });
    const [code] = await once(child, 'exit');
    row.workerMs = Date.now() - start;
    const result = JSON.parse(read(join(dir, 'output/result.json')));
    row.result = result.status;
    row.report = 'output/report.html';
    const wrong = scenario === 'E10';
    assert.equal(row.result, wrong ? 'failed' : 'succeeded');
    assert.equal(code, wrong ? 1 : 0);
    row.workerActions = [...actions];
    assert.equal(row.workerActions.length, 2);
    if (wrong) {
      const error = stripVTControlCharacters(result.error);
      assert.match(error, /Expected: "NT\$120"\s+Received: "NT\$100"/);
      row.difference = '增加一罐・合計 預期 NT$120，實際 NT$100';
    }
    row.chromium = await verifyReport(join(dir, row.report), wrong, origin);
    row.check = 'PASS';
  } catch (error) {
    row.check = 'FAIL';
    row.reason = error.code || error.name;
    throw error;
  } finally {
    site.close();
    row.allActionsIncludingReset = actions;
    row.cleanup = '已關閉獨立站點，保留原始輸出';
    writeFileSync(join(dir, 'evidence.json'), JSON.stringify(row, null, 2));
    console.log(scenario, row.result, row.check);
  }
}

async function verifyReport(file, wrong, origin) {
  const browser = await chromium.launch();
  try {
    const page = await browser.newPage();
    page.setDefaultTimeout(5000);
    await page.goto(pathToFileURL(file).href);
    await page.getByText('晴日小舖・柳橙氣泡飲', { exact: true }).first().click();
    for (const step of baseline.steps) {
      for (const [key, label] of [['quantity', '數量'], ['total', '合計']]) {
        const actual = wrong && step[key] === 'NT$120' ? 'NT$100' : step[key];
        await page.getByText(`${step.action}・${label} 預期 ${step[key]}，實際 ${actual}`).first().waitFor();
      }
    }
    const reset = await browser.newPage();
    await reset.goto(origin);
    await reset.getByRole('button', { name: '加入購物車' }).click();
    assert.equal(await reset.getByTestId('total').innerText(), 'NT$60');
    await reset.reload();
    assert.equal(await reset.getByTestId('quantity').innerText(), '0');
    assert.equal(await reset.getByTestId('total').innerText(), 'NT$0');
    return browser.version();
  } finally {
    await browser.close();
  }
}

for (const scenario of ['E01', 'E10']) {
  try { await run(scenario); }
  catch (error) { console.error(error); process.exitCode = 1; }
}
