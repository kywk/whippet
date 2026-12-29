import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';

const axeSource = await readFile(new URL('../node_modules/axe-core/axe.min.js', import.meta.url), 'utf8');

const sizes = [[1440, 900], [390, 844], [1280, 800], [1024, 768], [1920, 1080]];

// WCAG 2.2 A/AA. An open menu covers other controls on purpose, so audit only the menu.
async function auditAccessibility(page, scene) {
  await page.evaluate(axeSource);
  const problems = await page.evaluate(async root => {
    const { violations } = await window.axe.run(root, { runOnly: ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa', 'best-practice'] });
    return violations.flatMap(rule => rule.nodes.map(node => `${rule.id}: ${node.target.join(' ')} · ${node.any[0]?.message ?? rule.help}`));
  }, scene === 'menu' ? '#rail-tools' : 'html');
  assert.deepEqual(problems, [], `accessibility in ${scene} at ${page.viewportSize().width}px`);
}

async function capture(page, scene) {
  const { width } = page.viewportSize();
  await auditAccessibility(page, scene);
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), scene + width);
  if (process.env.UI_SCREENS) await page.screenshot({
    path: process.env.UI_SCREENS + '/whippet-' + scene + '-' + width + '.png',
    animations: 'disabled',
  });
}

export async function checkPage(page, scene) {
  const initial = page.viewportSize();
  // Reflow at the effective CSS viewport of a 1440 × 900 screen at 200%.
  await page.setViewportSize({width: 720, height: 450});
  if (scene === 'login') {
    assert.ok(await page.locator('.login-brand').isHidden());
    assert.ok(await page.locator('.login-button').isVisible());
  }
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
  for (const [width, height] of sizes) {
    await page.setViewportSize({ width, height });
    if (scene === 'login') {
      const image = page.locator('.login-illustration');
      await image.evaluate(img => img.decode());
      const form = await page.locator('.login-form').boundingBox();
      assert.ok(form.width <= 400 && form.y + form.height <= height);
      assert.equal((await page.locator('.login-button').boundingBox()).height, 48);
      assert.equal(form.x > (await image.boundingBox()).x, width > 800);
    }
    await capture(page, scene);
  }
  await page.setViewportSize(initial);
}

async function checkRailTooltip(page, rail, shortcut) {
  const home = rail.getByRole('button', { name: /^Whippet · .+ · 工作區首頁$/ });
  // Hit-test the label outside the scrollport. Generated text alone can still be clipped.
  const probe = await page.addStyleTag({ content: '.rail-shortcuts button::after { pointer-events: auto !important; }' });
  const checkTooltip = async () => {
    const label = await shortcut.evaluate(el => {
      const { right, top, height } = el.getBoundingClientRect();
      return document.elementFromPoint(right + 56, top + height / 2) === el
        ? getComputedStyle(el, '::after').content : '';
    });
    assert.match(label, /測試案例/);
  };
  await shortcut.hover();
  await checkTooltip();
  await page.mouse.move(700, 24);
  await home.focus();
  assert.ok(await home.evaluate(el => el === document.activeElement));
  await page.keyboard.press('Tab');
  assert.ok(await shortcut.evaluate(el => el === document.activeElement && el.matches(':focus-visible') && !el.matches(':hover')));
  await checkTooltip();
  await probe.evaluate(el => el.remove());
}

