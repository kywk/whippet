// Isolated stack for the Agent Access E2E: DB (new database in whippet-aa-testdb),
// Server (HTTPS, private CA), Web, Manager (managed author) + Worker image,
// fake model service, two 晴日小舖 containers. No Corgi / AgentGateway variable is set.
import { existsSync, mkdirSync, readFileSync, writeFileSync, rmSync, cpSync } from 'node:fs';
import { join } from 'node:path';
import { randomBytes } from 'node:crypto';
import { pathToFileURL } from 'node:url';
import { HERE, REPO, LOCAL, sh, freePort, spawnLogged, readState, writeState, log, sleep, makeClient } from './lib.mjs';

const PG = { host: '127.0.0.1', port: 25499, user: 'whippet', pass: 'whippet', container: 'whippet-aa-testdb' };
export const IMAGE = 'aa-qa-worker:w1';
const LABEL = 'aa-qa=w1';
const MANAGER_ID = 'aa-qa-w1-manager';

function build(rebuild) {
  const bin = join(LOCAL, 'bin');
  mkdirSync(bin, { recursive: true });
  const go = process.env.GO || 'go';
  if (rebuild || !existsSync(join(bin, 'whippet-server'))) {
    log('build server'); sh(go, ['build', '-o', join(bin, 'whippet-server'), './cmd/server'], { cwd: join(REPO, 'services/server') });
  }
  if (rebuild || !existsSync(join(bin, 'whippet-manager'))) {
    log('build manager'); sh(go, ['build', '-o', join(bin, 'whippet-manager'), './cmd/manager'], { cwd: join(REPO, 'services/manager') });
  }
  const web = join(LOCAL, 'web-dist');
  if (rebuild || !existsSync(join(web, 'index.html'))) {
    log('build web');
    if (!existsSync(join(REPO, 'apps/web/node_modules'))) sh('npm', ['ci', '--no-audit', '--no-fund'], { cwd: join(REPO, 'apps/web') });
    sh('npx', ['vite', 'build', '--outDir', web, '--emptyOutDir'], { cwd: join(REPO, 'apps/web') });
  }
  const have = sh('docker', ['image', 'inspect', IMAGE], { allowFail: true }).status === 0;
  if (rebuild || !have) {
    log('build worker image', IMAGE);
    sh('docker', ['build', '-f', 'runtimes/worker/Dockerfile', '-t', IMAGE, '.'], { cwd: REPO });
  }
}

function certs(dir) {
  mkdirSync(dir, { recursive: true });
  const o = (...a) => sh('openssl', a, { cwd: dir });
  writeFileSync(join(dir, 'ca.ext'), 'basicConstraints=critical,CA:TRUE\nkeyUsage=critical,keyCertSign,cRLSign\n');
  writeFileSync(join(dir, 'srv.ext'), 'basicConstraints=CA:FALSE\nkeyUsage=digitalSignature\nextendedKeyUsage=serverAuth\nsubjectAltName=IP:127.0.0.1,DNS:localhost\n');
  o('ecparam', '-name', 'prime256v1', '-genkey', '-noout', '-out', 'ca.key');
  o('req', '-new', '-key', 'ca.key', '-subj', '/CN=aa-qa-w1-ca', '-out', 'ca.csr');
  o('x509', '-req', '-in', 'ca.csr', '-signkey', 'ca.key', '-days', '3', '-extfile', 'ca.ext', '-out', 'ca.crt');
  o('ecparam', '-name', 'prime256v1', '-genkey', '-noout', '-out', 'srv.key');
  o('req', '-new', '-key', 'srv.key', '-subj', '/CN=127.0.0.1', '-out', 'srv.csr');
  o('x509', '-req', '-in', 'srv.csr', '-CA', 'ca.crt', '-CAkey', 'ca.key', '-CAcreateserial', '-days', '3', '-extfile', 'srv.ext', '-out', 'srv.crt');
}

const psql = (db, sql) => sh('docker', ['exec', '-i', PG.container, 'psql', '-U', PG.user, '-d', db, '-v', 'ON_ERROR_STOP=1', '-At', '-c', sql]).stdout.trim();

