# Manual release

English | [繁體中文](../../../deploy/release.md)

For a separate PostgreSQL, a Web app at the root path, a Server with native TLS and Runners that connect over HTTPS. It uses the base Compose files with the TLS and CA overrides. You need Python 3.9+, the Docker CLI and Compose v2 or later with support for `up --wait-timeout`. If `docker-compose` is in PATH it is used first, so make sure it is not an old version. Confirm that the current Docker context is local. For a shared database, a subpath, managed authoring or extra settings, follow the [deployment guide](../../../deploy/README.md) instead.

## Prepare the release and settings

Build from a clean export of version control without secrets or work data. Only build and pull with the [build commands](../../../deploy/README.md#local-startup), using one unique version tag, and record the commit, image IDs, settings version and migration checksums. Put the Server, Web, PostgreSQL and Flyway images on the service host, and the Manager and Worker images on the runner host. Both use source code of the same version. This tool does not build, pull or load development seed data.

Each side uses one regular UTF-8 file outside version control with mode 0600. Write one `KEY=value` per line, without quotes or variable expansion. Only the fields below are accepted, and all are required. Lines may start with # as comments. Do not use the development .env directly.

| Location | Fields and rules |
| --- | --- |
| Both | `WHIPPET_IMAGE_TAG` must be the same on both sides and cannot be local or latest. Both share `MANAGER_TOKEN`. Each sets `WHIPPET_SERVER_CA_PATH` to a public CA file |
| Server | `WHIPPET_PROJECT_NAME` is fixed and unique, and affects data volume names. The database and user stay whippet. Set `POSTGRES_PASSWORD`, `WHIPPET_ADMIN_TOKEN` and `WHIPPET_SECRET_MASTER_KEY` separately |
| Server | `WEB_PORT` and `SERVER_PORT` use different ports from 1 to 65535. `WHIPPET_PUBLIC_ORIGIN` is the public Web HTTPS origin. `WHIPPET_SERVER_TLS_DIR` holds server.crt and server.key, readable by container UID 65532. The SAN covers server and the actual upstream name |
| Runner | `WHIPPET_RUNNER_PROJECT_NAME` differs from the Server project name. `SERVER_URL` is an HTTPS origin that reaches the Server. `MANAGER_ID` is stable and unique, and `MAX_WORKERS` is 1 to 64. `WORK_DIR` is an existing, writable, dedicated and persistent directory with the same path on the host and in the daemon. `DOCKER_SOCKET_PATH` points to the local Unix socket |

Project names start with a lowercase letter or digit and may contain underscores and hyphens. Paths are absolute and limited to letters, digits, slashes, dots, underscores and hyphens. An origin uses a DNS name and an optional port, without a path or trailing slash. Create each of the two tokens and the database password with `openssl rand -hex 32` and the master key with `openssl rand -base64 32`, and write them directly to protected secret storage. Keep the original keys. Limit Docker admin access, because container environments contain secrets.

## Preflight and manual switch

Run from the project root. The shell variables below point to the settings file on that host. Preflight only reads the settings, checks formats and paths, and runs Compose config. It does not contact the daemon or verify certificate chains, image contents, data volumes or the network.

```sh
python3 -B deploy/release.py server "$SERVER_SETTINGS"
python3 -B deploy/release.py runner "$RUNNER_SETTINGS"
```

1. Check the target host, project names, existing volumes, image IDs and certificate expiry. Both ports are bound to loopback only. Prepare a public HTTPS proxy to the Web app and a restricted Server HTTPS/WSS entry for the Runner, and keep Upgrade. For an empty database, first plan the authorized setup of identities and workspaces. Keep the entry point isolated until sign-in is verified.
2. Stop intake and dispatch, let tasks finish, and stop the old Manager and writers. Back up PostgreSQL, server_data, the Runner journal, settings, keys and old images from the same point in time, and confirm that they can be restored. Confirm that the migration is compatible. Never overwrite a V1 that was already applied.
3. For a new installation, first run the Server command below. When Flyway has succeeded and the Server and Web app are healthy, run the Runner command. For an upgrade that also synchronizes Skills, follow the [Manager order](../../../services/manager/README.md#build-and-start) and update the runners before switching the Server. Keep only one side taking work.

```sh
python3 -B deploy/release.py server "$SERVER_SETTINGS" --apply
python3 -B deploy/release.py runner "$RUNNER_SETTINGS" --apply
```

## Acceptance and rollback

- If config fails, check the fields and mounts. If inspect fails, check the local versions. If up fails, some services may already have changed, so stop the switch. Use `docker ps -a --filter "label=com.docker.compose.project=$PROJECT"` to see the project, confirm that migrate exited with 0, and check logs of failed services in a controlled terminal without sharing the raw text.
- Check DB readiness with `docker exec "$SERVER_CONTAINER" /app/whippet-server healthcheck` and the public entry with `curl -fsS "$WEB_ORIGIN/" -o /dev/null`. Also check sign-in, rejection of unauthorized access, Manager heartbeat and capacity, a passing synthetic script and one with a failed assertion, reports and live view. A started Manager only shows that the process runs. Open the traffic only after confirming that old tasks were not sent again.
- If something goes wrong, block the entry point and dispatch, keep a snapshot of the failure, stop the new Manager and Server, and reconcile each task. If the schema and data are compatible, run preflight and the manual switch again with the old code, settings and verified images. If not, first restore the database, attachments, journal and original keys of the same set in an isolated environment. Check the versions, decryption and reports before switching back. Do not clear volumes, force checksum repairs or run two schedulers at once.

## Local CI

In an isolated copy, set a writable TMPDIR and run `python3 -B deploy/test_release.py -v`. It runs Compose config with synthetic data and simulates the socket check, image lookup and startup. Nothing is released. See the [drill](../../../deploy/README.md#drill) for a full restore.

## Improvements before going live

For now, limit this to isolated acceptance and do not open it to the public. Stay isolated while any P0 item is open. Complete P1 before regular releases. Choose P2 items by deployment mode, and pass them before switching traffic if they apply.

**What was verified** The deployment tool checks only ran Compose config parsing on both sides, listing of the image set, and rejection of wrong input. The socket check, image lookup and startup were simulated. No images were built or pulled, no containers started, no real certificates or proxy handshakes verified, no Flyway or data restore run, and no full Go, Worker or Web regression, multi-host or paid calls made. All conditions below still need acceptance in the target environment.

### P0 Identity, isolation and recovery

| Improvement and risk | Acceptance condition |
| --- | --- |
| The [first sign-in](../../../services/server/README.md) uses development identities or an admin token. In an empty production database, nobody may be able to sign in, or operators cannot be traced. | Record the source of real identities and how the first administrator is created and revoked. Sign in to an empty database without development seeds, and confirm that impersonation, access across workspaces and an old session after revocation are all rejected. |
| The [database settings](../../../deploy/compose.server.yml) share credentials for initialization, migration and the application, so a compromised application could change the schema. The current connection does not use TLS. | Separate the roles for initialization, migration, backup and the application. Verify that the application can read and write business data but cannot run DDL or read beyond its rights. This tool only supports a separate internal database. For connections across hosts, verify encryption and reject wrong credentials. |
| The [Runner](../../../deploy/compose.runner.yml) mounts the Docker socket and a writable directory. If these rights reach a Worker, the host and other tasks could be affected. | Check the [Manager and Worker boundary](../../../services/manager/README.md) on a dedicated host. With two synthetic tasks, verify that a Worker cannot access the socket, deployment credentials, host secrets or the other task's files, that other network destinations are rejected, that resource limits apply, and that containers and temporary data are released after cancelling. |
| Mismatched versions of the database, attachments, keys and journal can cause decryption failures, lost reports or repeated dispatch. | Follow [Switch over and roll back](../../../deploy/README.md#switch-over-and-roll-back) and restore in isolation from backups of the same point in time with matching settings and original keys. Confirm that secrets can be decrypted, old reports and attachments are readable, only one scheduler takes work, and tasks waiting for reconciliation were not repeated. Set the allowed data loss and recovery time in advance and compare them with measured values. |

### P1 Release and operations

- **Traceable releases** The [release tool](../../../deploy/release.py) only confirms that the images exist locally, and a tag may point to different content. The approved list must bind the commit, each image digest and the SQL checksums. Replace each with a wrong version and confirm that both sides stop before startup.
- **Failure alerts** Runners can stop while the Web app and API are healthy. Set alert thresholds for the Manager heartbeat, queue wait time, remaining attachment space, failure rate and backup age. Simulate each failure and recovery, and confirm that the person responsible is notified and can act on the documentation.
- **Merging and handover** Manual preflight alone can miss regressions. Make [local CI](#local-ci) and the regression tests with an isolated database and browser part of the merge checks. Verify that a failure blocks the merge, while the release stays manual. Have the next maintainer practice the first build, key rotation and recovery from the documentation, and confirm that existing data can be decrypted.

### P2 Checks for specific setups

- **Remote and heavy load** Disconnects or restarts can lose or repeat tasks. With the [Manager settings](../../../services/manager/README.md#settings), interrupt connections and restart hosts at the planned concurrency, then reconcile. Confirm that each task has only one final result and that the number of runs stays within the limit.
- **Proxy and live view** A [subpath deployment](../../../deploy/README.md#deploy-under-a-subpath) or a proxy reload can interrupt streams. Reload the proxy during a long live view, and verify routing, WebRTC reconnection and fallback. Confirm that no picture is sent while a sensitive screen is paused, and that unauthorized report downloads are rejected.
- **Managed capabilities** A wrong source assignment or model outage can cause unauthorized use and extra cost. Before enabling, use the [shared Harness](../../requirements/usecase-agent-platform.md#agent-harness) (Chinese) to verify that MCP and external agents can only use authorized sources. Simulate an outage and an exhausted budget, and confirm that failures can be traced and no requests go beyond the budget.

On the product side, follow W2-06, W3-02 to W3-05 and AA-14 and AA-15 in the [implementation plan](../../tracking/implementation.md) (Chinese), which records progress and evidence. When walking through the [main flows](../SPEC.md#5-main-flows), confirm that drafts can be restored, old evidence becomes invalid after a change, and modules in a batch are all committed or all rolled back. Passing the deployment preflight does not replace this acceptance.
