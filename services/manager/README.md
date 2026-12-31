# Whippet Manager

English | [繁體中文](README.zh-TW.md)

The Manager connects to the Server and uses Docker Workers to run Playwright tests and managed authoring. See the [Whippet contract](../../docs/en/contracts/whippet-v1.md) for the dispatch and result formats.

## Settings

| Environment variable | Purpose |
| --- | --- |
| `SERVER_URL` | Required. HTTP(S) base URL of the Server. It may include a reverse proxy path prefix, for example `http://localhost:8080`. Do not add `/api`. HTTPS uses WSS automatically. |
| `MANAGER_TOKEN` | Required. The same deployment token as the Server, used for WS and raw artifact POST. |
| `MANAGER_ID` | Required. A stable, unique node ID. Keep the same value when restarting. |
| `WORKER_IMAGE` | Required, for example `whippet-worker:local`. The contract alias `WHIPPET_WORKER_IMAGE` is also accepted. If both are set, they must match. |
| `WORK_DIR` | Default `./work`. Holds the journal and task directories. It must be persistent, and the Docker daemon must reach it at the same absolute path. |
| `MAX_WORKERS` | An integer from `1` to `64`, default `1`. Other values are rejected at startup. The hello capacity and the local limit use the same value, matching the Server gateway. The integration example uses `2`. |
| `DOCKER_HOST` and others | Read by the Docker CLI. Use only the local Docker daemon, never a remote host. |

`runId`, `attemptId` and `messageId` must be UUIDs. A script is at most 2 MiB, and `timeoutMs` is 1..3600000. A report file is at most 64 MiB. Each PNG is at most 10 MiB, with up to 32 files and 64 MiB in total per run. The Server must allow these sizes. The Manager does not pass deployment tokens to Workers or mount the Docker socket into them.

## Build and start

When deploying Skill synchronization, let author tasks finish first, update the Worker image and Manager on every runner, then update the Server. The Manager starts containers from the local image named in `WORKER_IMAGE`. After that, the Server pins and sends changed Skill content with each new Run. Changes to the tool registry or code still need compatible images and services deployed together.

