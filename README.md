![The Whippet test flow, from writing a test in a conversation to browser validation, report review and publishing by a person.](docs/assets/brand/hero.png)

# Whippet

Whippet is a self-hosted Playwright testing platform. QA describes a scenario in a conversation, checks the real validation report, and then decides whether to publish.

English | [繁體中文](README.zh-TW.md)

[![Website](https://github.com/kywk/whippet/actions/workflows/pages.yml/badge.svg)](https://github.com/kywk/whippet/actions/workflows/pages.yml)

## Why

The QA people who know a product best may not write Playwright. AI can write the script for them, but AI saying "passed" does not mean the test passed, and a script may relax its expectations just to get there.

Whippet is for teams that want to create browser tests in a conversation while keeping the evidence, the access scope and the decision to publish. The service and its data stay in your own environment.

## How it works

```text
Describe a scenario ─▶ AI drafts the test ─▶ A real browser validates it ─▶ QA reviews and publishes ─▶ Run it again (no AI needed)
```

- **Evidence decides**: "passed" must match a stored run. Changing a draft immediately invalidates its earlier validation.
- **People publish**: AI and external agents cannot publish, and a repair must not relax expectations.
- **Limited access**: scripts can only reach sites approved for the workspace, and test credentials are not given to the model by default.
- **Shared steps**: turn flows such as sign-in into pinned versions that several tests can use.
- **Your choice of AI**: connect a model directly, bring an external agent, or use [Corgi](https://github.com/kywk/corgi). Published tests depend on none of them.
- **Visible runs**: watch the browser live, then check screenshots, logs and the Playwright report. The interface is in English and Traditional Chinese.

## Quick start

**See the interface first.** You need Node.js 22.12 or later and Python 3. This builds the website and a demo with synthetic data on your machine, without a database.

```sh
npm ci --prefix apps/web
node scripts/site/build.mjs --out _site
python3 -m http.server 8000 --bind 127.0.0.1 -d _site
```

Open <http://127.0.0.1:8000/demo/> to see tests, runs and reports.

**Start the full platform.** You need Docker, Compose v2 or later and `openssl`. The first build downloads a browser image and takes longer.

```sh
sh deploy/init-local.sh
docker compose --env-file deploy/.env -f deploy/compose.server.yml build server web
docker compose --env-file deploy/.env -f deploy/compose.runner.yml build manager worker
docker compose --env-file deploy/.env -f deploy/compose.server.yml -f deploy/compose.server.local.yml --profile local up -d --no-build --wait
docker compose --env-file deploy/.env -f deploy/compose.runner.yml -f deploy/compose.runner.local.yml up -d --no-build manager
```

1. Open <http://localhost:18080> and sign in with the preselected **QA User**.
2. Run the passing example "固定頁面：成功範例". It passes and you can open its report.
3. Run the failing example "固定頁面：斷言失敗範例". It fails on purpose, and the report shows which expectation was not met.

The examples run without AI. To create a test in a conversation, continue with the [user guide](docs/en/guides/usage.md). The [deployment guide](deploy/README.md#local-startup) explains how to stop it.

**Upgrade an existing environment.** The new Server needs the V4 migration applied to the database first, and an older Server cannot use the upgraded database. Back up before you upgrade, and restore that backup to roll back. See [Switch over and roll back](deploy/README.md#switch-over-and-roll-back) for the steps.

## Documentation

| Goal | Document |
| --- | --- |
| Create and run tests | [User guide](docs/en/guides/usage.md) |
| Deploy, upgrade and roll back | [Deployment guide](deploy/README.md), [Server settings](services/server/README.md) |
| Connect a model or agent | [Agent sources](docs/en/architecture/agent-gateway.md), [MCP guide](docs/en/guides/mcp-agent.md) |
| Understand the behavior and design | [Product specification](docs/en/SPEC.md), [architecture](docs/en/architecture/design.md), [glossary](docs/en/GLOSSARY.md) |
| Integrate with the API | [Platform contract](docs/en/contracts/whippet-v1.md), [HTTP routes](docs/en/contracts/http-routes.md) |
| Other topics | [Documentation index](docs/README.md) |

## Status, contributing and license

Whippet is in development and has no released version yet. It currently signs in with four fixed development identities, without account registration or SSO, so read the [deployment guide](deploy/README.md) before opening it to others. See the [implementation plan](docs/tracking/implementation.md) (Chinese) for unfinished work.

Issues and pull requests are welcome. Read [Development and verification](docs/en/guides/development.md) before making changes, and include the checks you ran.

Licensed under the [Apache License 2.0](LICENSE). See [NOTICE](NOTICE) for the copyright notice. Third-party components in the container images have their own licenses, and the notices still to be added are listed in the [component inventory](docs/release/image-components.md) (Chinese).
