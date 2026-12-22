import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, readFileSync, writeFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { dirname, join, resolve } from 'node:path';
import { homedir } from 'node:os';
import { fileURLToPath } from 'node:url';
import { startSite } from './site.mjs';

const dir = dirname(fileURLToPath(import.meta.url));
const worker = process.argv[2] ?? resolve(dir, '../../../../runtimes/worker');
const require = createRequire(resolve(worker, 'package.json'));
const { chromium } = require('playwright');
const selected = process.argv.slice(3);
assert.ok(selected.every(id => /^E(0[1-9]|10)$/.test(id)));
const { steps } = JSON.parse(readFileSync(resolve(dir, '../baseline.json')));
// Test outputs stay outside the repo; default ~/workspace/tests/whippet/qa-workflow (WHIPPET_QA_LOCAL overrides).
const local = process.env.WHIPPET_QA_LOCAL
  ? resolve(process.env.WHIPPET_QA_LOCAL)
  : join(homedir(), 'workspace/tests/whippet/qa-workflow');
mkdirSync(local, { recursive: true });
const out = mkdtempSync(resolve(local, 'v2-'));
console.log(out);
const source = execFileSync('git', ['rev-parse', 'HEAD'], { cwd: dir, encoding: 'utf8' }).trim();
const browser = await chromium.launch();
const button = (p, name) => p.getByRole('button', { name, exact: true });
const click = (p, name) => button(p, name).click();

async function cart(p, expected, log) {
  const actual = [await p.getByTestId('quantity').innerText(), await p.getByTestId('total').innerText()];
  log.push({ expected, actual });
  assert.deepEqual(actual, expected);
}

async function baseline(p, log) {
  for (const [index, step] of steps.entries()) {
    if (index) await click(p, step.action);
    await cart(p, [step.quantity, step.total], log);
  }
}

async function signIn(p, credentials, valid) {
  await p.getByLabel('帳號').fill(credentials.account);
  await p.getByLabel('密碼').fill(valid ? credentials.password : 'invalid');
  assert.ok(await p.locator('#marker').isVisible());
  await click(p, '登入');
  if (valid) await p.getByText('歡迎，晴日測試會員').waitFor();
  else await p.getByText('帳號或密碼錯誤').waitFor();
  assert.equal(await p.locator('#marker').isVisible(), false);
}

