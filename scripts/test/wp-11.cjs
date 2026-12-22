'use strict';

const { spawn } = require('node:child_process');
const { once } = require('node:events');
const { createInterface } = require('node:readline');
const { join, dirname } = require('node:path');
const assert = require('node:assert/strict');

async function exercise(browser) {
  const view = browser && await browser.newPage({
    viewport: { width: 920, height: 480 },
    recordVideo: { dir: dirname(__dirname), size: { width: 920, height: 480 } },
  });
  const log = async line => {
    console.log(line);
    if (view) await view.locator('pre').evaluate((el, msg) => el.textContent += msg + '\n', line);
  };
  if (view) await view.setContent(`<style>body{background:#132437;color:#def;padding:28px;font:18px system-ui}
    pre{line-height:1.7;color:#8fe9cc}</style>
    <h2>WP-11　合成演練 ｜ Dispatcher A + B</h2>
    PostgreSQL · 模擬 Gateway · 無真實模型 · 測試事件監看（非產品 UI）<pre></pre>`);
  const child = spawn(join(__dirname, 'check'), ['-test.v', '-test.run', '^Test(CorgiWP02|WP11Takeover)$', '-test.timeout=60s'],
    { env: { ...process.env, WP11_BROWSER: view ? '1' : '0' }, stdio: ['pipe', 'pipe', 'inherit'] });
  const exit = once(child, 'close');
  let page, run, passed = false;
  try {
    for await (const line of createInterface({ input: child.stdout })) {
      console.log(line);
      if (line.startsWith('WP11 ready ')) {
        page = await browser.newPage();
        await page.goto(line.split(' ')[2]);
        await page.getByRole('textbox').fill('確認工作範圍');
        const [response] = await Promise.all([
          page.waitForResponse(r => r.request().method() === 'POST'),
          page.getByRole('button').click(),
        ]);
        assert(response.ok());
        run = await response.text();
        assert.match(run, /^[a-zA-Z0-9_-]+$/);
        await log('Chromium HTTP POST 已建立訪談 ' + run.slice(0, 8));
      } else if (line === 'WP11 sending') {
        await log('A 已送件，等待回覆');
        await page.close();
        assert(page.isClosed());
        await log('提交頁已關閉');
        child.stdin.write('closed\n');
      } else if (line.startsWith('WP11 status ')) {
        assert(page.isClosed());
        const reopened = await browser.newPage();
        const response = await reopened.goto(line.split(' ')[2] + '/runs/' + run);
        assert(response.ok());
        assert.equal(await reopened.locator('body').innerText(), 'succeeded');
        await log('新頁經 B 查詢 ' + run.slice(0, 8) + '　succeeded');
        await reopened.close();
        child.stdin.write('checked\n');
      } else if (line.includes(' WP11 ')) {
        await log(line.slice(line.indexOf('WP11 ')));
      }
      if (line.startsWith('--- PASS: TestWP11Takeover ')) passed = true;
    }
    assert.equal((await exit)[0], 0);
    assert(passed);
    if (view) {
      await log('PASS　A 晚交遭拒，重複投遞後帳目一致');
      await view.waitForTimeout(1500);
      await view.close();
      console.log('Synthetic observer video', await view.video().path());
    }
  } finally {
    child.stdin.end();
    await exit;
  }
}

async function main() {
  if (process.env.WP11_VIDEO !== '1') return exercise();
  const browser = await require('playwright').chromium.launch();
  try {
    await exercise(browser);
    await require('./wp-11-search.cjs').verifySearch(browser);
  } finally {
    await browser.close();
  }
}

main().catch(error => { console.error(error); process.exitCode = 1; });
