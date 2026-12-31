# Lab Masa offline deployment (Whippet 53f3d01 · Corgi v2)

English | [繁體中文](README.zh-TW.md)

Covers the tools, Compose files, templates and isolated tests in this directory, and the original Dockerfiles of the four components. The workstation needs Python 3.11+, Git, Docker and Compose 2.30+. The build host must be able to get base images and dependencies, with flyway/flyway:13.15.0 for the target platform loaded in advance. The Lab needs a dedicated PostgreSQL 16, an existing external network, an HTTPS reverse proxy and enough memory to hold a restored database. The workstation must stay connected.

## Private settings

Create one 0700 directory for each environment under deploy/.local/ or a restricted directory on the host. With umask 077, copy env.example to lab.env and fill in only the fields that each command needs. Never put settings, Tokens, keys, dumps, reports or raw records with personal data in Git or QA evidence.

- HOST comes from socket.gethostname() and ENGINE from `docker info --format '{{.ID}}'`. CA is an absolute path, and CA_SHA256 is checked through a separate trusted channel. ORIGIN is the Whippet HTTPS origin, at the root path only. ADMIN_TOKEN matches WHIPPET_ADMIN_TOKEN.
- POSTGRES is the container name. DB_PROJECT and PG_MOUNT match the Compose project label and the Source of /var/lib/postgresql/data. The service label must be postgres, and OWNER must be able to run psql and pg_dump locally in the container. DB starts with whippet_. PASSWORD has at least 12 letters, digits, underscores or hyphens. REPORTS is the absolute path of a dedicated artifacts directory that UID 65532 can write. The existing proxy forwards to port 80 of PROJECT-web-1 and keeps WebSocket.
- server.env in the same directory uses plain KEY=value lines and provides MANAGER_TOKEN, WHIPPET_ADMIN_TOKEN and WHIPPET_SECRET_MASTER_KEY. The SAN of tls/server.crt includes PROJECT-server-1, only the Server can read tls/server.key, and the CA must cover the internal and external trust chains. key-recovery.md records the original key version, stored separately, and how to recover it. Backups contain private settings, so keep them in encrypted, restricted storage.
- Super Admins see system health on the managed Manager page. The deployment tool checks the Flyway checksum of each version. Set `WHIPPET_HEALTH_WORKSPACE_ID` and `WHIPPET_HEALTH_MANAGER_ID` (without `manager:`) in the private server.env. Health covers the Server, DB, Flyway, storage, vault, Manager, capacity, Worker and site. It shows unknown when evidence is missing or older than 90 seconds.
- CA is a public PEM bundle with the trust roots for the entry point, Server, Gateway and intent classification service. Do not mix in private keys. Compose mounts the same file read-only into the Server as `/run/lab-ca.pem` (`SSL_CERT_FILE`) and into the Web app as `/ca.pem`. The Runner reads it through `SERVER_CA_FILE` and `WHIPPET_AUTHOR_INTENT_CA_FILE`. Make sure the container users can read it. After replacing it, check CA_SHA256 again, recreate the containers and repeat the diagnosis.

## Command order

Run these in deploy/lab-masa. C points to the private lab.env, B is the new bundle directory, and H is the SHA-256 of manifest.json delivered by a trusted source. The Lab only needs lab.tar, sql and the manifest. The workstation only needs runner.tar, sql and the manifest.

```sh
scripts/build.sh --commit 53f3d01 --platform linux/arm64 --bundle "$B"
# After delivering the bundle and checking H, deploy in the Lab. For an existing environment, back up first and remove --empty from the next line.
scripts/deploy.sh --config "$C" --bundle "$B" --manifest-sha256 "$H" --empty
# After the workspace setup below and registering the Manager, run on the workstation
scripts/provision.sh --config "$C"
scripts/provision.sh --config "$C" --apply
scripts/start-runner.sh --config "$C" --bundle "$B" --manifest-sha256 "$H"
scripts/doctor.sh --config "$C" --json
scripts/smoke.sh --config "$C" --workspace "$TEST_WS" --site "$FIXED_SITE" --operator "$OPERATOR" --confirm-write
```

build uses HEAD by default, or --commit or --worktree. The snapshot contains only the build sources of the components, the bundled Corgi SDK and the tool registry, so keep private data out of the source tree. The manifest records Docker image IDs. An older snapshot with only V1 keeps a single SHA-256 in `sql`. In newer ones, `sql` maps file names to SHA-256 and contains `V1__schema.sql`, `V2__interactive_mcp.sql`, `V3__interactive_execution.sql` and `V4__message_notices.sql`. The Lab and the workstation both need the complete sql directory. A missing file, extra file or wrong hash stops the process.

