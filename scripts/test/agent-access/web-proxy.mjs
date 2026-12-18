// Plain-HTTP front for the built Web bundle so a real Chrome can use the stack
// (the Server's own listener is HTTPS with a private CA). /api is proxied to the
// Server with Origin/Host rewritten to the Server's public origin. Test tooling only.
import { createServer } from 'node:http';
import { request } from 'node:https';
import { readFileSync, statSync } from 'node:fs';
import { join, extname, normalize } from 'node:path';

const [root, port, upstream, caFile] = process.argv.slice(2);
const up = new URL(upstream);
const ca = readFileSync(caFile);
const types = { '.html': 'text/html; charset=utf-8', '.js': 'text/javascript', '.css': 'text/css', '.svg': 'image/svg+xml', '.json': 'application/json', '.png': 'image/png', '.ico': 'image/x-icon', '.woff2': 'font/woff2' };
createServer((req, res) => {
  if (req.url.startsWith('/api/') || req.url === '/mcp') {
    const headers = { ...req.headers, host: up.host };
    if (headers.origin) headers.origin = up.origin;
    const r = request({ host: up.hostname, port: up.port, path: req.url, method: req.method, headers, ca }, p => {
      res.writeHead(p.statusCode, p.headers);
      p.pipe(res);
    });
    r.on('error', () => { res.writeHead(502); res.end(); });
    req.pipe(r);
    return;
  }
  const clean = normalize(req.url.split('?')[0]).replace(/^(\.\.[/\\])+/, '');
  let file = join(root, clean);
  try { if (!statSync(file).isFile()) throw 0; } catch { file = join(root, 'index.html'); }
  res.writeHead(200, { 'Content-Type': types[extname(file)] || 'application/octet-stream', 'Cache-Control': 'no-cache' });
  res.end(readFileSync(file));
}).listen(Number(port), '127.0.0.1');
