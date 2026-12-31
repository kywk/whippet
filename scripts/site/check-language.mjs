// Interface language: switching, persistence, kept input, <html lang>, leftover Chinese and clipped labels.
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { visitDemo } from './demo-scenes.mjs';

const cjk = /[\u3400-\u9fff\u3000-\u303f\uff00-\uffef]/;
const source = await readFile(new URL('../../apps/web/src/demoApi.ts', import.meta.url), 'utf8')
  + await readFile(new URL('../../apps/web/src/demoMain.tsx', import.meta.url), 'utf8');
// Synthetic records stay in Chinese. Longest first, so a short record cannot split a longer one.
const records = [...new Set([...source.matchAll(/'((?:[^'\\\n]|\\.)*)'|`((?:[^`\\]|\\.)*)`/g)]
  .flatMap(([, quoted, template]) => (quoted ?? template).split(/\$\{[^}]*\}|\\n|\n/))
  .map(text => text.replace(/\\(.)/g, '$1').replace(/^(?:[\s#>*-]|\d+\. )+|\s+$/g, '')).filter(text => cjk.test(text)))].sort((a, b) => b.length - a.length);

const leftovers = texts => texts.map(text => records.reduce((rest, record) => rest.replaceAll(record, ''), text)).filter(text => cjk.test(text));

async function auditEnglish(page, scene) {
  const { texts, clipped, overflow } = await page.evaluate(() => {
    const texts = [document.title], clipped = [];
    for (const el of document.querySelectorAll('body *')) {
      if (el.closest('script, style, .ds-option[lang]')) continue;
      for (const name of ['aria-label', 'title', 'placeholder', 'alt']) if (el.hasAttribute(name)) texts.push(el.getAttribute(name));
      for (const node of el.childNodes) if (node.nodeType === Node.TEXT_NODE && node.data.trim()) texts.push(node.data.trim());
      if (!el.matches('button, .ds-tab, .ds-badge, .badge, th, label, .rail-tools-panel *') || !el.checkVisibility()) continue;
      const css = getComputedStyle(el);
      if (css.overflowX !== 'visible' && el.scrollWidth > el.clientWidth + 1 && el.clientWidth > 1 && !el.matches('.test-item, .test-item *')) clipped.push(el.textContent);
    }
    return { texts, clipped, overflow: document.documentElement.scrollWidth - innerWidth };
  });
  const where = `${scene} at ${page.viewportSize().width}px`;
  assert.deepEqual([...new Set(leftovers(texts))], [], `leftover Chinese in ${where}`);
  assert.deepEqual(texts.filter(text => /\{\w+(, number)?\}/.test(text)), [], `unfilled parameters in ${where}`);
  assert.deepEqual(clipped, [], `clipped labels in ${where}`);
  assert.ok(overflow <= 0, `horizontal overflow in ${where}`);
}

export async function checkDemoLanguage(browser, origin) {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, reducedMotion: 'reduce', colorScheme: process.env.LANGUAGE_SCHEME ?? 'light' });
  const page = await context.newPage();
  page.setDefaultTimeout(8000);
  const errors = [];
  page.on('pageerror', error => errors.push(error.message));
  const option = name => page.getByRole('button', { name, exact: true });
  const lang = () => page.locator('html').getAttribute('lang');
  const stored = () => page.evaluate(() => localStorage.getItem('dogstack.locale'));

  await page.goto(origin + '/demo/');
  assert.equal(await lang(), 'zh-TW', 'Traditional Chinese is the default');
  await page.locator('#login-key').fill('draft');
  await option('顯示設定').click();
  await option('English').click();
  await page.getByRole('heading', { name: 'Sign in to Whippet' }).waitFor();
  assert.equal(await option('English').getAttribute('aria-pressed'), 'true');
  assert.ok(await page.locator('#login-preferences').isVisible(), 'the menu stays open');
  assert.equal(await page.locator('#login-key').inputValue(), 'draft');
  assert.equal(await lang(), 'en');
  await page.reload();
  await page.getByRole('heading', { name: 'Sign in to Whippet' }).waitFor();

  await visitDemo(page, origin, 'en', async scene => {
    await auditEnglish(page, scene);
    if (process.env.LANGUAGE_SCREENS) await page.screenshot({ path: `${process.env.LANGUAGE_SCREENS}/${page.viewportSize().width}-${scene}.png` });
  });

  // Switching from the sidebar redraws every pane and keeps unsent text.
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(origin + '/demo/?workspace=ws-shop&test=test-checkout');
  await page.getByRole('tab', { name: /Edit test/ }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Continue editing', exact: true }).click();
  await page.locator('#author-message').fill('unsent draft');
  await page.locator('.rail-tools-trigger').click();
  await option('繁體中文').click();
  await page.getByRole('tab', { name: '驗證與發佈' }).waitFor();
  assert.ok(await page.locator('#rail-tools').isVisible());
  assert.equal(await page.locator('#author-message').inputValue(), 'unsent draft');
  const visible = await page.locator('body').innerText();
  for (const text of ['Validate and publish', 'Script changes', 'Edit test', 'Add test', 'Step 4 of 4']) assert.ok(!visible.includes(text), `"${text}" is still in English`);
  assert.equal(await stored(), 'zh-TW');

  // A pinned page ignores the stored choice and does not change it.
  await page.goto(origin + '/demo/?lang=en');
  await page.locator('#workspace-overview-title').waitFor();
  assert.equal(await lang(), 'en');
  assert.equal(await stored(), 'zh-TW');
  assert.deepEqual(errors, []);
  await context.close();
  console.log('PASS language: switch, stored choice, kept input, pinned page and English on every Demo screen');
}
