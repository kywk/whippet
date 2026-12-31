// Walk every synthetic Demo screen in one interface language. Shared by the theme and language checks.
const words = {
  'zh-TW': { tests: '測試列表', viewVersion: '檢視版本 1', edit: /調整測試/, resume: '繼續調整', changes: '查看腳本差異', loading: '正在載入腳本差異', panels: ['腳本', '驗證與發佈', '紀錄與畫面', '背景'] },
  en: { tests: 'Tests', viewVersion: 'View version 1', edit: /Edit test/, resume: 'Continue editing', changes: 'View script changes', loading: 'Loading script changes', panels: ['Script', 'Validate and publish', 'Runs and screens', 'Background'] },
};

export async function visitDemo(page, origin, locale, visit) {
  const word = words[locale];
  const button = name => page.getByRole('button', { name, exact: true });
  for (const width of [1440, 390]) {
    await page.setViewportSize({ width, height: width === 390 ? 844 : 900 });
    await page.goto(origin + '/demo/');
    if (width === 1440) await page.locator('.login-button').waitFor();
    if (await page.locator('.login-button').count()) {
      await visit('login');
      await page.locator('#dev-identity').selectOption('dev-admin');
      await page.locator('.login-button').click();
    }
    await page.locator('#workspace-overview-title').waitFor();
    await visit('home');
    if (width === 390) await button(word.tests).click();
    await page.locator('.rail-tools-trigger').click();
    await visit('menu');
    await page.keyboard.press('Escape');

    await page.goto(origin + '/demo/?workspace=ws-shop&test=test-checkout');
    await page.locator('.versions-section .version-list').waitFor();
    await visit('test');
    await button(word.viewVersion).click();
    await page.locator('.version-details-meta').first().waitFor();
    await visit('version');
    await page.keyboard.press('Escape');
    await page.getByRole('tab', { name: word.edit }).click();
    await page.getByRole('dialog').getByRole('button', { name: word.resume, exact: true }).waitFor();
    await visit('dialog');
    await page.getByRole('dialog').getByRole('button', { name: word.resume, exact: true }).click();
    await page.locator('#author-message').waitFor();
    await page.locator('summary', { hasText: word.changes }).first().click();
    await page.locator('.script-change[aria-label]').first().getByText(word.loading).waitFor({ state: 'hidden' });
    await page.locator('.diff, .code-comparison').first().scrollIntoViewIfNeeded();
    await visit('conversation');
    if (width === 390) await page.locator('.side-toggle').click();
    for (const [index, name] of word.panels.entries()) {
      await page.getByRole('tab', { name }).click();
      await visit('panel-' + (index + 1));
    }
    for (const view of ['settings', 'catalog', 'members', 'archive']) {
      await page.goto(origin + '/demo/?workspace=ws-shop&view=' + view);
      await page.locator('main h1').first().waitFor();
      await page.locator('.loading-state').waitFor({ state: 'hidden' });
      await visit(view);
    }
    for (const view of ['workspaces', 'create', 'roles', 'managers', 'agents', 'workspace&workspace=ws-shop', 'members&workspace=ws-shop']) {
      await page.goto(origin + '/demo/?admin=' + view);
      await page.locator('main h1').first().waitFor();
      await page.locator('.loading-state').first().waitFor({ state: 'hidden' });
      await visit('admin-' + view.split('&')[0]);
    }
  }
}
