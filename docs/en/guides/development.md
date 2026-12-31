# Development and verification

English | [繁體中文](../../guides/development.md)

This guide explains how to prepare the environment, run the checks and submit changes. See the [product specification](../SPEC.md) for product behavior and the [architecture](../architecture/design.md) for how components relate.

## Prepare

- Go 1.27.5 or later and Node.js 22.19 or later. The `go.mod` and `package.json` of each module decide the version.
- Browser checks need Playwright Chromium. The Web app also needs WebKit.

```sh
npm ci --prefix apps/web
npm ci --prefix runtimes/worker
npx --prefix runtimes/worker playwright install chromium webkit
```

If the browsers are not in the default directory, set `PLAYWRIGHT_BROWSERS_PATH`.

## Run the checks

Run them in the module directory unless stated otherwise.

| Module | Command |
| --- | --- |
| Web `apps/web` | `npm run dev` starts a development server, `npm test` builds and runs all checks |
| Server `services/server` | `go vet ./...`, `go test ./...` |
| Manager `services/manager` | `go vet ./...`, `go test ./...` |
| Worker `runtimes/worker` | `npm run build`, `npm test`. Sandbox cases only run on Linux |
| Agent Bridge `runtimes/agent-bridge` | Install and build the Worker first, then `npm run build`, `npm test` |
| Website `apps/site` | From the root, `node scripts/site/build.mjs --out _site` |
| Documents | From the root, `node scripts/check-docs.mjs` |

For Server integration tests, add `-tags integration` and point `TEST_DATABASE_URL` to an isolated PostgreSQL with all Flyway migrations applied. The tests write data, so never point them at a database in use. For how to start each module, see [Server](../../../services/server/README.md#run), [Manager](../../../services/manager/README.md), [Worker](../../../runtimes/worker/README.md) and [Agent Bridge](../../../runtimes/agent-bridge/README.md).

## Rules for changes

- **Compatibility**: prefer additions, and keep existing entry points and default behavior.
- **Database**: never change a merged Flyway file. Add the next `V<N>__<description>.sql` for a schema change.
- **Tests**: keep the original assertions and expected values when repairing a test. Publishing gates, repeated requests, freeing capacity and rejecting access across workspaces need automated tests.
- **Routes**: update the [route index](../contracts/http-routes.md) when you add or remove an HTTP route. A Server test compares it.
- **Interface text**: put it in `apps/web/src/locales/`, with the same keys and parameters in every language. Server sentences carry a code, and their translations are in `server.json` of each language.
- **Documents**: `README.md` is English, and `README.zh-TW.md` next to it is Chinese. Other English versions are in `docs/en/`. Update both languages together.
- **Secrets**: do not commit `.env`, keys, real credentials or internal service names.

See [DESIGN.md](../../../DESIGN.md) (Chinese) for interface design.

## Submit a change

Describe the problem, your approach and the checks you ran. Also list checks you could not run. If behavior changes, update the product specification and contracts too.
