// Run after build.mjs with PLAYWRIGHT_MODULE pointing to Playwright's index.mjs.
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';
import { preview } from '../../apps/web/node_modules/vite/dist/node/index.js';

const { chromium } = await import(process.env.PLAYWRIGHT_MODULE ??
  new URL('../../runtimes/worker/node_modules/playwright/index.mjs', import.meta.url));
const server = await preview({
  configFile: false,
  root: fileURLToPath(new URL('../../', import.meta.url)),
  build: { outDir: '_site' },
  preview: { host: '127.0.0.1', port: 0 },
});
const origin = 'http://127.0.0.1:' + server.httpServer.address().port;
let browser;
try {
  browser = await chromium.launch({ executablePath: process.env.CHROMIUM_EXECUTABLE });
  for (const width of [1440, 390, 961]) {
    const page = await browser.newPage({ viewport: { width, height: 844 }, reducedMotion: 'reduce' });
    const errors = [];
    page.on('pageerror', error => errors.push(error.message));
    page.setDefaultTimeout(8000);
    await page.goto(origin + '/#workbench');
    const frame = page.frameLocator('.product-preview');
    await frame.locator('main h1', { hasText: '會員結帳與折扣碼驗證' }).waitFor();
    await frame.locator('#root:not([inert]) #author-message').waitFor();
    assert.ok(await page.locator('.feature-tabs').evaluate(el => el.getBoundingClientRect().top >= 64));
    assert.ok(await page.locator('.header-inner').evaluate(el => el.scrollWidth <= el.clientWidth));
    await page.locator('#feature-editor').press('ArrowRight');
    await frame.locator('#workspace-overview-title').waitFor();
    await page.keyboard.press('ArrowRight');
    await frame.getByPlaceholder('名稱、slug 或類型').fill('member');
    await frame.getByText('@lib/member-login').first().waitFor();
    const menu = page.locator('#nav-toggle');
    if (await menu.isVisible()) await menu.click();
    await page.locator('[data-locale="zh-TW"]').click();
    if (await menu.isVisible()) await page.keyboard.press('Escape');
    assert.equal(await page.locator('.feature-tabs [aria-selected=true]').innerText(), '共用步驟庫');
    assert.equal(await page.locator('.feature-tabs [role=tab]').count(), 3);
    await page.locator('#feature-catalog').press('Home');
    await frame.locator('#root:not([inert]) #author-message').waitFor();
    await page.keyboard.press('ArrowLeft');
    await frame.getByPlaceholder('名稱、slug 或類型').waitFor();
    await page.locator('#feature-workspace').click();
    await frame.locator('#workspace-overview-title').waitFor();
    await page.locator('#feature-workspace').press('End');
    await frame.getByPlaceholder('名稱、slug 或類型').waitFor();
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width);
    assert.equal(await page.evaluate(() => sessionStorage.getItem('whippet.demo.userId')), null);
    assert.deepEqual(errors, []);
    await page.locator('#workbench a[href="./demo/"]').click();
    await page.locator('#dev-identity').waitFor();
    await page.close();
    console.log('PASS site', width);
  }
} finally {
  await browser?.close();
  await server.close();
}