For the Compose build and startup on the same host, see the [project README](../../deploy/README.md#local-startup). To build by hand, run from the repo root. Both images use the repo root as their build context.

```sh
docker build -t whippet-worker:local -f runtimes/worker/Dockerfile .
docker build -t whippet-manager:local -f services/manager/Dockerfile .
```

The Manager needs the Docker CLI, access to the daemon and a trusted Server CA. Example for running natively (Go 1.27.5 or later):

```sh
cd services/manager
SERVER_URL=http://localhost:8080 \
MANAGER_TOKEN=replace-with-deployment-token \
MANAGER_ID=local-runner-1 \
WORKER_IMAGE=whippet-worker:local \
WORK_DIR="$PWD/work" \
MAX_WORKERS=1 \
go run ./cmd/manager
```

In a container, mount the work directory at **the same absolute path** in the Manager and on the host. The Docker daemon resolves bind sources with host paths, so with a named volume or a different path in the container the Worker cannot read `input.json`.

```sh
mkdir -p "$PWD/.whippet-work"
docker run --rm --name whippet-manager \
  --mount type=bind,source=/var/run/docker.sock,target=/var/run/docker.sock \
  --mount "type=bind,source=$PWD/.whippet-work,target=$PWD/.whippet-work" \
  -e SERVER_URL=http://host.docker.internal:8080 \
  -e MANAGER_TOKEN=replace-with-deployment-token \
  -e MANAGER_ID=local-runner-1 \
  -e WORKER_IMAGE=whippet-worker:local \
  -e "WORK_DIR=$PWD/.whippet-work" \
  -e MAX_WORKERS=1 \
  whippet-manager:local
```

On Linux, add `--add-host host.docker.internal:host-gateway` if you need `host.docker.internal`, or set an address that reaches the Server in Compose. On a Mac, Docker Desktop or OrbStack must be allowed to share the work directory. Adjust the socket source to your Docker environment. The Worker image must already exist. The Manager uses `docker create --pull=never` and never downloads it.

## Task lifecycle

1. Connect to `/api/manager/connect` with `Authorization: Bearer ...`. Every connection uses the same `MANAGER_ID` and sends `hello {capacity:MAX_WORKERS}` and the first heartbeat before any Worker events or repeated results. `heartbeat.active` and `heartbeat.sessions` list the Run attempts and browser leases that still use shared capacity. While connected, it sends a heartbeat every 10 seconds and the Server returns `heartbeat_ack {}`. After 35 seconds without a message from the Server it reconnects, and running Workers continue.
2. On a dispatch, it saves the journal before sending ACK. For the same attempt it only sends ACK or repeats the existing result, and never starts the Worker again. Without free capacity, it does not ACK a new attempt.
3. It writes `WORK_DIR/runs/<attemptId>/input.json`, creates a container with run, attempt and manager labels, and mounts the task directory at `/work`.
4. Each container is limited to 1 CPU, 1 GiB of memory, 256 PIDs and 256 MiB shm, with one Playwright worker inside. stdout and stderr become WS `event` messages.
5. After the Worker ends, it checks the Docker exit and OOM state, tries `docker stop` with 5 seconds for SIGTERM, then force-removes the container. It reads the output only after confirming removal. The Manager watchdog is `timeoutMs + 30 seconds`. On timeout it kills the attach process and still removes the actual container. OOM, unexpected exits and failed stops or removals can never count as success.
6. For a normal run or validation it first uploads `data/<40 lowercase hex>.png`, then `report.html` and `results.json`. It saves the final state and sends the result only after every upload returns HTTP 2xx. It checks file names, counts, sizes, regular files, and PNG headers and SHA-1, and rejects symlinks and traversal. If collecting images fails, it holds back the HTML to avoid broken images. A missing report, invalid manifest or non-zero exit code is never reported as succeeded. An infrastructure failure can return failed without a report.
7. It frees local capacity, and removes the item from the next heartbeat, only after confirming that the container is gone and saving `reclaimed=true`. A Run sends its result only after the available files are uploaded. After sending a final Run state or confirming release of a browser lease, the Manager sends an extra heartbeat and may merge reports that are close together. The Server reconciles the final state and heartbeat to free scheduling capacity. Finally, it deletes the task's temporary directory and keeps a small journal for repeated dispatches and for sending the final state again after reconnecting.

Failed uploads are retried every 3 seconds from the original files without running the test again. A removed container no longer uses local capacity, but Server scheduling capacity still waits for the final state. After a WS disconnect it backs off for 1 to 15 seconds with jitter, and running Workers stay under the local timeout. The Server must accept repeated uploads of the same attempt and file name, and must deduplicate final states by attempt. There is no result receipt ACK yet, so the Manager sends completed results again on every reconnect with the same terminal `messageId`.

A `cancel` envelope has the matching `runId` and `attemptId` and the payload `{}`. The Manager first saves `cancelRequested=true`, stops only the execution context of that attempt, and continues cleanup and upload in a separate lifecycle. If removal fails, it keeps the capacity and retries every 3 seconds. A cancellation that arrives during collection is also merged into the final cancelled state and cannot be replaced by an old success. A completed attempt keeps its final state and repeats it. If cancel arrives before a lost dispatch, it records the cancellation and removes any container with that name, and does not run the late dispatch.

After a restart, the Manager first handles unfinished journals and stops old containers whose removal was not confirmed. If a collecting result was saved, it uploads the remaining files. Without a saved final state it reports `failed` and states the interruption, or cancelled if a cancellation was saved. It never guesses success or runs the test again. The contract result has no `interrupted` yet. It refuses to start if a journal is damaged or another process uses the same WORK_DIR. Journals in the early format can be read directly. If they do not record reclaimed, removal is confirmed again to be safe.

### Resource reports and managed agents

Use HTTPS in `SERVER_URL` and point `WORKER_IMAGE` to a locally built Worker with capability labels. At startup, the Manager checks these labels, pins containers to the content ID of that image, and announces the engines and main Skills in WSS `hello.admin`. Restart the Manager after changing the Worker image, so that the Server can reconcile the new `workerRevision`. HTTP, an old Worker or a Server that returns an empty `heartbeat_ack` uses the existing v13 flow.

Runs, browser leases and configuration probes share `MAX_WORKERS`. `heartbeat.admin` reports the free capacity and each `operationId` not yet released. The Server decides whether pausing, assignment and draining allow new work, and current work finishes or is cancelled under its original Run or lease. A probe result may first return `reclaimed:false`, and returns `true` only after Docker confirms removal and the journal is written. After a restart, the Manager releases and repeats with the original `operationId`, using the saved state.

Managed authors and probes get the nonce for resolving credentials from the current WSS generation. The Manager resolves the pinned Agent and Key version over HTTPS, then passes the Key through the stdin of that container. The model settings of the deployment still apply to older author tasks. See the [platform contract](../../docs/en/contracts/whippet-v1.md) for the fields.

## author tasks

`kind:"author"` allows an empty draft and adds `author:{conversationId,baseRevision,messages,validation?}`. messages holds at most the latest 12, with 32000 characters in total, and the timeout is at most 180000 ms. The optional validation is a `{runId,status,error?}` snapshot with an error of at most 4000 characters, and the task can also run without it. The journal saves the kind, and input saves the snapshots of draft, conversation and validation summary. Neither gets any AI environment setting or key. author uses the same ACK, capacity, cancel, release, reconnect and upload retry rules.

Authoring uses the source assigned to the workspace role. Intent classification in the Manager uses its own `WHIPPET_AUTHOR_INTENT_BASE_URL` (HTTPS), `WHIPPET_AUTHOR_INTENT_MODEL` and `WHIPPET_AUTHOR_INTENT_API_KEY`, only for classification requests inside the Manager process. A normal Run needs no model credentials. [Corgi operations runbook](../../docs/en/guides/corgi-operations-runbook.md)

author uses the same Worker image with the command `node dist/author/main.js`. A normal run keeps `dist/runner.js`. A successful author uploads only `author.json` (at most 2 MiB) and needs no Playwright HTML or JSON. The Server checks the files by kind, applies the candidate and saves the messages. For `requestValidation`, the Server queues a separate normal validation after the author is released. The author process does not run the generated spec and does not publish anything.

Raw stderr, model and tool content of the author does not become events. The Manager only accepts progress from a fixed allowlist: `author:model:<1..8>:<started|succeeded|failed>` and `author:tool:<1..12>:<fixed tool name>:<succeeded|failed>`. It contains no parameters, DOM or key. Progress uses the existing best-effort log event, while final states and deduplication still depend on the journal.

## Checks and limits

```sh
go test ./...
go build ./cmd/manager
```

The tests use a fake container driver and an in-memory HTTP transport to verify deduplication, holding capacity until release, upload order and rejection of false success. These fixtures do not show that real Docker or Playwright works.

It uses the existing hello, heartbeat, repeated final states and journal for reconciliation, without a separate reconcile envelope. There is no journal expiry or public multi-tenant sandbox yet. A normal test spec runs Node.js in a container without an AI key, and author only offers fixed tools.

## Separate media bridge

The control WS accepts `live.start` and `live.stop` envelopes with the payload `{viewerId,iceServers?}`, only for a run and attempt that is currently running. A repeated start from the same viewer is deduplicated. A new viewer takes over after the old session stops, and a stop from the old viewer does not cancel the later session. Media is not written to the journal and does not dispatch or repeat tasks.

The Manager opens a separate WS at `/api/manager/runs/:runId/live?attemptId=...&viewerId=...`. The Bearer token is only in the HTTP header of the Manager. Offers, answers, mode, state and binary JPEG use this channel instead of the control WS. It sends a ping every 10 seconds and the Server returns a pong, with a read deadline of 35 seconds and a write deadline of 3 seconds. A media interruption does not repeat the run. The lease is cleared so the viewer can reconnect. Raw errors, SDP and ICE credentials are not printed.

`/work/live` in each task is an internal file interface. control.json is written with an atomic rename, renewed every 5 seconds and valid for 30 seconds. The Worker state and latest frame are read every 100 ms. Reads use os.Root and check for regular files and size: at most 192 KiB for state, 128 KiB for SDP and 1 MiB for JPEG. Only the current viewer and mode are accepted, and outdated states are not forwarded. Only the latest JPEG is kept, so a slow connection does not build up a queue. A WS disconnect, live.stop or the end of the Worker revokes the lease. The picture state does not change the Run result or the release rules.

The Worker and helper do not receive the Manager token, and no public Worker port is opened. The Server passes the TURN settings from `WHIPPET_LIVE_ICE_SERVERS`, so the Manager needs no extra credentials. See the [Worker README](../../runtimes/worker/README.md) and [platform contract](../../docs/en/contracts/whippet-v1.md) for the whole flow.

## Workspace snapshot

The Worker runs with the `workspaceContext` and the required `scriptOrigin` of the dispatch.

## Optional failure evidence

A normal run or validation also accepts `data/<40 lowercase SHA1>.zip/.md`. author does not. Each ZIP is at most 64 MiB and each MD at most 1 MiB, with up to 32 files and 128 MiB for both together. The PNG quota is separate. os.Root, regular file, hash, basic ZIP signature (only PK0304 and PK0506) and MD UTF-8 are all checked. Collection and recovery leave out invalid or oversized items and record a fixed reason without changing the assertion result. ZIP files are not unpacked, and the host and other tasks are not scanned.

ZIP uses application/zip and MD text/markdown; charset=utf-8. They are uploaded together with PNG before report.html, results.json and result. The journal keeps the allowed items for retries. Only an explicit HTTP 413 for a ZIP or MD removes that item and saves a fixed skip warning. Required reports, PNG, network errors, 5xx, 401 and 409 get no such exception.

## Pinned author Skills

author adds a fixed skillId (test-author or acceptance-summary), the string skillVersion=1, allowedTools, editingSessionId, contextRevision, and nullable sourceVersion and conversationSummary. summary also has validationEvidence. The full script and Workspace settings stay at the top level. The Manager checks the fixed fields, tool subset, revision, SHA256 and evidence shape, and passes them unchanged to the Worker input. The empty message array of summary stays `[]`, and edit still needs a user message. An unknown mode or context, or an incomplete pin, is rejected.

The bounded, fixed and non-secret Author input is also saved in the journal. Recovery uses it to choose the author.json schema. It does not repeat the attempt or trust the type an artifact claims, and no AI key or sign-in data is added. edit accepts message, optional script, requestValidation and optional conversationSummary. summary accepts only message, description, backgroundSummary and optional name. Both keep the 2 MiB limit of author.json and the existing entry, capacity, cancel and release rules. summary needs no Playwright report. The Server still decides publishing from the saved input, session, revision and validation evidence. The Manager does not schedule summaries or validation itself.

## Blank prewarming and input handover

By default, each item starts cold. For isolated acceptance, use the same Manager and Worker version, measure a baseline with `WHIPPET_AUTHOR_START=cold`, then prewarm one blank Author with `blank`. This only works with a Worker that declares `org.whippet.worker.blank=1` and has a pinned image ID. The blank container uses standby resources and does not add capacity. Only a Gateway Author can take it, and an empty pool falls back to a cold start. Once taken, it must not be sent again even if startup fails. The pool is filled only after the container of each item is destroyed and its directory cleared. To roll back, let work finish, confirm release, then remove the switch. A permanent process shared between models is only a design comparison. Its isolation is not verified and it must not be used.

- According to [P07](../../docs/requirements/ai-performance/acceptance.md) (Chinese), use at least 100 synthetic tasks in each group. Match Manager logs by attemptId. elapsed_ms of `author ready` runs from taking the attempt until the input is verified and the Gateway and tools are initialized, listed separately for cold, blank and fallback. The P95 limit for a warm start is 1500 ms. Record missing values as unknown and timeouts as over the limit.
- node_rss_kib in `author peak` is the peak of the Node process. Also sample the RSS of the whole container process tree from the Docker host, including standby, browser and cancellation. elapsed_ms of `author reclaimed` runs from the start of cleanup until Docker has removed the container. Measure cancellation separately, from sending it to the release event.
- Rotate accounts, projects and tasks, and place synthetic markers in conversations, tools, files and credentials. After normal completion, cancellation and restart, check that later items cannot see them. If anything remains, turn off prewarming.
- WP08 creates the classification and input budget for each item inside `runAuthor`. Before an item is taken, do not read tasks or create sessions, and avoid task caches in module globals. The Author entry consumes the enabling byte. The Gateway, AttemptIO and Harness contracts stay the same.
