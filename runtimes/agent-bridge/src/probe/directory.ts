import { randomBytes } from 'node:crypto';
import { closeSync, constants, existsSync, fsyncSync, mkdtempSync, openSync, opendirSync, readFileSync, realpathSync, rmSync, statSync, unlinkSync, writeSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { isAbsolute, join, relative, sep } from 'node:path';
import type { DirectoryFacts, ProbeDirectory } from './types.js';

/** Same rules as the server (agentaccess.ValidateRelativePath); checked again here because the Bridge never trusts the wire. */
export function validRelativePath(p: string): boolean {
  if (p === '') return true;
  if (p.length > 256 || p.startsWith('/') || p.startsWith('~') || /[\\:\u0000-\u001f\u007f]/.test(p)) return false;
  return p.split('/').every(seg => seg !== '' && seg !== '.' && seg !== '..');
}
const inside = (root: string, target: string) => { const r = relative(root, target); return r === '' || (!r.startsWith('..' + sep) && r !== '..' && !isAbsolute(r)); };

const blank = (): DirectoryFacts => ({ rootRegistered: false, exists: false, escaped: false, readable: false, writeAttempted: false, writable: false, cleaned: false });

/** Write one dedicated test file, read it back, delete it. Returns whether the file is gone. */
function writeTestFile(dir: string, facts: DirectoryFacts) {
  const file = join(dir, `.whippet-probe-${randomBytes(8).toString('hex')}`);
  facts.writeAttempted = true;
  let fd: number | undefined;
  try {
    fd = openSync(file, constants.O_WRONLY | constants.O_CREAT | constants.O_EXCL | constants.O_NOFOLLOW, 0o600);
    writeSync(fd, 'whippet-probe'); fsyncSync(fd); closeSync(fd); fd = undefined;
    facts.writable = readFileSync(file, 'utf8') === 'whippet-probe';
  } catch { facts.writable = false; facts.reason = 'directory_not_writable'; }
  finally { if (fd !== undefined) try { closeSync(fd); } catch { /* ignore */ } }
  try { unlinkSync(file); } catch { /* checked below */ }
  facts.cleaned = !existsSync(file);
}

/**
 * Measures the real directory. A read-only policy never writes; a read_write one writes only the dedicated test
 * file (removed again). Nothing about contents or names is returned.
 */
export function probeDirectory(d: ProbeDirectory, roots: Readonly<Record<string, string>>, isolatedBase = tmpdir()): DirectoryFacts {
  const f = blank();
  if (d.mode === 'isolated') {
    f.rootRegistered = true;
    let dir: string | undefined;
    try {
      dir = mkdtempSync(join(isolatedBase, 'whippet-isolated-'));
      f.exists = statSync(dir).isDirectory(); opendirSync(dir).closeSync(); f.readable = true;
      writeTestFile(dir, f);
    } catch { f.reason = 'isolated_dir_unavailable'; }
    finally { if (dir) try { rmSync(dir, { recursive: true, force: true }); } catch { f.cleaned = false; } }
    return f;
  }
  const rootPath = d.rootId ? Object.hasOwn(roots, d.rootId) ? roots[d.rootId] : undefined : undefined;
  if (!rootPath) return f;
  f.rootRegistered = true;
  const rel = d.relativePath ?? '';
  if (!validRelativePath(rel)) { f.escaped = true; return f; }
  let realRoot: string, real: string;
  try { realRoot = realpathSync(rootPath); } catch { f.reason = 'root_missing'; return f; }
  try { real = realpathSync(join(realRoot, rel)); } catch { return f; }   // does not exist
  if (!inside(realRoot, real)) { f.escaped = true; return f; }              // `..` or a link leaving the root
  try {
    if (!statSync(real).isDirectory()) return f;
    f.exists = true; opendirSync(real).closeSync(); f.readable = true;   // opened, entries never read
  } catch { f.reason = 'directory_not_readable'; return f; }
  if (d.access === 'read_write') writeTestFile(real, f);
  return f;
}