- For a new environment use `--empty`. It requires an empty database, no reports and a new project. Flyway applies every version in the bundle in order.
- For an existing database leave out `--empty`. Let writes finish first, and keep the previous bundle and private settings. Original V1, V2 and V3 databases can migrate directly with the new bundle, and a V4 database can run it again. Before deploying, the tool checks the version, SQL type, file name, success state and checksum of each entry in installation order. It stops on unknown, failed, repeated or skipped versions and on a checksum mismatch. Repair is not allowed. Deployment takes a backup automatically and restores it in a temporary container without network to check that it is readable. After migrate, the database must match the bundle completely before the Server and Web app start.
- To take only a backup, use `scripts/backup.sh --config "$C"`. If it fails, stop new writes, keep the output and reconcile. An old bundle cannot be applied to a database newer than the bundle. To go back, first check verified.json. Restore database.dump from before the upgrade into another empty database with pg_restore, unpack reports.tar, and restore the original settings and keys. Check health and old reports with the matching bundle before authorizing the switch.

## Workspace and Corgi v2

1. Create a workspace in Whippet and put its UUID in WORKSPACE. The Lab and the workstation each use their own C, HOST, ENGINE and mount paths. Register a dedicated Manager through the [normal Manager entry](../../services/manager/README.md#build-and-start), then stop that instance. RESOURCE is `manager:<MANAGER_ID>`. If it was assigned to all workspaces, set `DEDICATED_MANAGER=yes` only after confirming that it can be limited to this one.
2. Leave CORGI_SOURCE_ID and CORGI_PARENT empty for local tests only. To use Corgi, create a source for the site as described in the [operations runbook](../../docs/en/guides/corgi-operations-runbook.md), then enter the source UUID and the same parent project ID or slug in these two fields. The Workspace API Key is only given to the Whippet site source. The Lab tools connect only to Whippet.
3. After assigning the roles, wait for Whippet to create the Subproject. Publish `workspace-setup` and `qa-author` in the subproject and check again. By default, provision runs a read-only REST Discovery and JWKS diagnosis through POST diagnose, then GET corgi-link. It stops if the subproject is missing, the source does not match, it is archived or an alias is missing. This Lab acceptance needs both aliases.
4. `--apply` first checks the existing mapping again, then assigns the Manager by revision. A repeated run checks again and skips the write if it is already assigned. Administrators handle site permissions, publishing and key rotation.
5. Follow [workspace acceptance](../../docs/guides/agent-gateway-integration.md#工作區驗收) (Chinese) to send a synthetic proposal and authoring task. Check sending, querying and cancelling over standard A2A 1.0, receipt/v1 verification and rejection of tampered data. provision, doctor and the Run reports below do not prove on their own that a receipt is valid.

## Workstation and maintenance

runner.env only needs MANAGER_TOKEN. To classify intent in the Manager, also provide WHIPPET_AUTHOR_INTENT_BASE_URL, WHIPPET_AUTHOR_INTENT_API_KEY and WHIPPET_AUTHOR_INTENT_MODEL together. JOURNAL is a persistent 0700 work directory, SOCKET points to the local Docker socket, and WORKER_DIGEST must match the manifest. First confirm that the dedicated Manager is registered, offline and assigned. Keep the same JOURNAL when restarting.

doctor only reads GET /api/admin/health. Exit code 0 is healthy, 1 is a warning, and 2 is blocked or unknown. smoke also needs a 0700 smoke-driver on the workstation, pinned by SMOKE_SHA256. It receives the JSON request of scripts/checks.py on stdin, runs E01 and E10 with a separate test identity, and returns the same nonce, workspace, source, origin, contentMatch, reclaimed, expected, actual, published, status and reports on stdout. Each report contains runId and readable, and a managed validation also has taskId. Published Runs use the local queue. The tool looks up the case, Run kind and published version of the validation and published reports of E01 and the failed validation report of E10. Forwarding only allows the fixed paths of the demo shop, verifies TLS, removes Cookies and accepts no dynamic destination. Publishing still needs authorization by a person. Keep smoke.jsonl private.

reset is a separate command: `scripts/reset.sh --config "$C" --environment "$PROJECT" --database "$DB" --confirm "ERASE-$DB"`. It deletes only the given database and keeps reports, backups and images. Stop the services and block writes first. DEDICATED=yes is required, and the PostgreSQL label whippet.dedicated must equal DB. Never use it on a shared instance.

## Isolated checks

`python3 -B test_tools.py -v` uses API stand-ins. Running `python3 -B isolated.py "$B"` on a dedicated Docker also needs OpenSSL, nginx:alpine and postgres:16.16-bookworm. With a random network and temporary data, it goes through an empty database, the read-only Server CA mount, an update, admin Token rotation and rollback, and rejection of a wrong baseline and wrong database.
