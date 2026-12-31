# Deploying Whippet

English | [繁體中文](README.zh-TW.md)

[Manual release and preflight](../docs/en/deploy/release.md) · [Local startup](#local-startup) · [Server TLS](../services/server/README.md#compose-https) · [Manager](../services/manager/README.md) · [Corgi setup](../docs/en/guides/corgi-operations-runbook.md) · [External AI endpoint](../docs/en/deploy/interactive.md)

## Prepare and start

1. By default, build the Server, Web, Manager and Worker of the same version from the project root. To update only the Web app, first confirm that the Server API, shared contracts and settings are compatible, record the actual image and commit of each, then check sign-in, deep links and live connections. The Server build needs to download the [Corgi Go SDK v0.1.0](https://github.com/kywk/corgi/tree/sdks/go/v0.1.0/sdks/go), and its build context must contain `runtimes/worker/skills`. For offline deployment, prepare these four images, PostgreSQL, Flyway and the matching migration files.
2. Use a separate database, data volume and work directory for a new environment. Run `sh deploy/init-local.sh` to create the local settings. A production deployment also needs admin credentials, a Manager Token and a vault master key. Protect the settings file. Provide the master key through `WHIPPET_SECRET_MASTER_KEY`, or mount a read-only file and set `WHIPPET_SECRET_MASTER_KEY_FILE` to its path in the container. You need the original key to restore.
3. Use `compose.server.yml` and confirm that PostgreSQL is healthy, Flyway succeeded, the Server is ready and the Web app works. Leave out the local seed override in production. Use HTTPS for external access. `WHIPPET_PUBLIC_ORIGIN` contains only the scheme, host and any required port. Managing secrets needs a protected connection, so also check the transport to the Server when a reverse proxy terminates TLS.
4. Start the Manager with `compose.runner.yml`. The Worker is a build target that the Manager starts for each task. Check that the Manager is online, the work directory is writable and a normal test produces a report. For managed authoring or browsers, turn on `WHIPPET_MANAGED_AUTHOR` or `WHIPPET_MANAGED_BROWSER` as needed and use an HTTPS `SERVER_URL`.
5. If you use Corgi, also confirm that the Server trusts the Gateway certificate. Then follow [the new workspace flow](../docs/en/guides/corgi-operations-runbook.md) to create the source and check the two A2A aliases and JWKS. The site manages the Gateway, parent project and key. Workspaces that do not use Corgi need no subproject.

For TLS between the Web app and the Server, set `WHIPPET_SERVER_TLS_DIR` and `WHIPPET_SERVER_CA_PATH`, and add `compose.server.tls.yml` after the base Compose file. The certificate must cover the upstream name used by the Web app. If the Manager uses a private CA, add `compose.runner.ca.yml`. The outer entry point needs its own public HTTPS.

## Local startup

Requirements: Docker Engine, Docker Desktop or OrbStack, Docker Compose v2 or later, and `openssl`. Run from the repo root:

```sh
# Create deployment tokens, the database password, the vault key and a persistent work directory. Keeps an existing .env.
sh deploy/init-local.sh

# Build the service images. Build again after the code changes.
docker compose --env-file deploy/.env -f deploy/compose.server.yml build server web
docker compose --env-file deploy/.env -f deploy/compose.runner.yml build manager worker
docker compose --env-file deploy/.env -f deploy/compose.server.yml pull postgres migrate

# Start the local example environment. The local override makes the Server wait for the seed data.
docker compose --env-file deploy/.env -f deploy/compose.server.yml \
  -f deploy/compose.server.local.yml --profile local up -d --no-build --wait
docker compose --env-file deploy/.env -f deploy/compose.runner.yml -f deploy/compose.runner.local.yml up -d --no-build manager
```

The first build needs the Docker base images and locked dependencies. The startup order is PostgreSQL ready → Flyway `migrate` succeeds → local `seed-local` succeeds → Server ready → Web. The Server checks the Flyway schema version at startup, and the Manager starts a Worker for each task.

Open **http://localhost:18080**, sign in with the preselected **QA User**, choose the passing example "固定頁面：成功範例" and run it. To manage roles, Workspaces or MCP Tokens, choose another identity before signing in. Server readiness is at **http://localhost:18081/readyz**. The Web app and Server are bound to `127.0.0.1`, and PostgreSQL stays in the Compose network. [Roles and permissions](../docs/en/contracts/whippet-v1.md)

The example "固定頁面：斷言失敗範例" ends in `failed` on purpose, so you can check the failed state and its report. Both scripts use local HTML through `page.setContent`. The fixed development identities come from the local seed data, and by default you sign in by choosing one. If `WHIPPET_ADMIN_TOKEN` is set, sign-in asks for that admin key. Authoring needs an available agent source. Published Playwright tests run without one.

Stopping keeps the database, reports and runner journal. To start again, run the two `up` commands above.

```sh
docker compose --env-file deploy/.env -f deploy/compose.runner.yml -f deploy/compose.runner.local.yml stop manager
docker compose --env-file deploy/.env -f deploy/compose.server.yml \
  -f deploy/compose.server.local.yml --profile local stop
```

`deploy/.env` and `deploy/.local/` stay on this machine. Keep the original database password, deployment tokens, vault key, Manager ID and journal. To isolate another deployment, set `WHIPPET_PROJECT_NAME`, `WHIPPET_RUNNER_PROJECT_NAME` and `WHIPPET_IMAGE_TAG` during the first initialization. The two projects connect through `<WHIPPET_PROJECT_NAME>-control`. Deployments on the same host also need their own ports.

## Production Compose deployment

These commands are for a basic deployment at the root path with a separate Web service. Before opening it to others, using a subpath or setting up Corgi, prepare TLS, secrets and build arguments as described in [Prepare and start](#prepare-and-start).

```sh
docker compose --env-file deploy/.env -f deploy/compose.server.yml up -d --no-build --wait
```

In an empty database, Flyway applies V1 to V4 in order. A database with a matching older version only gets the later ones. Workspaces, tests and development identities start empty in production. Switching profiles does not remove existing data. To clear the database of the local example environment and load the seed data again, stop the Manager first, then run `sh scripts/db/reset-local.sh`. This empties the database that the current `deploy/.env` points to.

If the Manager shares the Docker daemon with the Server, use the local runner command above. On another host, set that host's `SERVER_URL`, the same `MANAGER_TOKEN` and a writable `WORK_DIR`, and use only `compose.runner.yml`. Add `compose.runner.ca.yml` for a private CA. [Manager deployment](../services/manager/README.md#build-and-start) · [Compose HTTPS settings](../services/server/README.md#compose-https)

If the same Server process also serves the Web app, put the frontend build output in the application image and set `WHIPPET_WEB_ROOT` to the static file directory. `WHIPPET_WEB_PORT` defaults to 80. The API keeps using the existing `PORT` and TLS settings. With the Web app enabled, the built-in health check covers both the home page and API readiness.

## Gateway with a Lab CA

The [Lab Masa offline deployment](lab-masa/README.md) already mounts the public CA bundle read-only into the Server. In a regular Compose deployment, `compose.server.tls.yml` only gives the Web app a CA to trust its upstream. If the Gateway uses a private CA, also mount a public PEM with the required trust roots into the Server and point `SSL_CERT_FILE` in the container to it. After recreating the Server, check REST Discovery and JWKS of the parent project, automatic subproject creation on the first assignment, and [standard A2A and receipt acceptance](../docs/guides/agent-gateway-integration.md#工作區驗收) (Chinese).

## Deploy under a subpath

This example uses `/qa/` on the same origin. The default Web image uses the root path, and the Compose build argument is fixed to `/api`. For a subpath, change both the Vite asset base and the API base. Build in `apps/web` with the project dependencies installed:

```sh
npm run typecheck
VITE_API_BASE_URL=/qa/api npm exec --offline -- vite build --base=/qa/
```

Deploy this `dist/` to the static root of the Web service, or include it in the application image and set `WHIPPET_WEB_ROOT`. Make sure this output is used at startup, and that the default Dockerfile does not rebuild it for the root path. Changing environment variables at run time cannot rewrite JS that is already built.

| External path | Reverse proxy and checks |
| --- | --- |
| `/qa/` | Redirect `/qa` to the home page with a trailing slash. Remove the prefix only once when forwarding. Check that reload, JS and CSS work, and that a missing asset does not return the home page |
| `/qa/api/…` | Forward to `/api/…` and keep the method, query, Host, Origin, authorization and streaming. Support WebSocket Upgrade and turn off buffering for streams. API errors must not fall through to the SPA |
| Response headers | Change the Path of the admin Cookie from `/api` to `/qa/api`, also when sign-out clears it. Add the prefix to `/api/…` Locations that point back to this site, without adding it twice. Do not log report URLs, which contain short-lived authorization |
| `/qa/mcp` (optional) | Forward exactly to `/mcp` and keep Authorization and Origin. Clients use the full public URL |

In a new browser session, check sign-in, reload, that sending work returns 202, that its Location can be looked up, and that sign-out ends the session. With a Run that has a report and a valid browser lease, also check report redirects and live connections. If you lack the test data, record those items as not verified. The Gateway has its own prefix, so the Whippet API rewrite does not apply to it.

## Switch over and roll back

First stop intake and schedules on the old entry point, check open tasks and costs, and back up the database, application data, settings and original image versions. After switching, confirm that only one set of services takes work. Look up existing work first, then send a new synthetic task.

This version of the Server needs database V4. Stop the old Server and take a backup. Run Flyway migrate and validate with the `services/server/db/migration/` of the same version, then start the new Server. In a Compose deployment, the `migrate` service does this step. The Server only accepts a database that matches its embedded files, so an older Server cannot use an upgraded database. To go back, restore the backup taken before the upgrade, then start the old Server.

To recover, isolate new traffic and reconcile accepted work first. Then restore the matching services, data and routes, so that old and new schedules never run together.

## Drill

`IMAGE_TAG="$TAG" sh scripts/test/deploy/drill.sh` covers migrating and validating an empty database, refusing to start with the wrong database, checksum or an older version, and stopping dispatch, taking a snapshot and restoring to a new database without running two servers. It only touches random databases it creates in the isolated container `whippet-aa-testdb`.
