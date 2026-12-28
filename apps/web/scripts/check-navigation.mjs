// Shareable links, browser history, page titles and the search shortcut.
// Run against a local production preview. All API responses are synthetic.
import assert from 'node:assert/strict';
const { chromium } = await import(process.env.PLAYWRIGHT_MODULE ?? new URL('../../../runtimes/worker/node_modules/playwright/index.mjs', import.meta.url));
const web = new URL(process.env.WEB_URL ?? 'http://127.0.0.1:5187');
assert.equal(web.hostname, '127.0.0.1');
const id = n => '00000000-0000-4000-8000-' + String(n).padStart(12, '0');
const permissions = { manageTests: true, manageSettings: true, manageMembers: true, manageWorkspaceAdmins: false, manageAgentTokens: false };
const user = { id: 'dev-site-admin', name: 'Site Manager', role: 'site_admin', permissions: { createWorkspace: true, manageUsers: false, manageSuperAdmins: false, manageSiteWorkspaces: true } };
const workspaces = [[1, '購物網站'], [2, '會員中心']].map(([n, name]) => ({
  id: id(n), name, settings: null, siteReadiness: [], management: { state: 'active', revision: 1, archiveMode: null, archiveStartedAt: null, archivedAt: null },
  revision: 1, authorizationRevision: 1, lifecycle: 'active', scopeStatus: 'confirmed', conversationId: 'chat-' + n, activeRunId: null, currentProposal: null,
  defaultTestUrl: '', timeoutMs: 60000, sites: [], roles: [], secretsAvailable: false, permissions,
  capabilities: Object.fromEntries(['aiExploration', 'aiExecution', 'manualExecution', 'credentialLogin'].map(k => [k, { available: true, reason: null }])),
}));
const tests = new Map(workspaces.map((item, i) => [item.id, ['登入', '結帳'].map((name, j) => ({
  id: id(10 * (i + 1) + j), workspaceId: item.id, kind: 'test', name: `${item.name}${name}`, description: '', tags: [], publishedVersionId: id(100 + 10 * i + j) }))]));

const browser = await chromium.launch({ headless: true, executablePath: process.env.CHROMIUM_EXECUTABLE });
const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
page.setDefaultTimeout(6000);
const errors = [];
page.on('pageerror', error => errors.push(error.message));
await page.route('**/api/**', route => {
  const { pathname, searchParams } = new URL(route.request().url());
  if (pathname === '/api/me') return route.fulfill({ json: { user } });
  if (pathname === '/api/workspaces') return route.fulfill({ json: { items: workspaces } });
  if (pathname === '/api/admin/workspaces') return route.fulfill({ json: { items: workspaces, nextAfter: null } });
  const list = pathname.match(/^\/api\/workspaces\/([^/]+)\/tests$/);
  if (list) return route.fulfill({ json: { items: tests.get(list[1]) } });
  if (pathname.endsWith('/run-activity')) {
    if (searchParams.get('view') === 'formal') return route.fulfill({ json: { items: [], weekly: { total: 0, passed: 0, unsuccessful: 0 }, nextAfter: null } });
    return route.fulfill({ json: searchParams.get('view') === 'changes'
      ? { items: [], testIds: [], completed: [], formalChanged: false, cursor: 'next', hasMore: false }
      : { items: [], testIds: [], cursor: 'initial', nextAfter: null } });
  }
  return route.fulfill({ status: 404, json: { error: { code: 'NOT_FOUND', message: '測試替身未提供' } } });
});

const [shop, member] = workspaces;
const [login, checkout] = tests.get(shop.id);
const row = test => page.locator('.test-list .test-item', { hasText: test.name });
const at = async (query, title) => {
  await page.waitForURL(url => url.search === query);
  await page.waitForFunction(value => document.title === value, `${title} · Whippet`);
};
const shopHome = `?workspace=${shop.id}`;
try {
  await page.goto(web.href);
  await at(shopHome, shop.name);
  const entries = await page.evaluate(() => history.length);

  await row(login).click();
  await at(`${shopHome}&test=${login.id}`, `${login.name} · ${shop.name}`);
  await row(checkout).click();
  await at(`${shopHome}&test=${checkout.id}`, `${checkout.name} · ${shop.name}`);
  assert.equal(await page.evaluate(() => history.length), entries + 2, 'one history entry per visited page');
  await page.goBack();
  await at(`${shopHome}&test=${login.id}`, `${login.name} · ${shop.name}`);
  await page.locator('.test-item.selected', { hasText: login.name }).waitFor();
  await page.goBack();
  await at(shopHome, shop.name);
  await page.locator('.workspace-overview').waitFor();
  await page.goForward();
  await at(`${shopHome}&test=${login.id}`, `${login.name} · ${shop.name}`);

  // In-page anchors also emit popstate and must not leave the current page.
  await page.evaluate(() => { location.hash = 'main'; });
  await page.locator('.test-item.selected', { hasText: login.name }).waitFor();

  // Workspace switches and site administration share the same history.
  await page.getByRole('button', { name: '更多功能', exact: true }).click();
  await page.getByRole('button', { name: member.name, exact: true }).click();
  await at(`?workspace=${member.id}`, member.name);
  await page.getByRole('button', { name: '更多功能', exact: true }).click();
  await page.getByRole('button', { name: '全站管理', exact: true }).click();
  await page.waitForURL(url => url.searchParams.get('admin') === 'workspaces');
  await page.goBack();
  await at(`?workspace=${member.id}`, member.name);

  // A shared link opens its test in a fresh tab; reload keeps the same page.
  const [, target] = tests.get(member.id);
  await page.goto(new URL(`?workspace=${member.id}&test=${target.id}`, web).href);
  await page.locator('.test-item.selected', { hasText: target.name }).waitFor();
  await page.goto(new URL(`?workspace=${member.id}&view=archive`, web).href);
  await at(`?workspace=${member.id}&view=archive`, `已封存測試 · ${member.name}`);
  await page.reload();
  await at(`?workspace=${member.id}&view=archive`, `已封存測試 · ${member.name}`);

  // An unavailable test explains itself instead of silently showing the overview.
  await page.goto(new URL(`?workspace=${member.id}&test=${id(999)}`, web).href);
  await page.getByText(/^找不到這項測試/).waitFor();

  // The shortcut works from every rail state; Enter opens the first match.
  const search = page.getByRole('searchbox', { name: '搜尋測試' });
  const focused = () => page.waitForFunction(() => document.activeElement?.matches('.rail input[type=search]'));
  await page.keyboard.press('Control+k');
  await focused();
  await page.getByRole('button', { name: '收合左側欄', exact: true }).click();
  await page.keyboard.press('Control+k');
  await focused();
  await search.fill('結帳');
  await search.press('Enter');
  await at(`?workspace=${member.id}&test=${target.id}`, `${target.name} · ${member.name}`);
  await page.setViewportSize({ width: 390, height: 844 });
  await page.keyboard.press('Control+k');
  await focused();
  await page.keyboard.press('Escape');
  await page.getByRole('button', { name: '測試列表', exact: true }).waitFor();
  assert.deepEqual(errors, []);
  console.log('PASS shareable links, back/forward, titles, missing test and search shortcut');
} finally {
  await browser.close();
}
