import { createHash, randomUUID } from 'node:crypto';
import { once } from 'node:events';
import { readFileSync } from 'node:fs';
import { createServer } from 'node:http';
import { pathToFileURL } from 'node:url';
import { checkout, login, member, page, shop, survey } from './pages.mjs';

const client = readFileSync(new URL('client.js', import.meta.url), 'utf8');
const digest = createHash('sha256');
for (const file of ['site.mjs', 'pages.mjs', 'client.js']) {
  digest.update(readFileSync(new URL(file, import.meta.url)));
}
const sha256 = digest.digest('hex');

function fresh() {
  return {
    sessions: new Map(), orders: new Map(),
    requests: {}, registrations: 0, dropped: 0, replays: 0, conflicts: 0,
  };
}

export async function startSite(scenario = 'E01') {
  if (!/^E(0[1-9]|10)$/.test(scenario)) throw new Error('請指定 E01–E10');
  const credentials = { account: randomUUID(), password: randomUUID() };
  let state = fresh();
  let moved = false;
  let dropNext = scenario === 'E06';

  async function serve(req, res) {
    const { method, headers } = req;
    const { pathname, searchParams } = new URL(req.url, origin);
    const route = method + ' ' + pathname;
    res.setHeader('Cache-Control', 'no-store');
    // Native form POSTs need their same-origin Origin header.
    res.setHeader('Referrer-Policy', 'same-origin');
    const send = (code, body = '', type = 'text/plain') => {
      res.writeHead(code, { 'Content-Type': type + '; charset=utf-8' });
      res.end(body);
    };
    const html = (content, code = 200) => send(code, page(content), 'text/html');
    if (headers.host !== new URL(origin).host || (method === 'POST' && headers.origin !== origin)) {
      return send(403);
    }
    if (!['/', '/client.js', '/login', '/logout', '/member', '/survey', '/checkout',
      '/orders', '/action'].includes(pathname)) return send(404);
    const round = state;
    round.requests[route] = (round.requests[route] ?? 0) + 1;
    if (route === 'GET /client.js') return send(200, client, 'text/javascript');

    const cookie = headers.cookie?.split('; ').find(part => part.startsWith(cookieName + '='));
    let session = round.sessions.get(cookie?.slice(cookieName.length + 1));
    if (!session) {
      if (method !== 'GET' || pathname === '/checkout') return send(403);
      const id = randomUUID();
      session = { member: false, registered: false };
      round.sessions.set(id, session);
      res.setHeader('Set-Cookie', cookieName + '=' + id + '; HttpOnly; SameSite=Strict; Path=/');
    }

    if (route === 'GET /') return html(shop({ moved, wrongPrice: scenario === 'E10' }));
    if (route === 'GET /login') return html(login);
    if (route === 'GET /member') return session.member ? html(member) : html('請先登入', 401);
    if (route === 'GET /survey') return html(survey());
    if (route === 'POST /action') return send(204);

    if (route === 'GET /checkout' || route === 'POST /orders') {
      const key = searchParams.get('key');
      const quantity = Number(searchParams.get('quantity'));
      if (!/^[0-9a-f-]{36}$/.test(key) || !Number.isSafeInteger(quantity * 60)
          || !Number.isInteger(quantity) || quantity < 1) return send(400);
      const order = round.orders.get(key);
      if (order && order.session !== session) return send(403);
      if (order && order.quantity !== quantity) {
        round.conflicts++;
        return send(409, '訂單內容不符');
      }
      if (method === 'GET') return html(checkout(quantity, order));
      if (order) {
        round.replays++;
        return send(200, order.id);
      }
      const id = 'SUN-' + (round.orders.size + 1);
      round.orders.set(key, { id, quantity, session });
      if (dropNext) {
        dropNext = false;
        round.dropped++;
        // Chromium may retry a reused connection if it receives no bytes.
        // Interrupt the receipt after headers, before returning the order ID.
        res.writeHead(201, { 'Content-Type': 'text/plain', 'Content-Length': id.length });
        return res.write(id.slice(0, 1), () => res.destroy());
      }
      return send(201, id);
    }

    if (route === 'POST /logout') {
      session.member = false;
      res.writeHead(303, { Location: '/login' });
      return res.end();
    }
    if (route !== 'POST /login' && route !== 'POST /survey') return send(404);
    let body = '';
    req.setEncoding('utf8');
    for await (const chunk of req) {
      body += chunk;
      if (body.length > 2048) return send(413);
    }
    if (round !== state) return send(409);
    const fields = new URLSearchParams(body);
    if (route === 'POST /login') {
      session.member = fields.get('account') === credentials.account
        && fields.get('password') === credentials.password;
      if (!session.member) return html('<p role="alert">帳號或密碼錯誤</p>' + login, 401);
      res.writeHead(303, { Location: '/member' });
      return res.end();
    }
    const errors = [
      fields.get('code')?.trim() === 'SUN-01' ? '' : '請填入試飲代號 SUN-01',
      fields.get('slot')?.trim() === '上午' ? '' : '請填入場次 上午',
    ];
    if (errors.some(Boolean)) return html(survey(errors), 422);
    if (!session.registered) round.registrations++;
    session.registered = true;
    return html('<p role="status">登記成功</p>');
  }

  const server = createServer((req, res) => serve(req, res).catch(() => res.destroy()));
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  const origin = 'http://127.0.0.1:' + server.address().port;
  const cookieName = 'sunny_' + server.address().port;
  return {
    origin, credentials: { ...credentials },
    moveButton() {
      if (scenario !== 'E09') throw new Error('限 E09');
      moved = true;
    },
    reset() {
      state = fresh();
      moved = false;
      dropNext = scenario === 'E06';
    },
    snapshot() {
      const { sessions, orders, ...counts } = state;
      return {
        data: 'sunny-cart-v2', sha256, scenario, moved, dropNext,
        ...structuredClone(counts),
        orders: Array.from(orders.values(), ({ id, quantity }) => ({ id, quantity })),
      };
    },
    close: () => new Promise(resolve => server.close(resolve)),
  };
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const site = await startSite(process.argv[2]);
  console.log(site.origin, site.snapshot());
}