function database(name) {
  psql('postgres', `CREATE DATABASE ${name}`);
  const migrations = join(REPO, 'services/server/db/migration');
  sh('docker', ['run', '--rm', '--add-host', 'host.docker.internal:host-gateway', '-v', migrations + ':/flyway/sql:ro',
    '-e', `FLYWAY_URL=jdbc:postgresql://host.docker.internal:${PG.port}/${name}`, '-e', 'FLYWAY_USER=' + PG.user, '-e', 'FLYWAY_PASSWORD=' + PG.pass,
    'flyway/flyway:13.13.0', '-locations=filesystem:/flyway/sql', 'migrate', 'validate']);
  // Isolated users; deliberately not the dev-* seed.
  psql(name, `INSERT INTO platform_users(id,display_name,site_role) VALUES
    ('aa-super','QA Superadmin','superadmin'),('aa-a-admin','A 管理員','none'),('aa-a-qa','A QA','none'),
    ('aa-b-admin','B 管理員','none'),('aa-b-qa','B QA','none')`);
}

async function waitFor(fn, what, ms = 60000) {
  const end = Date.now() + ms; let last;
  while (Date.now() < end) { try { if (await fn()) return; } catch (e) { last = e; } await sleep(300); }
  throw new Error('timeout waiting for ' + what + (last ? ': ' + last.message : ''));
}

export async function up({ rebuild = false } = {}) {
  rmSync(join(LOCAL, 'logs'), { recursive: true, force: true });
  if (readState()) throw new Error('stack already recorded in .local/state.json; run `node stack.mjs down` first');
  build(rebuild);
  const id = Date.now().toString(36);
  const dir = join(LOCAL, 'run-' + id);
  mkdirSync(dir, { recursive: true });
  const st = { id, dir, pids: {}, containers: [], db: 'aa_qa_w1_' + id };
  writeState(st);
  const save = () => writeState(st);
  const tls = join(dir, 'tls');
  certs(tls);
  st.ca = join(tls, 'ca.crt');
  database(st.db); save();

  st.ports = { server: await freePort(), web: await freePort(), fakeHttp: await freePort(), fakeHttps: await freePort(), fakeHttp2: await freePort() };
  st.secrets = { manager: randomBytes(24).toString('hex'), admin: randomBytes(24).toString('hex'), master: randomBytes(32).toString('base64'), modelKey: 'sk-fake-' + randomBytes(12).toString('hex'), modelKey2: 'sk-fake2-' + randomBytes(12).toString('hex'), intentKey: 'sk-intent-' + randomBytes(12).toString('hex') };
  st.serverOrigin = `https://127.0.0.1:${st.ports.server}`;
  st.webOrigin = `http://127.0.0.1:${st.ports.web}`;
  save();
  const baseEnv = { PATH: process.env.PATH, HOME: process.env.HOME };

  // fake model: plain HTTP (Server relay; loopback origin must be approved by policy) + HTTPS (Manager intent gate)
  const fake = spawnLogged('fake-model', 'node', [join(HERE, 'fake-model.mjs'), JSON.stringify({
    httpPort: st.ports.fakeHttp, http2Port: st.ports.fakeHttp2, httpsPort: st.ports.fakeHttps, cert: join(tls, 'srv.crt'), key: join(tls, 'srv.key'),
    keys: { [st.secrets.modelKey]: 'responses', [st.secrets.modelKey2]: 'chat', [st.secrets.intentKey]: 'intent' },
    trace: join(dir, 'fake-model-trace.jsonl'),
    siteOk: null, // filled by e2e through POST /__config
  })], baseEnv);
  st.pids.fake = fake.pid; save();
  await waitFor(async () => (await fetch(`http://127.0.0.1:${st.ports.fakeHttp}/__health`)).ok, 'fake model');

  // 晴日小舖 fixtures (containers, worker image has node)
  st.shops = {};
  for (const [name, scenario] of [['ok', 'E01'], ['bad', 'E10']]) {
    const cname = `aa-qa-w1-shop-${name}-${id}`;
    sh('docker', ['run', '-d', '--name', cname, '--label', LABEL, '-v', join(REPO, 'scripts/test') + ':/qa:ro', '-v', join(HERE, 'shop-relay.mjs') + ':/relay.mjs:ro',
      '--entrypoint', 'node', IMAGE, '/relay.mjs', scenario]);
    st.containers.push(cname); save();
    await waitFor(() => sh('docker', ['logs', cname]).stdout.includes('listening'), 'shop ' + name);
    const ip = sh('docker', ['inspect', '-f', '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}', cname]).stdout.trim();
    st.shops[name] = { scenario, container: cname, origin: `http://${ip}:8080`, sha256: JSON.parse(sh('docker', ['logs', cname]).stdout.trim().split('\n').pop()).sha256 };
  }
  save();

  // Server: no Corgi / AgentGateway variable at all.
  const art = join(dir, 'artifacts'); mkdirSync(art);
  const serverEnv = { ...baseEnv,
    DATABASE_URL: `postgres://${PG.user}:${PG.pass}@${PG.host}:${PG.port}/${st.db}?sslmode=disable`,
    MANAGER_TOKEN: st.secrets.manager, WHIPPET_ADMIN_TOKEN: st.secrets.admin, WHIPPET_PUBLIC_ORIGIN: st.serverOrigin,
    PORT: String(st.ports.server), WHIPPET_BIND_HOST: '127.0.0.1', TLS_CERT_FILE: join(tls, 'srv.crt'), TLS_KEY_FILE: join(tls, 'srv.key'),
    WHIPPET_SECRET_MASTER_KEY: st.secrets.master, ARTIFACT_DIR: art,
    WHIPPET_TOOL_REGISTRY_PATH: join(REPO, 'contracts/tools/registry.json'), WHIPPET_SKILLS_PATH: join(REPO, 'runtimes/worker/skills') };
  const server = spawnLogged('server', join(LOCAL, 'bin/whippet-server'), [], serverEnv);
  st.pids.server = server.pid; st.serverEnv = Object.keys(serverEnv); save();
  const api = makeClient({ base: st.serverOrigin, ca: readFileSync(st.ca), origin: st.serverOrigin, adminToken: st.secrets.admin });
  await waitFor(async () => (await api.call('GET', '/readyz')).status === 200, 'server readyz');

  // Manager (native binary; talks to Docker for Workers). No Corgi variable, no provider key.
  const work = join(dir, 'work'); mkdirSync(work);
  const managerEnv = { ...baseEnv, SERVER_URL: st.serverOrigin, SERVER_CA_FILE: st.ca, MANAGER_TOKEN: st.secrets.manager, MANAGER_ID: MANAGER_ID,
    WORKER_IMAGE: IMAGE, WORK_DIR: work, MAX_WORKERS: '1', WHIPPET_MANAGED_AUTHOR: 'true',
    WHIPPET_TOOL_REGISTRY_PATH: join(REPO, 'contracts/tools/registry.json'),
    WHIPPET_AUTHOR_INTENT_BASE_URL: `https://127.0.0.1:${st.ports.fakeHttps}/intent/v1`, WHIPPET_AUTHOR_INTENT_MODEL: 'fake-intent',
    WHIPPET_AUTHOR_INTENT_API_KEY: st.secrets.intentKey, WHIPPET_AUTHOR_INTENT_CA_FILE: st.ca };
  const manager = spawnLogged('manager', join(LOCAL, 'bin/whippet-manager'), [], managerEnv);
  st.pids.manager = manager.pid; st.managerEnv = Object.keys(managerEnv); save();

  const web = spawnLogged('web-proxy', 'node', [join(HERE, 'web-proxy.mjs'), join(LOCAL, 'web-dist'), String(st.ports.web), st.serverOrigin, st.ca], baseEnv);
  st.pids.web = web.pid; save();
  log('stack up', JSON.stringify({ server: st.serverOrigin, web: st.webOrigin, db: st.db, shops: Object.fromEntries(Object.entries(st.shops).map(([k, v]) => [k, v.origin])) }));
  return st;
}