export async function checkNavigation(page) {
  const trigger = page.locator('.rail-tools-trigger');
  const panel = page.locator('#rail-tools');
  const toggle = page.locator('.rail-toggle');
  const rail = page.locator('#app-rail');
  const shortcut = page.getByRole('button', { name: '測試案例', exact: true });
  const drawer = page.locator('.drawer-trigger');
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.setViewportSize({width: 720, height: 450});
  await drawer.click();
  await trigger.click();
  await panel.waitFor();
  const bounds = await panel.boundingBox();
  assert.ok(bounds.y >= 0 && bounds.y + bounds.height <= 450);
  await page.keyboard.press('Escape');
  await page.keyboard.press('Escape');
  await rail.waitFor({state: 'hidden'});
  for (const [width, height] of sizes) {
    await page.setViewportSize({ width, height });
    const mobile = width <= 960;
    if (mobile) await rail.waitFor({ state: 'hidden' });
    else await page.waitForFunction(w => document.querySelector('#app-rail').clientWidth === w, width >= 1280 ? 248 : 68);
    if (!mobile) {
      const expanded = width >= 1280;
      const bar = await page.locator('.rail-bar').boundingBox();
      const button = await toggle.boundingBox();
      const icon = toggle.locator('svg');
      const svg = await icon.boundingBox();
      assert.equal(bar.height, 64);
      assert.equal(button.x - (await rail.boundingBox()).width, 20);
      assert.ok(Math.abs(button.y + button.height / 2 - bar.y - bar.height / 2) <= 0.5);
      assert.deepEqual([button.width, button.height, svg.width, svg.height], [36, 36, 20, 20]);
      assert.deepEqual(await toggle.evaluate(el => {
        const css = getComputedStyle(el);
        return [css.borderWidth, css.borderRadius, css.borderColor, css.backgroundColor];
      }), ['1px', '8px', 'rgb(223, 229, 236)', 'rgb(255, 255, 255)']);
      assert.deepEqual(await icon.evaluate(el =>
        ['viewBox', 'fill', 'stroke', 'stroke-width', 'stroke-linecap', 'stroke-linejoin'].map(key => el.getAttribute(key))),
      ['0 0 20 20', 'none', 'currentColor', '1.6', 'round', 'round']);
      assert.equal(await icon.locator('rect[x="3"][y="4"][width="14"][height="12"][rx="2"]').count(), 1);
      assert.equal(await icon.locator('path').getAttribute('d'), 'M7.5 4v12');
      assert.equal(await toggle.getAttribute('aria-expanded'), String(expanded));
      assert.equal(await toggle.getAttribute('aria-label'), expanded ? '收合左側欄' : '展開左側欄');
      assert.deepEqual(await rail.locator('.rail-logo').evaluate(el => {
        const css = getComputedStyle(el);
        return [css.borderWidth, css.padding, css.boxShadow, css.backgroundColor];
      }), ['0px', '0px', 'none', 'rgba(0, 0, 0, 0)']);
    }
    await capture(page, 'home');
    if (width === 1024) {
      await page.setViewportSize({ width, height: 450 });
      await checkRailTooltip(page, rail, shortcut);
      await page.setViewportSize({ width, height });
    }
    if (mobile) {
      await drawer.click();
      await capture(page, 'rail');
    }
    await trigger.click();
    await panel.waitFor();
    assert.equal(await panel.getByText('全站管理').count(), 0);
    assert.ok(await panel.getByText('工作區設定').isVisible());
    const box = await panel.boundingBox();
    assert.ok(box.y >= 0 && box.x + box.width <= width);
    assert.ok(box.y + box.height <= height);
    const side = await rail.boundingBox();
    if (side.width === 68) {
      assert.ok(box.x >= side.width && box.width >= 220);
    } else {
      assert.equal(box.x, (await trigger.boundingBox()).x);
      assert.deepEqual([box.x - side.x, side.width - box.width], [14, 28]);
    }
    await capture(page, 'menu');
    await page.keyboard.press('Escape');
    await panel.waitFor({ state: 'hidden' });
    assert.ok(await trigger.evaluate(el => el === document.activeElement));
    if (mobile) {
      await page.keyboard.press('Escape');
      await rail.waitFor({ state: 'hidden' });
      assert.ok(await drawer.evaluate(el => el === document.activeElement));
    }
  }
  await page.setViewportSize({width: 1440, height: 900});
  await toggle.click();
  assert.equal((await rail.boundingBox()).width, 68);
  await capture(page, 'collapsed');
  await checkRailTooltip(page, rail, shortcut);
  await trigger.click();
  await page.mouse.click(700, 24);
  await panel.waitFor({ state: 'hidden' });
  await shortcut.click();
  await page.waitForFunction(() => document.activeElement.type === 'search');
  await page.setViewportSize({width: 1024, height: 768});
  assert.equal((await rail.boundingBox()).width, 248);
  await page.setViewportSize({width: 1440, height: 900});
}
