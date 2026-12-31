import { createHash } from 'node:crypto';
import { execFileSync } from 'node:child_process';
import { cpSync, existsSync, mkdirSync, readFileSync, renameSync, rmSync, writeFileSync } from 'node:fs';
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

rmSync(outDir, { recursive: true, force: true });
mkdirSync(outDir, { recursive: true });

cpSync(siteSrcDir, outDir, { recursive: true });

// Keep stable filenames while invalidating cached homepage assets independently.
const homepage = resolve(outDir, 'index.html');
const html = readFileSync(homepage, 'utf8').replace(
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
cpSync(resolve(brandSrcDir, 'login-art.webp'), resolve(brandDestDir, 'login-art.webp'));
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
