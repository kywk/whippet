import assert from 'node:assert/strict';

export async function checkRailToggle(page, expanded) {
  const rail = page.locator('#app-rail');
  // A click leaves the pointer on the toggle; measure its resting style.
  await page.mouse.move(0, 0);
  const toggle = page.locator('.rail-toggle');
  const bar = await page.locator('.rail-bar').boundingBox();
  const button = await toggle.boundingBox();
  const icon = toggle.locator('svg');
  const svg = await icon.boundingBox();
  assert.equal(bar.height, 64);
  assert.equal(button.x - (await rail.boundingBox()).width, 20);
  assert.ok(Math.abs(button.y + button.height / 2 - bar.y - bar.height / 2) <= 0.5);
  assert.deepEqual([button.width, button.height, svg.width, svg.height], [36, 36, 22, 22]);
  await toggle.evaluate(el => Promise.all(el.getAnimations().map(animation => animation.finished)));
  assert.deepEqual(await toggle.evaluate(el => {
    const css = getComputedStyle(el);
    return [css.borderWidth, css.borderRadius, css.borderColor, css.backgroundColor];
  }), ['1px', '8px', 'rgb(223, 229, 236)', 'rgb(255, 255, 255)']);
  assert.deepEqual(await icon.evaluate(el =>
    ['viewBox', 'fill', 'stroke', 'stroke-width', 'stroke-linecap', 'stroke-linejoin'].map(key => el.getAttribute(key))),
  ['0 0 24 24', 'none', 'currentColor', '1.8', 'round', 'round']);
  const path = icon.locator('path');
  assert.equal(await path.getAttribute('d'), expanded
    ? 'M3 5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2ZM9 3v18m6-12-3 3 3 3'
    : 'M3 5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2ZM9 3v18m4-12 3 3-3 3');
  const name = expanded ? '收合左側欄' : '展開左側欄';
  assert.equal(await toggle.getAttribute('aria-expanded'), String(expanded));
  assert.equal(await toggle.getAttribute('aria-label'), name);
  assert.equal(await toggle.getAttribute('title'), name);
  assert.ok(await toggle.and(page.getByRole('button', { name, exact: true })).isVisible());
}
