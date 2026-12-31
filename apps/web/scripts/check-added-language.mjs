// Adds a third language as data only, in a temporary copy, and uses it in the product and on the homepage.
// Also covers a language pack that fails to download.
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { cp, mkdir, mkdtemp, readdir, readFile, rm, symlink, writeFile } from 'node:fs/promises';
import { homedir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { preview } from 'vite';

const { chromium } = await import(process.env.PLAYWRIGHT_MODULE ?? new URL('../../../runtimes/worker/node_modules/playwright/index.mjs', import.meta.url));
const repo = fileURLToPath(new URL('../../../', import.meta.url));
const output = process.env.WHIPPET_TEST_OUT ?? join(homedir(), 'workspace/tests/whippet');
await mkdir(output, { recursive: true });
const root = await mkdtemp(join(output, 'language-'));
const tag = 'en-XA', name = 'Pseudo';
// Words are marked, parameters are kept.
const mark = message => typeof message === 'string' ? `[${message}]` : Object.fromEntries(Object.entries(message).map(([form, text]) => [form, `[${text}]`]));

let server, browser;
try {
  await cp(join(repo, 'scripts'), join(root, 'scripts'), { recursive: true });
  await cp(join(repo, 'contracts'), join(root, 'contracts'), { recursive: true });
  await cp(join(repo, 'apps/site'), join(root, 'apps/site'), { recursive: true });
  await cp(join(repo, 'apps/web'), join(root, 'apps/web'), { recursive: true, filter: path => !/\/apps\/web\/(node_modules|dist)$/.test(path) });
  await symlink(join(repo, 'apps/web/node_modules'), join(root, 'apps/web/node_modules'));
  for (const locales of ['apps/web/src/locales', 'apps/site/locales'].map(path => join(root, path))) {
    const manifest = JSON.parse(await readFile(join(locales, 'manifest.json'), 'utf8'));
    manifest.locales.push({ tag, name });
    await writeFile(join(locales, 'manifest.json'), JSON.stringify(manifest));
    await mkdir(join(locales, tag));
    for (const file of await readdir(join(locales, 'en'))) {
      const entries = JSON.parse(await readFile(join(locales, 'en', file), 'utf8'));
      await writeFile(join(locales, tag, file), JSON.stringify(Object.fromEntries(Object.entries(entries).map(([key, message]) => [key, mark(message)]))));
    }
  }
  for (const page of ['index.html', 'demo.html'].map(file => join(root, 'apps/web', file))) {
    await writeFile(page, (await readFile(page, 'utf8')).replace(/data-locales="([^"]*)"/, `data-locales="$1 ${tag}"`));
  }
  const site = join(root, '_site');
  execFileSync(process.execPath, [join(root, 'scripts/site/build.mjs'), '--out', site], { stdio: 'pipe' });

  server = await preview({ root: site, configFile: false, logLevel: 'error', build: { outDir: site }, preview: { host: '127.0.0.1', port: 0 } });
  const origin = `http://127.0.0.1:${server.httpServer.address().port}`;
  browser = await chromium.launch({ executablePath: process.env.CHROMIUM_EXECUTABLE });
  const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
  page.setDefaultTimeout(8000);
  const packs = [];
  page.on('request', request => { if (/\/(assets|locales)\/.*\.json$/.test(request.url())) packs.push(request.url()); });

  await page.goto(`${origin}/demo/`);
  await page.getByRole('heading', { name: '登入 Whippet' }).waitFor();
  assert.deepEqual(packs, [], 'the default language needs no download');
  await page.getByRole('button', { name: '顯示設定' }).click();
  assert.deepEqual(await page.locator('#login-preferences .ds-pref').last().getByRole('button').allTextContents(), ['繁體中文', 'English', name]);

  // The first attempt fails: the page keeps its language and offers a retry in that language.
  await page.route('**/assets/*.json', route => route.abort());
  await page.getByRole('button', { name, exact: true }).click();
  const failure = page.getByRole('alert').filter({ hasText: `無法載入${name}` });
  await failure.waitFor();
  assert.equal(await page.locator('html').getAttribute('lang'), 'zh-TW');
  await page.getByRole('heading', { name: '登入 Whippet' }).waitFor();
  await page.unroute('**/assets/*.json');
  packs.length = 0;
  await failure.getByRole('button', { name: '重試' }).click();
  await page.getByRole('heading', { name: '[Sign in to Whippet]' }).waitFor();
  assert.equal(await failure.count(), 0);
  assert.equal(await page.locator('html').getAttribute('lang'), tag);
  const files = (await readdir(join(repo, 'apps/web/src/locales/en'))).length;
  assert.equal(packs.length, files, 'only the chosen language is downloaded');

  // A stored choice that cannot load at startup falls back to the default language.
  await page.route('**/assets/*.json', route => route.abort());
  await page.reload();
  await failure.waitFor();
  assert.equal(await page.locator('html').getAttribute('lang'), 'zh-TW');
  await page.unroute('**/assets/*.json');
  await failure.getByRole('button', { name: '重試' }).click();
  await page.getByRole('heading', { name: '[Sign in to Whippet]' }).waitFor();
  await page.locator('.login-button').click();
  await page.locator('#workspace-overview-title').waitFor();
  assert.match(await page.locator('.rail-tools-trigger').innerText(), /^\[More\]/);

  // The homepage lists the language too and passes it to the embedded Demo.
  packs.length = 0;
  await page.goto(`${origin}/`);
  await page.locator('.locale-btn[aria-pressed="true"][data-locale="en"]').waitFor();
  await page.waitForLoadState('networkidle');
  assert.deepEqual(packs.filter(url => url.includes('/locales/')), [`${origin}/locales/en.json`]);
  await page.route('**/locales/*.json', route => route.abort());
  await page.getByRole('button', { name, exact: true }).click();
  await page.getByRole('alert').filter({ hasText: `${name} could not be loaded` }).waitFor();
  await page.unroute('**/locales/*.json');
  await page.getByRole('button', { name, exact: true }).click();
  await page.locator('.hero-lead').filter({ hasText: /^\[/ }).waitFor();
  assert.equal(await page.locator('#locale-error').isVisible(), false);
  await page.locator('.product-preview').contentFrame().getByRole('button', { name: '[More]', exact: true }).waitFor();
  console.log('PASS added language: menu, switch, download failure and retry in the product and on the homepage');
} finally {
  await browser?.close();
  await server?.close();
  await rm(root, { recursive: true, force: true });
}