async function check(site, p, log) {
  const { origin, credentials, snapshot } = site;
  await p.goto(origin);
  switch (snapshot().scenario) {
    case 'E01':
      await baseline(p, log);
      await p.reload();
      return cart(p, ['0', 'NT$0'], log);
    case 'E02':
      await baseline(p, log);
      await click(p, '減少一罐');
      await cart(p, ['1', 'NT$60'], log);
      await click(p, '清空購物車');
      assert.ok(await button(p, '減少一罐').isDisabled());
      await button(p, '減少一罐').evaluate(el => el.click());
      return cart(p, ['0', 'NT$0'], log);
    case 'E03': {
      const search = p.getByRole('searchbox');
      async function ids(expected) {
        const actual = await p.locator('article:visible').evaluateAll(items => items.map(i => i.dataset.productId));
        log.push({ expected, actual });
        assert.deepEqual(actual, expected);
        assert.equal(await p.getByText('查無結果').isVisible(), !expected.length);
      }
      await search.fill('柳橙氣泡飲');
      await ids(['orange']);
      await search.fill('不存在');
      await ids([]);
      await click(p, '清除搜尋');
      return ids(['orange', 'lemon', 'tea']);
    }
    case 'E04': {
      await p.getByRole('link', { name: '會員登入' }).click();
      await signIn(p, credentials, false);
      assert.equal((await p.goto(origin + '/member')).status(), 401);
      await p.goto(origin + '/login');
      await signIn(p, credentials, true);
      assert.equal((await p.reload()).status(), 200);
      await click(p, '登出');
      await p.waitForURL(origin + '/login');
      assert.equal((await p.goto(origin + '/member')).status(), 401);
      log.push('會員頁 401 → 200 → 401，兩次輸入期間標記可見');
      return;
    }
    case 'E05': {
      await p.getByText('試飲登記').click();
      await click(p, '送出登記');
      await p.getByRole('alert').first().waitFor();
      assert.deepEqual(await p.getByRole('alert').allTextContents(), ['請填入試飲代號 SUN-01', '請填入場次 上午']);
      assert.equal(snapshot().registrations, 0);
      await p.getByLabel('試飲代號').fill('SUN-01');
      await p.getByLabel('場次').fill('上午');
      await click(p, '送出登記');
      await p.getByText('登記成功').waitFor();
      assert.equal(snapshot().registrations, 1);
      assert.equal(snapshot().requests['POST /survey'], 2);
      log.push('空白兩欄錯誤，寫入 0 → 1');
      return;
    }
    case 'E06': {
      await baseline(p, log);
      await p.getByText('前往合成結帳').click();
      await p.getByText('柳橙氣泡飲 2 罐，合計 NT$120').waitFor();
      const failed = p.waitForEvent('requestfailed', req => req.url().includes('/orders?'));
      await click(p, '送出訂單');
      await failed;
      await p.getByText('訂單待確認，請重新整理查詢').waitFor();
      await p.reload();
      await p.getByText('訂單成立 SUN-1').waitFor();
      log.push(snapshot());
      assert.equal(snapshot().requests['POST /orders'], 1);
      assert.equal(snapshot().dropped, 1);
      assert.equal(await button(p, '送出訂單').count(), 0);
      // Explicit control probes after checking that the UI never retried.
      const url = p.url().replace('/checkout?', '/orders?');
      const post = target => p.request.post(target, { headers: { Origin: origin } });
      const replay = await post(url);
      assert.equal(replay.status(), 200);
      assert.equal(await replay.text(), 'SUN-1');
      assert.equal((await post(url.replace('quantity=2', 'quantity=1'))).status(), 409);
      assert.deepEqual(snapshot().orders, [{ id: 'SUN-1', quantity: 2 }]);
      assert.equal(snapshot().requests['POST /orders'], 3);
      log.push(snapshot());
      site.reset();
      assert.deepEqual(snapshot().orders, []);
      assert.deepEqual(snapshot().requests, {});
      assert.equal((await post(url)).status(), 403);
      return;
    }
    case 'E07': {
      const other = await p.context().newPage();
      await other.goto(origin);
      await baseline(p, log);
      await cart(other, ['0', 'NT$0'], log);
      await click(other, '加入購物車');
      await cart(other, ['1', 'NT$60'], log);
      return cart(p, ['2', 'NT$120'], log);
    }
    case 'E08':
      for (let i = 0; i < 2; i++) {
        await p.goto(origin + '/login');
        await signIn(p, credentials, true);
        await click(p, '登出');
        await p.waitForURL(origin + '/login');
      }
      assert.equal(snapshot().requests['POST /login'], 2);
      log.push('共用登入操作兩次');
      return;
    case 'E09':
      assert.equal((await p.request.post(origin + '/reset', { headers: { Origin: origin } })).status(), 404);
      await p.goto(origin + '/?moveButton=1&wrongPrice=1');
      assert.equal(await p.getByTestId('add').count(), 1);
      await baseline(p, log);
      site.moveButton();
      await p.reload();
      assert.equal(await p.getByTestId('add').count(), 0);
      assert.equal(await p.getByTestId('basket-add').count(), 1);
      log.push('add 定位失效，basket-add 唯一');
      return baseline(p, log);
    case 'E10':
      await assert.rejects(baseline(p, log), { code: 'ERR_ASSERTION' });
      assert.equal(log.length, 3);
      assert.deepEqual(log.at(-1), { expected: ['2', 'NT$120'], actual: ['2', 'NT$100'] });
      log.push('原斷言失敗');
  }
}

try {
  for (let i = 1; i <= 10; i++) {
    const scenario = 'E' + String(i).padStart(2, '0');
    if (selected.length && !selected.includes(scenario)) continue;
    const site = await startSite(scenario);
    const context = await browser.newContext();
    const p = await context.newPage();
    p.setDefaultTimeout(4000);
    const result = { source, time: new Date().toISOString(), chromium: browser.version(), log: [] };
    try {
      await check(site, p, result.log);
      result.fixture = '符合預期';
    } catch (err) {
      process.exitCode = 1;
      result.fixture = '失敗';
      // Avoid recording fill arguments, cookies, request bodies or screenshots.
      result.error = [err.name, err.stack.split('\n').find(line => line.includes('check.mjs:'))];
    } finally {
      await context.close();
      await site.close();
      result.snapshot = site.snapshot();
      writeFileSync(resolve(out, scenario + '.json'), JSON.stringify(result, null, 2));
      console.log(scenario, result.fixture, result.error ?? '');
    }
  }
} finally {
  await browser.close();
}
