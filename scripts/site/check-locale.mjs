// Exercise the assembled homepage and its real, synthetic-data Demo iframe.
import { checkDemoRail } from './check-rail.mjs';
import { checkDemoTheme } from './check-theme.mjs';
import { checkDemoLanguage } from './check-language.mjs';
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { existsSync } from 'node:fs';
import { mkdir, mkdtemp, rm } from 'node:fs/promises';
import { homedir } from 'node:os';
import { join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { preview } from '../../apps/web/node_modules/vite/dist/node/index.js';

const { chromium } = await import(process.env.PLAYWRIGHT_MODULE ??
  new URL('../../runtimes/worker/node_modules/playwright/index.mjs', import.meta.url));
const output = process.env.WHIPPET_TEST_OUT ?? join(homedir(), 'workspace/tests/whippet');
let generated, server, browser;
try {
  // WHIPPET_SITE_ROOT can point to an already assembled site, including demo/.
  if (!process.env.WHIPPET_SITE_ROOT) {
    await mkdir(output, { recursive: true });
    generated = await mkdtemp(resolve(output, 'site-locale-'));
    execFileSync(process.execPath, [fileURLToPath(new URL('./build.mjs', import.meta.url)), '--out', generated],
      { stdio: 'inherit' });
  }
  const root = generated ?? resolve(process.env.WHIPPET_SITE_ROOT);
  server = await preview({ root, configFile: false, build: { outDir: root },
    preview: { host: '127.0.0.1', port: 0 } });
  browser = await chromium.launch({ executablePath: process.env.CHROMIUM_EXECUTABLE });
  await checkDemoRail(browser, 'http://127.0.0.1:' + server.httpServer.address().port);
  await Promise.all([checkDemoTheme, checkDemoLanguage].map(check => check(browser, 'http://127.0.0.1:' + server.httpServer.address().port)));
  const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
  page.setDefaultTimeout(8000);
  const errors = [];
  page.on('pageerror', error => errors.push(error.message));
  await page.goto('http://127.0.0.1:' + server.httpServer.address().port + '/#workbench');
  const iframe = page.locator('.product-preview');
  const demo = iframe.contentFrame();
  const editor = demo.locator('#root:not([inert]) #author-message');
  await editor.waitFor();
  assert.equal(await page.locator('html').getAttribute('lang'), 'en');
  // The homepage stays light, so its embedded preview is pinned to light.
  assert.equal(await demo.locator('html').getAttribute('data-theme'), 'light');

  async function roundTrip(english, chinese, check) {
    const documentHandle = await demo.locator('html').elementHandle();
    for (const lang of ['en', 'zh-TW', 'zh-TW', 'en']) {
      const button = page.locator('[data-locale="' + lang + '"]');
      await button.click();
      // The language changes once its pack has loaded.
      await page.locator('html[lang="' + lang + '"]').waitFor();
      const label = lang === 'en' ? english : chinese;
      assert.equal(await page.locator('html').getAttribute('lang'), lang);
      assert.equal(await button.getAttribute('aria-pressed'), 'true');
      assert.equal(await page.locator('.feature-tabs [aria-selected=true]').innerText(), label);
      assert.equal(await iframe.getAttribute('title'), label);
      // Links to documents with both versions open the page language, and their targets exist.
      const documents = await page.locator('[data-i18n-href]').evaluateAll(links => links.map(link => link.href));
      assert.deepEqual(documents.map(href => href.split('/blob/main/')[1]), lang === 'en'
        ? ['deploy/README.md', 'docs/en/SPEC.md'] : ['deploy/README.zh-TW.md', 'SPEC.md']);
      for (const href of documents) assert.ok(existsSync(new URL('../../' + href.split('/blob/main/')[1], import.meta.url)), href);
      assert.ok(await documentHandle.evaluate(el => el === document.documentElement));
      // The embedded Demo follows the page language in place.
      assert.equal(await demo.locator('html').getAttribute('lang'), lang);
      await demo.getByRole('button', { name: lang === 'en' ? 'More' : '更多功能', exact: true }).waitFor();
      await check();
    }
    await documentHandle.dispose();
  }

  const publishTab = demo.getByRole('tab', { name: /^(驗證與發佈|Validate and publish)/ });
  await publishTab.click();
  const signOff = demo.getByRole('checkbox', { name: /我已檢視驗證報告|I reviewed the validation report/ });
  const publish = demo.getByRole('button', { name: /^(確認發佈|Publish) revision 3$/ });
  await signOff.check();
  await roundTrip('Test editor', '測試編輯器', async () => {
    assert.equal(await publishTab.getAttribute('aria-selected'), 'true');
    assert.ok(await signOff.isChecked());
    assert.ok(await publish.isEnabled());
  });
  await publish.click();
  const version = demo.getByText(/^(版本|Version) 2$/);
  await version.waitFor();
  await roundTrip('Test editor', '測試編輯器', async () => {
    assert.equal(await version.count(), 1);
    assert.ok(await demo.getByText(/^(第 2 版|v2)$/).isVisible());
  });

  await page.locator('#feature-workspace').click();
  const overview = demo.locator('#workspace-overview-title');
  await overview.waitFor();
  await roundTrip('Workspace', '工作區', async () => {
    assert.ok(await overview.isVisible());
  });
  const runDates = await demo.locator('.workspace-recent-list time').evaluateAll(items => items.map(item => item.dateTime));
  assert.ok(runDates.length > 1);
  assert.deepEqual(runDates, [...runDates].sort().reverse(), 'recent runs are newest first');
  await page.locator('#feature-catalog').click();
  const search = demo.getByPlaceholder(/^(名稱、slug 或類型|Name, slug or type)$/);
  await search.fill('member');
  const result = demo.getByText('@lib/member-login').first();
  await result.waitFor();
  await roundTrip('Shared steps', '共用步驟庫', async () => {
    assert.equal(await search.inputValue(), 'member');
    assert.ok(await result.isVisible());
  });
  // A shared step links to the test that uses it.
  await demo.locator('.platform-references').getByRole('button', { name: '會員結帳與折扣碼驗證' }).click();
  await demo.locator('main h1', { hasText: '會員結帳與折扣碼驗證' }).waitFor();

  // Explicitly reopening the editor starts a fresh synthetic session.
  await page.locator('#feature-editor').click();
  await editor.waitFor();
  await publishTab.click();
  assert.equal(await signOff.isChecked(), false);
  assert.equal(await publish.isEnabled(), false);
  const prompt = 'Check invalid coupon: locale regression';
  await editor.fill(prompt);
  await editor.press('Enter');
  const message = demo.getByText(prompt, { exact: true });
  await message.waitFor();
  await editor.fill('unsent preview draft');
  await roundTrip('Test editor', '測試編輯器', async () => {
    assert.ok(await demo.locator('main h1', { hasText: '會員結帳與折扣碼驗證' }).isVisible());
    assert.equal(await message.count(), 1);
    assert.equal(await editor.inputValue(), 'unsent preview draft');
  });
  await page.locator('#feature-workspace').click();
  await overview.waitFor();
  await page.locator('#feature-editor').click();
  await editor.waitFor();
  assert.equal(await message.count(), 0);
  assert.equal(await editor.inputValue(), '');
  // The preview identity cannot manage settings; open the standalone Demo as an administrator.
  await page.goto(new URL('demo/?workspace=ws-shop&view=settings', page.url()).href);
  await page.locator('#dev-identity').selectOption({ index: 0 });
  await page.locator('.login-button').click();
  await page.getByText('這是示範環境的工作區設定對話', { exact: false }).waitFor();
  assert.equal(await page.getByText('WORKSPACE_CONFLICT', { exact: false }).count(), 0);
  assert.deepEqual(errors, []);
  console.log('PASS homepage locale: EN ↔ 繁中, repeated selection, sign-off, publish, search, conversation and draft');
} finally {
  await browser?.close();
  await server?.close();
  if (generated) await rm(generated, { recursive: true, force: true });
}
