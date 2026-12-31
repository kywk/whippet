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

async function checkTypography(page, locale) {
  await page.locator(`[data-locale="${locale}"]`).click();
  await page.locator(`html[lang="${locale}"]`).waitFor();
  await page.mouse.move(0, 100);
  const colors = await page.locator('.frame-links a span').evaluateAll(labels =>
    labels.map(label => getComputedStyle(label).color));
  assert.deepEqual(colors, Array(4).fill('rgb(255, 255, 255)'), `Navigation color in ${locale}`);
  const styles = await page.evaluate(async () => {
    await document.fonts.ready;
    const nodes = document.querySelectorAll('html, body, .frame-bar span, button, input, select, textarea, h1, h2, .hero-lead');
    return [...nodes].map(el => {
      const css = getComputedStyle(el);
      return {
        name: el.className || el.textContent.trim().slice(0, 24),
        native: [css.textRendering, css.webkitFontSmoothing, css.fontSynthesisWeight],
        family: css.fontFamily,
        root: el === document.documentElement,
        type: [css.fontSize, css.fontWeight, css.lineHeight, css.letterSpacing],
        header: !!el.closest('.frame-brand, .frame-links, .frame-actions'),
        brand: !!el.closest('.frame-brand'),
        locale: el.hasAttribute('data-locale'),
      };
    });
  });
  for (const item of styles) {
    assert.deepEqual(item.native, ['auto', 'auto', 'auto'], item.name);
    if (!item.root) assert.equal(item.family, 'Inter, "Noto Sans TC", "PingFang TC", "Microsoft JhengHei", system-ui, sans-serif', item.name);
    if (item.header) {
      const expected = item.brand ? ['20px', '700', '32px', '-0.5px']
        : item.locale ? ['12px', '600', '19.2px', 'normal'] : ['14px', '600', '22.4px', 'normal'];
      assert.deepEqual(item.type, expected, item.name);
    }
  }
  // Compare the same glyphs on the same machine with native rendering explicitly set.
  const bar = page.locator('.frame-bar');
  const actual = await bar.screenshot({ animations: 'disabled' });
  const reference = await page.addStyleTag({ content: `
    html, body, .frame-bar * {
      -webkit-font-smoothing: auto !important;
      font-synthesis: weight style small-caps !important;
      text-rendering: auto !important;
    }` });
  const native = await bar.screenshot({ animations: 'disabled' });
  await reference.evaluate(el => el.remove());
  assert.ok(actual.equals(native), `Header glyphs differ from native rendering in ${locale}`);
}

let browser;
try {
  browser = await chromium.launch({ executablePath: process.env.CHROMIUM_EXECUTABLE });
  const layout = await browser.newPage();
  await layout.goto(origin);
  await layout.setViewportSize({ width: 1440, height: 900 });
  const github = layout.locator('.nav-github-link');
  assert.equal(await github.locator('svg').count(), 1);
  assert.equal(await github.locator(':scope > svg:first-child + span:last-child').count(), 1);
  assert.equal(await github.evaluate(el => getComputedStyle(el, '::after').content), 'none');
  for (const icon of await layout.locator('.frame-links a svg, .frame-actions a svg').all()) {
    assert.deepEqual(await icon.evaluate(el => {
      const css = getComputedStyle(el);
      return [css.width, css.height, css.margin];
    }), ['18px', '18px', '0px']);
  }
  for (const locale of ['zh-TW', 'en']) await checkTypography(layout, locale);
  console.log('PASS native header rendering and icons (EN / 繁中)');
  assert.deepEqual(await layout.locator('.frame-bar > *').evaluateAll(items =>
    items.map(item => [...item.classList].find(name => name.startsWith('frame-')))),
    ['frame-brand', 'frame-links', 'frame-actions', 'frame-toggle']);
  for (const width of [1440, 1280, 1279, 901, 900, 390]) {
    await layout.setViewportSize({ width, height: 844 });
    const span = Math.min(1280, width - 48);
    const frames = await layout.locator('header > .site-frame, main > section > .site-frame, footer > .site-frame')
      .evaluateAll(items => items.map(item => [item.getBoundingClientRect().x, item.clientWidth]));
    assert.deepEqual(frames, Array(7).fill([(width - span) / 2, span]));
    const art = await layout.locator('.hero-art-panel').boundingBox();
    assert.ok(Math.abs(art.width - (width <= 900 ? span : (span - 48) * 0.45)) < 0.1);
    assert.ok(Math.abs(art.x + art.width - (width + span) / 2) < 0.1);
    assert.equal((await layout.locator('.frame-bar').boundingBox()).height, 64);
    const toggle = layout.locator('#nav-toggle');
    assert.equal(await toggle.isVisible(), width < 1280);
    if (width < 1280) {
      await toggle.click();
      assert.ok(await layout.locator('.frame-links a').first().isVisible());
      assert.ok(await layout.locator('[data-nav-demo]').isVisible());
      await layout.keyboard.press('Escape');
      assert.ok(await toggle.evaluate(el => el === document.activeElement));
      assert.equal(await layout.locator('.frame-actions').isVisible(), false);
    }
  }
  await layout.close();
  console.log('PASS website frame and menu breakpoints');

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
    await frame.getByPlaceholder(/^(名稱、slug 或類型|Name, slug or type)$/).fill('member');
    await frame.getByText('@lib/member-login').first().waitFor();
    const menu = page.locator('#nav-toggle');
    if (await menu.isVisible()) await menu.click();
    await page.locator('[data-locale="zh-TW"]').click();
    await page.locator('html[lang="zh-TW"]').waitFor();
    if (await menu.isVisible()) await page.keyboard.press('Escape');
    assert.equal(await page.locator('.feature-tabs [aria-selected=true]').innerText(), '共用步驟庫');
    assert.equal(await page.locator('.feature-tabs [role=tab]').count(), 3);
    await page.locator('#feature-catalog').press('Home');
    await frame.locator('#root:not([inert]) #author-message').waitFor();
    await page.keyboard.press('ArrowLeft');
    await frame.getByPlaceholder(/^(名稱、slug 或類型|Name, slug or type)$/).waitFor();
    await page.locator('#feature-workspace').click();
    await frame.locator('#workspace-overview-title').waitFor();
    await page.locator('#feature-workspace').press('End');
    await frame.getByPlaceholder(/^(名稱、slug 或類型|Name, slug or type)$/).waitFor();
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
