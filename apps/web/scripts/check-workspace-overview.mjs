import { checkNavigation } from './check-layout.mjs';
// Run against a local production preview. All API responses are synthetic.
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
const { chromium, webkit } = await import(process.env.PLAYWRIGHT_MODULE ?? new URL('../../../runtimes/worker/node_modules/playwright/index.mjs', import.meta.url));
const web = new URL(process.env.WEB_URL ?? 'http://127.0.0.1:5187');
assert.equal(web.hostname, '127.0.0.1');
const browser = process.argv.includes('--webkit') ? await webkit.launch({ headless: true })
  : await chromium.launch({ headless: true, executablePath: process.env.CHROMIUM_EXECUTABLE });
const id = n => '00000000-0000-4000-8000-' + String(n).padStart(12, '0');
const user = { id: 'dev-qa', name: 'QA', role: 'none', permissions: { createWorkspace: false, manageUsers: false, manageSuperAdmins: false } };
const settings = {
  name: '購物網站回歸測試', purpose: '驗證會員登入、購物車與結帳流程，確保改版後仍能正常下單。',
  backgroundSummary: '涵蓋訪客與會員兩種操作流程。', defaultTestUrl: 'https://shop.example.test', timeoutMs: 60000,
  targets: [{ name: '購物商城', origin: 'https://shop.example.test', purpose: '商品瀏覽與訂購', testScope: 'guest' }],
  excludedOrigins: [], exclusions: '', dependencies: [], loginRoles: [], testAccounts: [],
};
const workspace = { id: id(1), ...settings, settings, siteReadiness: [], management: { state: 'active', revision: 1, archiveMode: null, archiveStartedAt: null, archivedAt: null },
  revision: 1, authorizationRevision: 1, lifecycle: 'active', scopeStatus: 'confirmed', conversationId: 'chat', activeRunId: null, currentProposal: null,
  sites: [], roles: [], secretsAvailable: false, permissions: { manageTests: true, manageSettings: true, manageMembers: false, manageWorkspaceAdmins: false, manageAgentTokens: false },
  capabilities: Object.fromEntries(['aiExploration', 'aiExecution', 'manualExecution', 'credentialLogin'].map(k => [k, { available: true, reason: null }])),
};
const names = ['會員登入與登出', '加入購物車後修改數量', '折扣碼與免運門檻', '結帳確認與付款', '訂單查詢與取消', '訪客搜尋商品', '更新收件地址', '庫存不足時顯示提示', '會員註冊流程', '忘記密碼與重設'];
const tests = Array.from({length: 1000}, (_, i) => ({
  id: id(i + 10), workspaceId: workspace.id, kind: 'test', name: names[i % names.length] + (i < 10 ? '' : ' · ' + (i + 1)),
  description: i === 999 ? 'LastNeedle' : '網站回歸驗證', tags: i === 998 ? ['測試標籤'] : i % 2 ? ['結帳'] : ['會員'], publishedVersionId: id(i + 2010),
}));
const runs = tests.map(({id: testId, name: testName}, i) => ({
  id: id(4010 + i), testId, testName, kind: 'run', authorEngine: 'builtin',
  createdAt: new Date(Date.UTC(2026, 11, 22, 8, 0) - 360000 * i).toISOString(),
  status: i % 100 === 0 ? 'running' : i % 10 === 2 ? 'failed' : 'succeeded',
  reportUrl: i % 100 ? '/api/runs/' + id(4010 + i) + '/artifacts/report.html' : undefined,
}));
const page = await browser.newPage({viewport:{width:1440,height:900}, timezoneId: 'Asia/Taipei'});
const errors = [];
page.on('pageerror', e => errors.push(e.message));
const snapshots = [];
let formalReads = 0;
page.setDefaultTimeout(6000);
const path = '/api/workspaces/' + workspace.id;
await page.route('**/api/**', async route => {
  const {pathname, searchParams:q} = new URL(route.request().url());
  const reply = json => route.fulfill({json});
  if (pathname === '/api/me') return reply({user});
  if (pathname === '/api/admin/workspaces') return reply({items:[workspace], nextAfter:null});
  if (pathname === '/api/workspaces') return reply({items:[workspace]});
  if (pathname === path + '/tests') return reply({items:tests});
  if (pathname === path + '/run-activity') {
    if (q.get('view') === 'formal') {
      formalReads++;
      const second = q.has('after');
      if (second) assert.equal(q.get('after'), runs[9].id);
      return reply({ items: second ? runs.slice(10, 20) : runs.slice(0, 10),
        weekly: { total: 219, passed: 201, unsuccessful: 12 }, nextAfter: second ? null : runs[9].id });
    }
    if(q.get('view') === 'changes') return reply({items:[],testIds:[],completed:[],formalChanged:false,cursor:'next',hasMore:false});
    const start = q.has('after') ? runs.findIndex(r => r.testId === q.get('after')) + 1 : 0;
    const items = runs.slice(start, start + Number(q.get('limit')));
    snapshots.push(start);
    return reply({items, testIds:items.map(r => r.testId), cursor:start ? null : 'initial',nextAfter:start + items.length < runs.length ? items.at(-1).testId : null});
  }
  errors.push(pathname);
  return route.abort();
});
const button = name => page.getByRole('button', { name, exact: true });
const input = page.getByRole('searchbox', { name: '搜尋測試' });
const rows = page.locator('.test-list .test-item');
const list = page.locator('.workspace-recent-list');
try {
  await page.goto(web.href);
  await page.locator('.workspace-outcome').getByText('94%').waitFor();
  // DESIGN.md is the design source. Its tokens must match the rendered page.
  const design = await readFile(new URL('../../../DESIGN.md', import.meta.url), 'utf8');
  const documented = Object.fromEntries([...design.split('\n---\n')[0].matchAll(/^  ([\w-]+): "([^"]+)"$/gm)].map(match => [match[1], match[2]]));
  const tokens = {
    primary: '--blue', 'primary-hover': '--blue-hover', 'primary-active': '--blue-active', 'rail-background': '--rail', 'rail-hover': '--rail-2',
    'rail-selected': '--rail-3', 'rail-foreground': '--rail-ink', 'rail-muted': '--rail-muted', ground: '--ground', surface: '--surface',
    subtle: '--subtle', line: '--line', ink: '--ink', muted: '--muted', 'slip-yellow': '--copy-yellow', 'slip-blue': '--copy-blue', 'slip-pink': '--copy-pink',
    'field-border': '--field-border', focus: '--focus', ok: '--ok', 'ok-bg': '--ok-bg', run: '--run', 'run-bg': '--run-bg', bad: '--bad', 'bad-bg': '--bad-bg',
    sm: '--radius-sm', md: '--radius-md', lg: '--radius-lg', sidebar: '--sidebar-width', 'sidebar-collapsed': '--sidebar-collapsed-width', header: '--header-height',
  };
  const renderedTokens = () => page.evaluate(entries => {
    const canvas = document.createElement('canvas').getContext('2d', { willReadFrequently: true });
    const host = document.querySelector('.rail');
    return Object.fromEntries(entries.map(([name, token]) => {
      const value = getComputedStyle(host).getPropertyValue(token).trim();
      if (/px$/.test(value)) return [name, value];
      const probe = host.appendChild(document.createElement('i'));
      probe.style.color = `var(${token})`;
      canvas.fillStyle = getComputedStyle(probe).color;
      probe.remove();
      canvas.fillRect(0, 0, 1, 1);
      return [name, '#' + [...canvas.getImageData(0, 0, 1, 1).data].slice(0, 3).map(part => part.toString(16).padStart(2, '0')).join('')];
    }));
  }, Object.entries(tokens));
  const expected = Object.fromEntries(Object.keys(tokens).map(name => [name, documented[name]]));
  assert.deepEqual(await renderedTokens(), expected);
  // The dark values are documented as dark-<name>. Tokens without one keep their light value.
  await page.emulateMedia({ colorScheme: 'dark' });
  assert.deepEqual(await renderedTokens(), Object.fromEntries(Object.keys(tokens).map(name => [name, documented[`dark-${name}`] ?? documented[name]])));
  await page.emulateMedia({ colorScheme: 'light' });
  await button('未通過').click();
  await page.getByText('100／1000 筆').waitFor();
  assert.deepEqual(snapshots, Array.from({ length: 10 }, (_, i) => i * 100));
  assert.equal(await rows.count(), 40);
  assert.equal(await rows.locator('.test-state.bad').count(), 40);
  await button('進行中').click();
  assert.equal(await rows.count(), 10);
  assert.equal(await page.locator('.test-item.running').count(), 10);
  await button('未讀').click();
  await page.getByText(/找不到符合的測試/).waitFor();
  await button('清除篩選').click();
  assert.ok(await input.evaluate(el => el === document.activeElement));
  await button('下一頁測試').click();
  assert.equal(await rows.first().locator('.test-name').innerText(), tests[40].name);
  await input.fill(' lastNEEDLE ');
  assert.equal(await rows.count(), 1);
  assert.equal(await rows.first().locator('.test-name').innerText(), tests.at(-1).name);
  await input.fill('#測試標籤');
  assert.equal(await rows.count(), 1);
  await page.getByLabel('依標籤篩選測試').selectOption('會員');
  await page.getByText(/找不到符合的測試/).waitFor();
  await button('清除篩選').click();
  assert.equal(await rows.count(), 40);
  assert.ok(await button('上一頁測試').isDisabled());

  await button('下一頁').click();
  await list.getByText(tests[10].name, { exact: true }).waitFor();
  assert.ok(await button('下一頁').isDisabled());
  await button('上一頁').click();
  await list.getByText(tests[0].name, { exact: true }).waitFor();
  const initialReads = formalReads;
  const refreshed = page.waitForResponse(res => new URL(res.url()).searchParams.get('view') === 'formal');
  await button('更新執行紀錄').click();
  await refreshed;
  assert.equal(formalReads, initialReads + 1);
  // The side panel is narrow on desktop; it must keep the desktop padding of its neighbour.
  assert.deepEqual(await page.locator('.workspace-home-panel-head').evaluateAll(heads => heads.map(head => getComputedStyle(head).paddingInline)), ['20px', '20px']);
  // The search hint fits beside the shortcut at the default rail width.
  assert.ok(await input.evaluate(field => {
    const text = document.createElement('canvas').getContext('2d');
    text.font = getComputedStyle(field).font;
    return text.measureText(field.placeholder).width <= field.clientWidth;
  }));
  // Moving focus to a page title announces it without drawing a control's focus ring.
  await page.locator('#workspace-overview-title').focus();
  assert.equal(await page.locator('#workspace-overview-title').evaluate(title => getComputedStyle(title).outlineStyle), 'none');
  await checkNavigation(page);
  for (const width of [1440, 1280, 1024, 768, 390, 320]) {
    await page.setViewportSize({ width, height: 844 });
    const overflow = await page.locator('.workspace-overview, .workspace-metrics, .workspace-home-panel-head, .workspace-recent-list').evaluateAll(nodes =>
      nodes.filter(el => el.scrollWidth > el.clientWidth + 1).map(el => el.className));
    assert.deepEqual(overflow, [], 'horizontal overflow at ' + width + 'px in ' + overflow);
  }
  const trigger = button('測試列表');
  await trigger.click();
  await page.setViewportSize({ width: 740, height: 320 });
  await button('未通過').click();
  assert.ok(await page.locator('.rail-scroll').evaluate(el => el.clientHeight >= 110));
  await button('下一頁測試').click();
  await button('清除篩選').click();
  await page.setViewportSize({ width: 320, height: 844 });
  await input.fill('needle');
  await rows.getByText(tests.at(-1).name, { exact: true }).waitFor();
  await page.keyboard.press('Escape');
  await trigger.waitFor();
  assert.equal(await trigger.getAttribute('aria-expanded'), 'false');
  // A separate session verifies the allowed route and the shared desktop preference.
  await page.setViewportSize({width: 1024, height: 768});
  await page.route('**/api/me', route => route.fulfill({json: {user: {
    ...user, id: 'dev-site-admin', name: 'Site Manager', role: 'site_admin',
    permissions: {...user.permissions, manageSiteWorkspaces: true},
  }}}));
  await page.reload();
  await input.waitFor();
  assert.equal((await page.locator('#app-rail').boundingBox()).width, 248);
  await button('更多功能').click();
  await button('全站管理').click();
  await page.getByText('本頁 1 個工作區').waitFor();
  await button('收合左側欄').click();
  assert.equal((await page.locator('#app-rail').boundingBox()).width, 68);
  assert.equal(await page.getByRole('link', {name: '全站角色'}).count(), 0);
  await page.setViewportSize({width: 390, height: 844});
  await button('選單').click();
  await page.locator('.rail-backdrop').click({position: {x: 370, y: 120}});
  await button('選單').click();
  await page.locator('.rail-home').click();
  await page.locator('.workspace-overview').waitFor();
  assert.deepEqual(errors, []);
  console.log('PASS 1,000 tests, pagination, search, filters, refresh, mobile keyboard and 320–1440px layouts');
} finally {
  await browser.close();
}
