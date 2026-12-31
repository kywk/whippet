// Theme choice, persistence, system preference and dark contrast on the synthetic Demo.
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';

const axeSource = await readFile(new URL('../../apps/web/node_modules/axe-core/axe.min.js', import.meta.url), 'utf8');

/** Text contrast, large light areas left over from the light theme, and control outlines. */
async function auditDark(page, scene) {
  await page.evaluate(axeSource);
  const problems = await page.evaluate(async () => {
    const { violations } = await window.axe.run('html', { runOnly: ['color-contrast'] });
    const found = violations.flatMap(rule => rule.nodes.map(node => `${node.target.join(' ')} · ${node.any[0]?.message}`));
    const canvas = document.createElement('canvas').getContext('2d', { willReadFrequently: true });
    const read = color => {
      canvas.clearRect(0, 0, 1, 1); canvas.fillStyle = color; canvas.fillRect(0, 0, 1, 1);
      const [r, g, b, a] = canvas.getImageData(0, 0, 1, 1).data;
      const [x, y, z] = [r, g, b].map(v => v / 255).map(v => v <= .04045 ? v / 12.92 : ((v + .055) / 1.055) ** 2.4);
      return { alpha: a / 255, light: .2126 * x + .7152 * y + .0722 * z };
    };
    const name = el => `${el.tagName.toLowerCase()}.${[...el.classList].join('.')}`;
    const backdrop = el => {
      for (let node = el; node; node = node.parentElement) {
        const { alpha, light } = read(getComputedStyle(node).backgroundColor);
        if (alpha > .9) return light;
      }
      return 0;
    };
    for (const el of document.querySelectorAll('body *')) {
      if (!el.checkVisibility({ visibilityProperty: true, opacityProperty: true })) continue;
      const { width, height } = el.getBoundingClientRect();
      const css = getComputedStyle(el);
      const fill = read(css.backgroundColor);
      if (width * height > 8000 && fill.alpha > .5 && fill.light > .3 && !el.matches('.ds-art, .button.primary, .rail-primary')) found.push(`light area ${name(el)}`);
      if (el.matches('.text-input, textarea:not(.composer-box textarea), .composer-box') && !el.matches(':disabled')) {
        const [a, b] = [read(css.borderTopColor).light, backdrop(el.parentElement)].sort((x, y) => y - x);
        if ((a + .05) / (b + .05) < 3) found.push(`faint outline ${name(el)} ${((a + .05) / (b + .05)).toFixed(2)}`);
      }
    }
    return found;
  });
  assert.deepEqual(problems, [], `dark theme in ${scene} at ${page.viewportSize().width}px`);
}

export async function checkDemoTheme(browser, origin) {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, colorScheme: 'light', reducedMotion: 'reduce' });
  const page = await context.newPage();
  page.setDefaultTimeout(8000);
  const errors = [];
  page.on('pageerror', error => errors.push(error.message));
  const ground = () => page.evaluate(() => getComputedStyle(document.documentElement).backgroundColor);
  const light = 'rgb(245, 247, 250)', dark = 'rgb(17, 22, 27)';
  const option = name => page.getByRole('button', { name, exact: true });
  const audit = async scene => {
    await auditDark(page, scene);
    if (process.env.THEME_SCREENS) await page.screenshot({ path: `${process.env.THEME_SCREENS}/dark-${page.viewportSize().width}-${scene}.png` });
  };

  await page.goto(origin + '/demo/');
  const settings = option('顯示設定');
  await settings.click();
  assert.equal(await option('系統').getAttribute('aria-pressed'), 'true');
  assert.equal(await ground(), light);
  // Following the system reacts without a reload.
  await page.emulateMedia({ colorScheme: 'dark' });
  assert.equal(await ground(), dark);
  await page.emulateMedia({ colorScheme: 'light' });
  // Choosing keeps the menu open and what was typed.
  await page.keyboard.press('Escape');
  await page.locator('#login-key').fill('draft');
  await settings.click();
  await option('深色').click();
  assert.equal(await option('深色').getAttribute('aria-pressed'), 'true');
  assert.equal(await page.locator('#login-key').inputValue(), 'draft');
  assert.equal(await ground(), dark);
  await audit('login-menu');
  await page.reload();
  assert.equal(await ground(), dark, 'the choice survives a reload');

  for (const width of [1440, 390]) {
    await page.setViewportSize({ width, height: width === 390 ? 844 : 900 });
    await page.goto(origin + '/demo/');
    if (width === 1440) await page.locator('.login-button').waitFor();
    if (await page.locator('.login-button').count()) {
      await audit('login');
      await page.locator('#dev-identity').selectOption('dev-admin');
      await page.locator('.login-button').click();
    }
    await page.locator('#workspace-overview-title').waitFor();
    await audit('home');
    if (width === 390) await option('測試列表').click();
    await page.locator('.rail-tools-trigger').click();
    assert.equal(await page.locator('#rail-tools').getByRole('button', { name: '深色' }).getAttribute('aria-pressed'), 'true');
    await audit('menu');
    await page.keyboard.press('Escape');

    await page.goto(origin + '/demo/?workspace=ws-shop&test=test-checkout');
    const edit = page.getByRole('tab', { name: /調整測試/ });
    await page.locator('.versions-section .version-list').waitFor();
    await audit('test');
    await option('檢視版本 1').click();
    await page.locator('.version-details-meta').first().waitFor();
    await audit('version');
    await page.keyboard.press('Escape');
    await edit.click();
    await option('繼續調整').waitFor();
    await audit('dialog');
    await option('繼續調整').click();
    await page.locator('#author-message').waitFor();
    await page.locator('summary', { hasText: '查看腳本差異' }).first().click();
    await page.locator('.script-change[aria-label]').first().getByText('正在載入腳本差異').waitFor({ state: 'hidden' });
    await page.locator('.diff, .code-comparison').first().scrollIntoViewIfNeeded();
    await audit('conversation');
    if (width === 390) await page.locator('.side-toggle').click();
    for (const name of ['腳本', '驗證與發佈', '紀錄與畫面', '背景']) {
      await page.getByRole('tab', { name }).click();
      await audit('panel-' + name);
    }
    for (const view of ['settings', 'catalog', 'members', 'archive']) {
      await page.goto(origin + '/demo/?workspace=ws-shop&view=' + view);
      await page.locator('main h1').first().waitFor();
      await page.locator('.loading-state').waitFor({ state: 'hidden' });
      await audit(view);
    }
    for (const view of ['workspaces', 'roles', 'managers', 'agents']) {
      await page.goto(origin + '/demo/?admin=' + view);
      await page.locator('main h1').first().waitFor();
      await page.locator('.loading-state').first().waitFor({ state: 'hidden' });
      await audit('admin-' + view);
    }
  }

  // A pinned page ignores the stored choice and does not change it.
  await page.goto(origin + '/demo/?theme=light');
  assert.equal(await ground(), light);
  assert.equal(await page.evaluate(() => localStorage.getItem('dogstack.theme')), 'dark');
  assert.deepEqual(errors, []);
  await context.close();
  console.log('PASS theme: system, stored choice, pinned preview and dark contrast at 1440 and 390px');
}
