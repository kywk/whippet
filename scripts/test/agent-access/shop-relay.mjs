// Runs inside a container: exposes the qa-workflow 晴日小舖 fixture on 0.0.0.0:8080.
// site.mjs only binds loopback and checks the beacon Origin against its own
// loopback origin, so this relay forwards requests with the Origin rewritten.
import { createServer, request } from 'node:http';
import { startSite } from '/qa/qa-workflow/site.mjs';

const scenario = process.argv[2]; // E01 = correct price, E10 = two cans total NT$100 (wrong)
const site = await startSite(scenario);
const target = new URL(site.origin);
createServer((req, res) => {
  const headers = { ...req.headers, host: target.host };
  if (headers.origin) headers.origin = site.origin;
  const up = request({ host: target.hostname, port: target.port, path: req.url, method: req.method, headers }, r => {
    res.writeHead(r.statusCode, r.headers);
    r.pipe(res);
  });
  up.on('error', () => { res.writeHead(502); res.end(); });
  req.pipe(up);
}).listen(8080, '0.0.0.0', () => console.log(JSON.stringify({ scenario, sha256: site.sha256, listening: 8080 })));
