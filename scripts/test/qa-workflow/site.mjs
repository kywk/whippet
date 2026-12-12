import { createServer } from 'node:http';
import { once } from 'node:events';
import { createHash } from 'node:crypto';
import { pathToFileURL } from 'node:url';

function page(wrongPrice) {
  return `<!doctype html><html lang="zh-Hant"><meta charset="utf-8">
<title>晴日小舖</title><h1>晴日小舖</h1>
<article><h2>柳橙氣泡飲</h2>每罐 NT$60 <button>加入購物車</button></article>
<section><h2>購物車</h2>
<p>數量 <output data-testid="quantity">0</output> 罐</p>
<button disabled>增加一罐</button>
<p>合計 <output data-testid="total">NT$0</output></p></section>
<script>
let count = 0;
const [add, more] = document.querySelectorAll('button');
add.onclick = more.onclick = () => {
  count++;
  more.disabled = false;
  document.querySelector('[data-testid=quantity]').textContent = count;
  document.querySelector('[data-testid=total]').textContent = 'NT$' + (${wrongPrice ? 'count === 2 ? 100 : ' : ''}count * 60);
  navigator.sendBeacon('/action', String(count));
};
</script></html>`;
}

// Each navigation starts empty. Only the owner process can select a fault.
export async function startSite(scenario, onAction = () => {}) {
  if (!['E01', 'E10'].includes(scenario)) throw new Error('請指定 E01 或 E10');
  const html = page(scenario === 'E10');
  const sha256 = createHash('sha256').update(html).digest('hex');
  const actions = [];
  const server = createServer((req, res) => {
    if (req.method === 'GET' && req.url === '/') {
      res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8', 'Cache-Control': 'no-store' });
      return res.end(html);
    }
    if (req.method === 'POST' && req.url === '/action' && req.headers.origin === origin) {
      actions.push(Date.now());
      onAction(actions.length);
      res.writeHead(204);
      return res.end();
    }
    res.writeHead(404);
    res.end();
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  const origin = 'http://127.0.0.1:' + server.address().port;
  return { origin, sha256, actions, close: () => server.close() };
}

if (import.meta.url === pathToFileURL(process.argv[1]).href) {
  const { origin, sha256 } = await startSite(process.argv[2]);
  console.log({ origin, sha256 });
}
