// Browser regression for the synthetic homepage, not the core /demo/ app.
import assert from 'node:assert/strict';
import { createServer } from 'node:http';
import { readFile } from 'node:fs/promises';
import { extname, resolve, sep } from 'node:path';
import { fileURLToPath } from 'node:url';

const { chromium } = await import(process.env.PLAYWRIGHT_MODULE ??
  new URL('../../runtimes/worker/node_modules/playwright/index.mjs', import.meta.url));
const root = resolve(process.env.WHIPPET_SITE_ROOT ??
  fileURLToPath(new URL('../../apps/site/', import.meta.url)));
const mime = { '.html': 'text/html', '.js': 'text/javascript', '.css': 'text/css',
  '.svg': 'image/svg+xml', '.webp': 'image/webp' };
const server = createServer(async (req, res) => {
  try {
    const pathname = new URL(req.url, 'http://127.0.0.1').pathname;
    const path = resolve(root, '.' + (pathname === '/' ? '/index.html' : pathname));
    if (!path.startsWith(root + sep)) throw new Error('outside site');
    const data = await readFile(path);
    res.writeHead(200, { 'Content-Type': mime[extname(path)] ?? 'application/octet-stream' });
    res.end(data);
  } catch {
    res.writeHead(404).end();
  }
});
await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
let browser;
try {
  browser = await chromium.launch({ headless: true, executablePath: process.env.CHROMIUM_EXECUTABLE });
  const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
  page.setDefaultTimeout(6000);
  const errors = [];
  page.on('pageerror', error => errors.push(error.message));
  await page.goto('http://127.0.0.1:' + server.address().port);
  const loc = selector => page.locator(selector);
  const switchTo = lang => loc('[data-locale="' + lang + '"]').click();
  const checkLocale = async (lang, label) => {
    assert.equal(await loc('html').getAttribute('lang'), lang === 'en' ? 'en' : 'zh-Hant-TW');
    assert.equal(await loc('#demo-case-title').innerText(), label);
  };
  const submit = async text => {
    await loc('#demo-composer-input').fill(text);
    await loc('#demo-composer-input').press('Enter');
    await loc('#demo-turns').getByText(text, { exact: true }).waitFor();
  };
  const checkoutPrompt = 'Check invalid coupon: locale regression';
  const fixturePrompt = 'Fixture-specific synthetic follow-up';
  await checkLocale('en', 'Member Checkout & Promo Code');
  await submit(checkoutPrompt);
  const initialTurns = await loc('#demo-turns > li').count();
  await loc('#demo-publish-check').check();
  await switchTo('en');
  assert.equal(await loc('#demo-turns > li').count(), initialTurns);
  assert.equal(await loc('#demo-publish-check').isChecked(), true);
  await switchTo('zh-TW');
  await checkLocale('zh-TW', '會員結帳與折扣碼驗證');
  assert.equal(await loc('#demo-turns > li').count(), initialTurns);
  assert.equal(await loc('#demo-publish-check').isChecked(), true);
  assert.equal(await loc('#demo-publish-submit').isEnabled(), true);
  await switchTo('en');
  await checkLocale('en', 'Member Checkout & Promo Code');
  assert.equal(await loc('#demo-turns > li').count(), initialTurns);
  assert.equal(await loc('#demo-publish-check').isChecked(), true);
  await loc('#demo-publish-submit').click();
  await loc('#mode-tab-overview').click();
  assert.equal(await loc('#mode-panel-overview').getByText('Publish Snapshot v1', { exact: false }).count(), 1);
  await switchTo('zh-TW');
  assert.equal(await loc('#mode-tab-overview').getAttribute('aria-selected'), 'true');
  assert.equal(await loc('#mode-panel-overview').getByText('發佈快照 v1', { exact: false }).count(), 1);
  await switchTo('en');
  assert.equal(await loc('#mode-panel-overview').getByText('Publish Snapshot v1', { exact: false }).count(), 1);
  await loc('[data-case-id="fixture-ok"]').click();
  await loc('#mode-tab-edit').click();
  await submit(fixturePrompt);
  await loc('#demo-composer-input').fill('unsent preview draft');
  await switchTo('zh-TW');
  await checkLocale('zh-TW', '固定頁面：成功範例');
  assert.equal(await loc('#demo-composer-input').inputValue(), 'unsent preview draft');
  assert.equal(await loc('#demo-turns').getByText(fixturePrompt, { exact: true }).count(), 1);
  await loc('[data-case-id="checkout"]').click();
  assert.equal(await loc('#demo-turns').getByText(checkoutPrompt, { exact: true }).count(), 1);
  assert.equal(await loc('#demo-publish-check').count(), 0);
  await loc('#demo-reset-btn').click();
  assert.equal(await loc('#demo-turns').getByText(checkoutPrompt, { exact: true }).count(), 0);
  assert.equal(await loc('#demo-publish-check').isChecked(), false);
  await loc('[data-case-id="fixture-ok"]').click();
  assert.equal(await loc('#demo-turns').getByText(fixturePrompt, { exact: true }).count(), 0);
  assert.deepEqual(errors, []);
  console.log('PASS homepage locale: same-language, EN ↔ 繁中, separate cases, sign-off, one publish record, explicit reset');
} finally {
  await browser?.close();
  server.close();
}
