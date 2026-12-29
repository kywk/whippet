import assert from 'node:assert/strict';
import { checkRailToggle } from '../../apps/web/scripts/check-rail-toggle.mjs';
import { join } from 'node:path';

export async function checkDemoRail(browser, origin) {
  for (const id of ['dev-qa', 'dev-workspace-admin', 'dev-site-admin', 'dev-admin']) {
    const page = await browser.newPage({ viewport: { width: 1440, height: 900 }, reducedMotion: 'reduce' });
    page.setDefaultTimeout(6000);
    const site = id === 'dev-admin' || id === 'dev-site-admin';
    const capture = async name => {
      if (id === 'dev-admin' && process.env.WHIPPET_RAIL_OUT) {
        await page.screenshot({ path: join(process.env.WHIPPET_RAIL_OUT, name + '.png') });
      }
    };
    await page.goto(origin + '/demo/');
    await page.selectOption('#dev-identity', id);
    await page.click('.login-button');
    await page.locator('#workspace-overview-title').waitFor();
    const rail = page.locator('#app-rail');
    const trigger = rail.locator('.rail-tools-trigger');
    const panel = rail.locator('#rail-tools');
    const toggle = page.locator('.rail-toggle');
    const menu = async (x, width) => {
      await trigger.press('Enter');
      await panel.waitFor();
      const box = await panel.boundingBox();
      assert.deepEqual([box.x, box.width], [x, width]);
      assert.ok(box.y >= 0 && box.y + box.height <= page.viewportSize().height);
      assert.ok(await panel.evaluate(el => el.scrollWidth <= el.clientWidth));
    };
    assert.equal((await rail.boundingBox()).width, 248);
    await checkRailToggle(page, true);
    await capture('open');
    await menu(14, 220);
    await capture('menu');
    const admin = panel.getByRole('button', { name: '全站管理' });
    assert.equal(await admin.count(), Number(site));
    assert.equal(await panel.getByText('工作區設定').count(), Number(id !== 'dev-qa'));
    await page.keyboard.press('Escape');
    await panel.waitFor({ state: 'hidden' });
    await toggle.press('Space');
    assert.equal((await rail.boundingBox()).width, 68);
    assert.equal(await rail.locator('.rail-home').getAttribute('aria-current'), 'page');
    await checkRailToggle(page, false);
    await capture('collapsed');
    await menu(74, 288);
    await page.mouse.click(700, 24);
    await panel.waitFor({ state: 'hidden' });
    await toggle.press('Enter');
    await page.setViewportSize({ width: 1024, height: 300 });
    await menu(14, 220);
    assert.equal((await page.locator('.rail-bar').boundingBox()).height, 64);
    await panel.getByText('登出').scrollIntoViewIfNeeded();
    assert.ok(await panel.evaluate(el => el.scrollTop > 0));
    await page.keyboard.press('Escape');
    await page.setViewportSize({ width: 390, height: 844 });
    const drawer = page.locator('.drawer-trigger');
    await drawer.click();
    await rail.waitFor();
    await menu(14, 292);
    await page.keyboard.press('Escape');
    await panel.waitFor({ state: 'hidden' });
    await page.keyboard.press('Escape');
    await rail.waitFor({ state: 'hidden' });
    assert.ok(await drawer.evaluate(el => el === document.activeElement));
    if (site) {
      await page.setViewportSize({ width: 1440, height: 900 });
      // Let the breakpoint listener dismiss the old drawer popover before reopening.
      await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
      await menu(14, 220);
      await admin.click();
      await page.locator('.admin-nav [aria-current]').waitFor();
      assert.equal(await page.locator('.admin-nav a[aria-label="全站角色"]').count(), Number(id === 'dev-admin'));
      await menu(14, 220);
      await page.keyboard.press('Escape');
      await checkRailToggle(page, true);
      await toggle.press('Enter');
      await checkRailToggle(page, false);
      await menu(74, 288);
    }
    await page.close();
    console.log('PASS Demo rail', id);
  }
}