export async function down() {
  const st = readState();
  if (!st) { log('no stack recorded'); return; }
  for (const [name, pid] of Object.entries(st.pids || {}).reverse()) {
    try { process.kill(pid, 'SIGTERM'); log('stopped', name, pid); } catch {}
  }
  await sleep(1500);
  for (const pid of Object.values(st.pids || {})) { try { process.kill(pid, 0); process.kill(pid, 'SIGKILL'); } catch {} }
  // Worker containers created by our Manager, plus our shops.
  const ids = sh('docker', ['ps', '-aq', '--filter', 'label=whippet.manager.id=' + MANAGER_ID], { allowFail: true }).stdout.split(/\s+/).filter(Boolean);
  if (ids.length) sh('docker', ['rm', '-f', ...ids], { allowFail: true });
  for (const c of st.containers || []) sh('docker', ['rm', '-f', c], { allowFail: true });
  if (st.db) sh('docker', ['exec', PG.container, 'psql', '-U', PG.user, '-d', 'postgres', '-c', `DROP DATABASE IF EXISTS ${st.db} WITH (FORCE)`], { allowFail: true });
  rmSync(join(LOCAL, 'state.json'), { force: true });
  log('stack down (kept', PG.container + ')');
}

if (import.meta.url === pathToFileURL(process.argv[1]).href) {
  const cmd = process.argv[2];
  if (cmd === 'up') await up({ rebuild: process.argv.includes('--rebuild') });
  else if (cmd === 'down') await down();
  else { console.log('usage: node stack.mjs up|down [--rebuild]'); process.exit(2); }
  process.exit(0);
}
