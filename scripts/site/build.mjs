import { createHash } from 'node:crypto';
import { execFileSync } from 'node:child_process';
import { cpSync, existsSync, mkdirSync, readdirSync, readFileSync, renameSync, rmSync, writeFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const __dirname = dirname(fileURLToPath(import.meta.url));
const repoRoot = resolve(__dirname, '../..');
const siteSrcDir = resolve(repoRoot, 'apps/site');
const webDir = resolve(repoRoot, 'apps/web');
const brandSrcDir = resolve(webDir, 'src/assets/brand');

function parseOutDir(argv) {
  for (let i = 0; i < argv.length; i += 1) {
    if (argv[i] === '--out' && argv[i + 1]) {
      return resolve(process.cwd(), argv[i + 1]);
    }
    if (argv[i].startsWith('--out=')) {
      return resolve(process.cwd(), argv[i].slice('--out='.length));
    }
  }
  return resolve(repoRoot, '_site');
}

const outDir = parseOutDir(process.argv.slice(2));
const demoOutDir = resolve(outDir, 'demo');

// Language packs must be complete before anything is written.
const check = resolve(repoRoot, 'scripts/dogstack-i18n-check.mjs');
execFileSync(process.execPath, [check, resolve(siteSrcDir, 'locales')], { stdio: 'inherit' });
execFileSync('npm', ['--prefix', webDir, 'run', 'check:locales'], { stdio: 'inherit' });

rmSync(outDir, { recursive: true, force: true });
mkdirSync(outDir, { recursive: true });

cpSync(siteSrcDir, outDir, { recursive: true });
cpSync(resolve(webDir, 'src/i18n/dogstack-i18n.js'), resolve(outDir, 'dogstack-i18n.js'));

// One file per language, so the homepage downloads only the language it shows.
const localesDir = resolve(outDir, 'locales');
const manifest = JSON.parse(readFileSync(resolve(localesDir, 'manifest.json'), 'utf8'));
for (const { tag } of manifest.locales) {
  const dir = resolve(localesDir, tag);
  const pack = Object.fromEntries(readdirSync(dir).map((file) => [file.slice(0, -'.json'.length), JSON.parse(readFileSync(resolve(dir, file), 'utf8'))]));
  writeFileSync(resolve(localesDir, `${tag}.json`), JSON.stringify(pack));
  rmSync(dir, { recursive: true });
}
const buttons = manifest.locales.map(({ tag, name, short }) =>
  `<button type="button" class="locale-btn" data-locale="${tag}" lang="${tag}" title="${name}" aria-pressed="${tag === manifest.default}">${short ?? name}</button>`);

// Keep stable filenames while invalidating cached homepage assets independently.
const homepage = resolve(outDir, 'index.html');
const html = readFileSync(homepage, 'utf8')
  .replace('<!-- locales: buttons -->', buttons.join('\n            '))
  .replace('<!-- locales: manifest -->', `<script type="application/json" id="locales">${JSON.stringify(manifest)}</script>`)
  .replace(
  /((?:href|src)=")(\.\/[^"?#]+\.(?:css|js))"/g,
  (_, prefix, path) => {
    const hash = createHash('sha256').update(readFileSync(resolve(outDir, path))).digest('hex');
    return `${prefix}${path}?v=${hash.slice(0, 16)}"`;
  },
);
writeFileSync(homepage, html);

const brandDestDir = resolve(outDir, 'assets/brand');
mkdirSync(brandDestDir, { recursive: true });
cpSync(resolve(brandSrcDir, 'mark.svg'), resolve(brandDestDir, 'mark.svg'));
writeFileSync(resolve(outDir, '.nojekyll'), '');

execFileSync(
  'npm',
  ['--prefix', webDir, 'run', 'build:demo', '--', '--outDir', demoOutDir, '--emptyOutDir'],
  { stdio: 'inherit' },
);

const demoHtmlPath = resolve(demoOutDir, 'demo.html');
const demoIndexPath = resolve(demoOutDir, 'index.html');
if (existsSync(demoHtmlPath) && !existsSync(demoIndexPath)) {
  renameSync(demoHtmlPath, demoIndexPath);
}

const required = [
  'index.html',
  'styles.css',
  'frame.css',
  'app.js',
  'dogstack-i18n.js',
  '.nojekyll',
  'assets/brand/mark.svg',
  'assets/brand/login-art.webp',
  'demo/index.html',
  'demo/theme.js',
];

for (const rel of required) {
  const full = resolve(outDir, rel);
  if (!existsSync(full)) {
    throw new Error(`Missing required site artifact: ${full}`);
  }
}

console.log(`Built Whippet site + synthetic demo into ${outDir}`);
