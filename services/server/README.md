# Whippet Server

English | [繁體中文](README.zh-TW.md)

The Server provides the HTTP API, PostgreSQL work queue, Manager WebSocket, conversations, report files and live view. See the [Whippet contract](../../docs/en/contracts/whippet-v1.md) for the message formats.

## Diagnose and switch direct models

- With `checks: ["model"]`, the admin API has Rudy send one `GET /models` request to the approved base URL and checks that the model ID is visible. Without a list it does not fall back to inference. Redirects are blocked and reported as `endpoint_not_approved`. Check the final URL, path and approved scope.
- `checks: ["tool"]` still runs one limited tool inference. Leaving out checks runs both and may cost money.
- Before switching normal inference, set the alias for each purpose in an isolated LLM Gateway. With a synthetic upstream, check the output limits of 128, 256, 1024 (low), 8192 and 16384 and the reasoning effort that are actually forwarded. Verify that a missing limit still uses the alias setting, that a higher request does not raise the limit, and that the reserve of the Worker fitContext matches. A truncated tool call must not run.
- `model.Turn.Input` in Rudy v0.2.0 comes after the model reply and tool results of the same turn, and can be used alone to keep consecutive user messages. Until the LLM Gateway passes verification, keep the existing inference code and limits. Whippet still controls the number of model turns and tool calls, the total time and the intent response format.

## Run

You need Go 1.27.5 or later, a reachable PostgreSQL with all Flyway migrations applied, and a report directory that the Server can write. Dependencies are pinned in `go.mod` and `go.sum`. [Local Compose steps](../../deploy/README.md#local-startup)

For separate development, run in `services/server/`:

```sh
export DATABASE_URL='postgres://whippet:whippet@localhost:5432/whippet?sslmode=disable'
export MANAGER_TOKEN='replace-with-a-deployment-token'
export ARTIFACT_DIR='./data/artifacts'
export PORT='8080'

go mod download all
go run -mod=readonly ./cmd/server
```

During deployment, Flyway applies the version files in db/migration in order. V1 creates the baseline, V2 adds the external MCP tables, V3 adds external intake, approvals and execution receipts, and V4 adds the codes of platform sentences in conversation messages. At startup and in health checks, the Server compares flyway_schema_history with its embedded files version by version. It refuses missing, out-of-order or failed versions and checksum mismatches.

| Environment variable | Default and purpose |
| --- | --- |
| `DATABASE_URL` | Required. PostgreSQL connection URL |
| `MANAGER_TOKEN` | Required. Bearer token shared by the Manager WS and file uploads |
| `ARTIFACT_DIR` | `./data/artifacts`. Must be persistent, and only the Server OS user may write to it |
| `PORT` | `8080`. HTTP or TLS uses this single listener |
| `WHIPPET_BIND_HOST` | Optional. IP the listener binds to. Without it, all interfaces are accepted |
| `TLS_CERT_FILE`, `TLS_KEY_FILE` | Optional, and only as a pair. The deployment provides a PEM certificate chain and private key. If one is missing or cannot be loaded, startup fails. It does not fall back to HTTP |
| `WHIPPET_SECRET_MASTER_KEY` | Optional. The deployment provides a base64-encoded 32-byte AES-256 key. If it is missing or malformed, regular data APIs still work, but secretsAvailable=false and saving or revoking secrets returns 503 secrets_unavailable. Secrets are never stored in plain text instead |
| `WHIPPET_SECRET_MASTER_KEY_FILE` | Optional. Reads a dedicated key file in the same format as `WHIPPET_SECRET_MASTER_KEY`. Use a regular file with mode 0400 or 0600 and at most 1024 bytes. A Base64 line break is allowed. If both variables are set, or the file is invalid or unreadable, the Server logs an error and turns off the role credential vault. Regular data APIs still work. |
| `WHIPPET_LIVE_ICE_SERVERS` | `[]`. JSON array of RTCIceServer for dedicated STUN and TURN servers. Do not use Manager or AI credentials |

A deployment can set the default file path with `go build -ldflags '-X main.defaultSecretMasterKeyFile=/run/secrets/whippet-vault' ./cmd/server`. It is empty in released builds. A key or path given at startup comes first. Keep the same key for the vault, so that existing role credentials can be read after a restart.

`POST /api/dev-login` accepts `userId` and sets a session cookie after a successful sign-in. The local seed data has four fixed development identities. If `WHIPPET_ADMIN_TOKEN` is set, sign-in needs `X-Whippet-Admin-Token`. The SPA connects through a reverse proxy at `/api` on the same origin.

## Docker

Run from the repo root, which is also the build context.

```sh
docker build -f services/server/Dockerfile -t whippet-server:local .
```

The Dockerfile downloads pinned dependencies in the build stage and produces a static binary with `-mod=readonly`. The runtime is distroless nonroot. The image contains the tool registry used by the author Harness. Mount `/data` for report files and store PostgreSQL separately. With a bind mount, UID/GID `65532:65532` must be able to write `/data/artifacts`. The local Compose file is [compose.server.yml](../../deploy/compose.server.yml), and by default the Server is at `127.0.0.1:18081` on the host.

`GET /healthz` checks that the process is alive, and `GET /readyz` checks the DB. In the image, `/app/whippet-server healthcheck` queries the local `/readyz` with a 3-second limit, for the Compose healthcheck of the distroless image. Without either TLS path it uses HTTP. With both it uses native HTTPS/WSS (TLS 1.2 or later) on the same PORT and opens no plain-text health port. healthcheck then switches to HTTPS, trusts the configured public chain and verifies the SAN and hostname. Verification is never turned off. The certificate needs a DNS or IP SAN, and the nonroot process must be able to read the files. HTTPS from the entry proxy to the Server must also verify the right CA and name. The proxy must support WS upgrade and connections longer than 60 seconds.

### Compose HTTPS

Set these variables in `deploy/.env` with absolute paths on the host.

| Variable | File purpose |
| --- | --- |
| `WHIPPET_SERVER_TLS_DIR` | Directory only for the Server, with `server.crt` (server certificate and intermediate chain) and `server.key`, readable by UID `65532` in the container |
| `WHIPPET_SERVER_CA_PATH` | Public CA PEM file that verifies the Server certificate. The Web container only mounts this file, read-only |

`server.crt` must include a `DNS:server` SAN. For upstream connections to `/api/` and `/mcp`, the Web container uses `server` as SNI and verifies the name and chain. If the Manager connects through another name or IP, the certificate must cover that address too.

From the repo root, use the override file and build a Web image with the upstream verification settings.

```sh
docker compose --env-file deploy/.env -f deploy/compose.server.yml -f deploy/compose.server.tls.yml up -d --build --wait
```

The browser can still open the Web app at `http://localhost:18080`. If CA or name verification fails, it returns `502`, and the reason is in the `web` container log.

## Seed data and HTTP

The [route index](../../docs/en/contracts/http-routes.md) lists every route and its access conditions. This section describes the main ones.

`compose.server.local.yml` with `--profile local` loads the example data below.

| Resource | ID |
| --- | --- |
| Default Workspace | `00000000-0000-4000-8000-000000000001` |
| Passing Test | `10000000-0000-4000-8000-000000000001` |
| Test with an intended failed assertion | `10000000-0000-4000-8000-000000000002` |
| Their published versions | `20000000-0000-4000-8000-000000000001` / `20000000-0000-4000-8000-000000000002` |

Both complete TypeScript specs use `page.setContent` and need no external network. Each Run saves a snapshot of the published version, the script and the 60000ms timeout when it is created. The failing Test asserts a different heading, and a real Worker should return `failed`.

| Method | Path | Response |
| --- | --- | --- |
| POST | `/api/dev-login` | `{user:{id,role}}` and a session cookie |
| GET | `/api/workspaces` | `{items:[Workspace]}` |
| GET | `/api/workspaces/:id` | Workspace settings and revision |
| PATCH | `/api/workspaces/:id` | 405 proposal_required, Allow: GET |
| GET | `/api/workspaces/:id/tests` | `{items:[Test]}` |
| GET | `/api/tests/:id` | Test |
| POST | `/api/tests/:id/runs` | 202 Run. Checks the required capabilities and scope by scriptOrigin |
| GET | `/api/tests/:id/runs` | `{items:[Run]}`, newest first |
| GET | `/api/runs/:id` | Run |
| POST | `/api/runs/:id/cancel` | Run. queued changes to cancelled immediately, dispatched ones to cancelling |
| GET | `/api/runs/:id/artifacts` | `{items:[{name,size,contentType,url}]}`, the saved files of the current attempt |
| GET | `/api/runs/:id/artifacts/:name` | A saved file |

Errors use `{error:{code,message}}`. An invalid UUID returns 400, a missing resource 404, and a state or attempt conflict 409. After a Run has saved `report.html`, it provides `reportUrl`. An AI script without a valid confirmed scope returns 409 `scope_confirmation_required`.

```sh
origin=http://localhost:18080
cookies=$(mktemp)
curl -fsS -c "$cookies" -H "Origin: $origin" -H 'Content-Type: application/json' \
  -d '{"userId":"dev-qa"}' "$origin/api/dev-login"
curl -fsS -b "$cookies" "$origin/api/workspaces/00000000-0000-4000-8000-000000000001/tests"
curl -fsS -b "$cookies" -H "Origin: $origin" -H 'Content-Type: application/json' \
  -d '{}' "$origin/api/tests/10000000-0000-4000-8000-000000000001/runs"
rm -f "$cookies"
```

## Script origin, capabilities and sign-in

Full Playwright and Node are kept, including evaluate, functions and loops. There is no AST subset or network proxy for every channel. The site rules for AI prevent mistakes in browser tools and workflows. They do not claim to block all outbound traffic from arbitrary Node code.

Drafts, Versions, Runs and the top level of a dispatch have a fixed `scriptOrigin:"ai"|"manual"`. The Server decides it from the trusted way the script was written. It is manual only when a person's PUT actually changes the script bytes, and ai only when an AI result was actually applied. A no-op or a UI mode switch adds no revision and does not change the origin. Start copies the origin of the published version, and syncing settings or role references keeps it. validation, summary, publishing and published Runs inherit the snapshot and check it. A Workspace interview has the origin ai. The Web app and author.json cannot claim manual themselves.

Validation and published Runs of manual scripts do not need confirmed targets. AI tools stay within the confirmed scope even when they fix a manual script. ai uses the rules of the confirmed Workspace that prevent mistakes. If the scope required by an ai snapshot was withdrawn, it is clearly rejected and never widened silently. After an AI result is applied, request_validation is checked again with the origin and context of the new Draft and cannot reuse the earlier manual exemption. If it does not qualify, the draft and a clear message are saved and no invalid validation is queued.

Workspaces have `capabilities:{aiExploration,aiExecution,manualExecution,credentialLogin}`, each as `{available:boolean,reason:string|null}`. manualExecution is not turned off by a missing site or key. aiExploration needs a confirmed scope, final or of the current candidate, and aiExecution needs the final confirmed scope. Otherwise reason=scope_confirmation_required. credentialLogin separately checks TLS, the key, the confirmed login origin and the role, and returns protected_transport_required, secrets_unavailable, scope_confirmation_required or credentials_required. Capabilities do not guarantee that the model or Manager is healthy right now. FIFO still applies.

After confirm-scope, a new Workspace author pins the confirmed candidate and roles in the workspaceContext of that task. The Server keeps scope_proposal_id and authorization_revision internally and sends no extra policy object. A new message means the proposal can no longer be applied. That is separate from whether the confirmation of the same scopeHash is still valid. Roles that are still confirmed do not disappear on stale or context_changed. Cancelling or changing the scope withdraws AI work, while normal manual tasks are not cancelled when sites are reduced. A Workspace author can be watched through the existing LiveHub only if it has browser tools. Interviews and summaries cannot be watched.

The Manager resolves credentials once per use at `POST /api/manager/runs/:runId/attempts/:attemptId/credentials/resolve`. It only accepts the Manager bearer over **actual TLS on the Server**, and rejects even loopback HTTP. It does not trust forwarded headers or give out a long lease. The body is only `{roleId,secretRef,secretVersion}`, and 200 returns the bare `{workspaceId,runId,attemptId,roleId,secretRef,secretVersion,loginOrigin,username,password}` with Cache-Control:no-store and values of 1..4096 UTF-8 bytes. The Server checks the ready control session, the assigned active attempt and owner, the fixed roleRefs, a current version in the same Workspace that is not revoked, and the confirmed login origin. A role that is not allowed or in another scope returns 404, an old or revoked attempt 409 credential_unavailable, and a missing key 503.

resolve is only for the trusted sign-in helper of the Manager and is not a general way to read credentials back. The Manager must verify the CA and SAN and all IDs and origins, and must reject redirects. Values do not go into the dispatch, input, journal, model, env, argv or log. The Runtime implements the actual stdio and loginAs IPC, and the Server does not build a broker platform. The site exemption for manual scripts does not allow platform credentials to be entered on arbitrary sites. resolved_role_ids on the Server only stores the IDs of at most 10 delivered roles. Updating or revoking a role pins a new ref in the active Draft, creates a new revision, clears the validation and summary, and keeps the origin. Tasks that used the role are cancelled and released, and manual tasks that did not use it stay. Old tasks and Versions never get a new password automatically. If a used role is no longer valid, the old evidence cannot be published. Delivered values cannot be taken back instantly. The Manager and helper clean up and detect disconnects, and the slot is freed only after release.

Migration 010 protects the immutable snapshots of the origin and confirmation. Terminal work of A does not come back. The existing publishing conditions stay (hash, revision, session, context, timeout, passed validation, real HTML and results, a successful summary, and confirmation by a person), with added checks of the origin and the roles actually used. The browser can still be observed and watched after sign-in. The Runtime must mask sensitive input and known values and state which files cannot be saved safely. A fake report or false success must not be used to pass.

## Workspace interview, proposals and snapshots

GET of the list, details and Conversation only reads. A new Workspace is draft and unconfirmed with revision=1, and has its own settings Conversation. sites, defaultTestUrl and timeoutMs at the top level stay as read-only copies, and only settings is canonical. The old PATCH always returns 405 proposal_required, without an exception for the name or timeout.

| Method | Path | Request and response |
| --- | --- | --- |
| POST | `/api/workspaces` | `{name?}` → 201 bare Workspace |
| GET | `/api/workspaces` | `{items:Workspace[]}` |
| GET | `/api/workspaces/:id` | Bare Workspace: lifecycle/revision/authorizationRevision/scopeStatus/settings/conversationId/activeRunId/currentProposal/roles/secretsAvailable, with the copied settings |
| GET | `/api/workspaces/:id/conversation` | Bare Conversation: id/workspaceId/ownerType/contextRevision/conversationSummary/messages/activeRunId |
| POST | `/api/workspaces/:id/messages` | `{content,revision,contextRevision}` → 202 `{run,conversationId}`. At most one active settings task per Workspace |
| GET | `/api/workspaces/:id/proposals/:proposalId` | Bare Proposal. 404 for another Workspace |
| POST | `/api/workspaces/:id/proposals/:proposalId/confirm-scope` | `{baseRevision,confirmed:true}` → bare Proposal. Confirming does not mean it was explored |
| POST | `/api/workspaces/:id/proposals/:proposalId/confirm` | Same → `{workspace,proposal}`. Applies the settings and permissions in one transaction and invalidates validation and summaries of old drafts |
| POST | `/api/workspaces/:id/proposals/:proposalId/cancel` | Same → bare Proposal. Keeps the current settings and history |
| PUT | `/api/workspaces/:id/roles/:roleId/credentials` | `{expectedSecretVersion,username,password}` → bare role reference |
| DELETE | Same | `{expectedSecretVersion,confirmed:true}` → bare role reference. The version is kept after revoking |

Settings only accept name/purpose/backgroundSummary/targets/dependencies/excludedOrigins/exclusions/loginRoles/defaultTestUrl/timeoutMs. Unknown fields, any env, headers, key or cookie, conflicting origins and input over the limit are rejected, never cut or merged. targets and dependencies have at most 20 each, roles 10 and excludedOrigins 40. The name is 1..200 UTF-8 bytes after trimming, and descriptions are at most 8192 bytes. An origin is normalized to its full HTTP(S) scheme, ASCII host and port. userinfo, wildcards, queries, fragments and paths other than the root are not allowed. The allowed and excluded sets must not overlap or contain duplicates. A dependency purpose is only login, api or cdn. defaultTestUrl may be empty. Otherwise its origin must belong to a target. A URL is at most 2048 Unicode characters, and timeout is 1..3600000. The final confirm needs at least one target and a non-empty purpose and backgroundSummary. An interview may keep an incomplete proposal, but confirm-scope also rejects one without a target.

The Server binds a proposal to the Workspace, baseRevision, contextRevision, Run and attempt, with the state pending/applied/cancelled/stale/superseded. The model cannot apply settings itself or create a secretRef or confirmation flag. A new user message expires the previous pending proposal, and an old revision or context or a late result cannot replace newer content. Repeating confirm on an applied proposal or cancel on a cancelled one is idempotent. A settings change that is a no-op adds no revision and does not invalidate drafts. If roleId is null, the Server assigns one. Otherwise it must belong to the same Workspace.

The secrets API only returns `{roleId,secretRef,secretVersion,configured}` and never reads credentials back. expectedSecretVersion is a required non-negative integer, and null or a missing value is rejected. Send 0 for the first version, which is null, and the existing version otherwise, even if configured=false. It is checked in the transaction, and an outdated one returns 409. Revoking keeps the version, and later saves increase it. The ciphertext uses AES-256-GCM with a separate random nonce and AAD of Workspace, role, ref and version. Secrets do not go into regular messages, Runs, dispatches or the journal. The transport must be actual TLS on the Server, or both Host and RemoteAddr must be loopback. Headers such as X-Forwarded-Proto are not trusted, so localhost→Nginx→bridge over HTTP is still rejected with protected_transport_required.

Run.workspaceId is required. For a Workspace interview, testId and editingSessionId are null and authorMode=workspace, and no fake Test is created. The flat dispatch fields follow the contract: workspaceId/testId/workspaceContext, script="", author.skillId=workspace-author, skillVersion="1", allowedTools=[] and sourceVersion=null. context is fixed as `{schemaVersion:"1",workspaceId,settingsRevision,config,roleRefs}` and saved as an immutable snapshot together with M5 workspaceSettings. Applying settings creates a new revision of the active Draft, keeps the script and clears validation and summary. Versions and existing Runs do not change. The DB derives the real owning Workspace of every Test, Run, file and live view, so old URLs need no new query. If workspaceId is given it must match, and another scope returns 404. The development Superadmin identity stays as it is. Full RBAC is not provided.

### Isolated PostgreSQL check

`TestWorkspaceAuthorPublicationAndCredentialLifecycle` only uses an explicit TEST_DATABASE_URL and is skipped without it. In that isolated DB, it creates and removes separate databases from the Flyway template. It never falls back to DATABASE_URL or a shared DB. Run in `services/server/`:

```sh
env GOPROXY=off GOSUMDB=off TEST_DATABASE_URL='<isolated PostgreSQL URL>' \
  go test -mod=readonly -tags=integration ./internal/server/assembly \
  -run '^TestWorkspaceAuthorPublicationAndCredentialLifecycle$' -count=1 -v
```

## Manager connection

Connect to `ws://<server>:8080/api/manager/connect` with the header `Authorization: Bearer <MANAGER_TOKEN>`. Every message uses a camelCase envelope. Send the first one within 10 seconds:

```json
{"protocolVersion":1,"messageId":"<uuid>","type":"hello","managerId":"runner-1","payload":{"capacity":1}}
```

Send a heartbeat every 10 to 20 seconds, at most 60 seconds apart. `active` must be an array. Send `[]` when idle:

```json
{"protocolVersion":1,"messageId":"<uuid>","type":"heartbeat","managerId":"runner-1","payload":{"active":[{"runId":"<run-uuid>","attemptId":"<attempt-uuid>"}]}}
```

1. The Server claims tasks FIFO by PostgreSQL `queue_seq`, commits a unique attempt, then sends the dispatch. The positive integer `capacity` of the single Manager is the global limit. Validation and published Runs share the queue.
2. The dispatch payload is `{kind:"run",script:"<full spec>",timeoutMs:60000}`. The Manager first saves its journal, starts the Worker and returns `ack`. A dispatch without ACK is repeated at most every 5 seconds with the same runId and attemptId. The Manager must deduplicate by attempt.
3. The `event` payload is `{eventId,kind:"started"|"log",message?}`. Each eventId is saved once. The started event sets running, and an upload sets collecting.
4. After uploading the files, the Manager sends `result` with the payload `{status:"succeeded"|"failed"|"timed_out"|"cancelled",error?}`. `succeeded` needs both saved files. A failure, timeout or cancellation may lack files, so that the actual error is shown.
5. A final result can be repeated. Conflicting final states and old attempts are rejected. result only updates the Run. The Server frees the capacity only when the final attempt is gone from a later heartbeat.active. The Manager must remove an item from active only after the container is actually released.

The Manager ID is saved in the DB on the first hello, and only the same ID is accepted afterwards. A new connection with that ID replaces the old one. Every new connection waits for heartbeat reconciliation, then gets `heartbeat_ack` with the payload `{}` and no runId or attemptId before new work is sent. ACK and dispatch or cancel share one serial writer. If writing an ACK fails, the connection is closed and dispatch pauses. The active list can make up for a lost dispatch ACK, and an unknown active attempt closes the connection. After a restart, the Server restores queued Runs but does not queue existing attempts again. A task that was ACKed or running without a result keeps its capacity until the Manager journal delivers it. The Server never assumes that it stopped.

To cancel, the Server sends the same envelope with `type:"cancel"`, the existing runId and attemptId and `payload:{}`, at most once every 5 seconds. The Manager must deduplicate, stop and release the container, then report the result and heartbeat. Cancelling a queued Run sends no dispatch. If cancellation and completion happen together, the actual final result of the Manager is accepted, so `cancelling` may still become `succeeded`.

If the cancelled attempt was not ACKed yet, the Server first repeats the dispatch of the same attempt for a task that may still be sent, then sends cancel, so that the Manager knows the attempt and can report a result. It creates no new attempt. For a task that is no longer allowed, it only sends cancel and does not repeat an unsafe dispatch.

## Editing sessions and acceptance summaries

`activeEditingSession` in `GET /api/tests/:id` is null or `{id,status,draftRevision,updatedAt}` and creates nothing. Normal mode uses it to see whether a draft exists. **GET draft and conversation no longer create data**, and return 404 without a current session. The rules are:

| Method | Path | Behavior |
| --- | --- | --- |
| POST | `/api/tests/:id/editing-session` | body {}. 201 starts, 200 continues the same session, and discarding returns 409 |
| GET | `/api/tests/:id/editing-session` | Only reads `{session:null|EditingSession}` |
| GET | `/api/tests/:id/editing-sessions/:sessionId` | Reads a given session, including published and discarded ones |
| POST | `/api/tests/:id/editing-sessions/:sessionId/discard` | `{revision,confirmed:true}`. 202 waits for cancellation and release, 200 is discarded |
| POST | `/api/tests/:id/draft/summary` | `{editingSessionId,revision,validationRunId}`, idempotent `{run}`. A failure can be retried separately |

A Session has its source version, conversationId, contextRevision, conversationSummary, the current draft and summary, pendingRunIds and reclaimPending. Each Test has at most one active or discarding session. Publishing or discarding closes the session and removes the pointer to the current draft, and keeps the past conversation, revisions, Runs and files. The next start takes the script and version background from the current published version and the settings from the current Workspace. The revision keeps increasing.

A new user message or an accepted edit reply increases contextRevision and invalidates the old summary. Validation is kept if the script and settings did not change. The Web app triggers summary after real validation succeeded and the reports are ready. After a failure the user retries explicitly, and there are no endless automatic retries. A summary cannot change the script and only produces description, backgroundSummary and an optional name. They are saved to the immutable version, and the name is applied, only when QA publishes with confirmation.

author tasks still share the FIFO and author.json. They add the trusted skillId (test-author or acceptance-summary), skillVersion="1", allowedTools, editingSessionId, contextRevision, sourceVersion and conversationSummary, without repeating the mode. summary uses an empty tool set, allows messages=[], and requires the full script and validationEvidence. The public Run.authorMode is derived from skillId. See the [platform contract](../../docs/en/contracts/whippet-v1.md) for the full format.

Discarding completes only when every Run of the session is final and the Manager heartbeat has confirmed release of the slots of dispatched attempts. Published Runs are not cancelled. Late or repeated results do not create a draft, apply to a new session or queue validation. After a restart, the existing Engine Tick finishes the work without another scheduler.

## Drafts, validation and publishing

| Method | Path | Request and response |
| --- | --- | --- |
| POST | `/api/workspaces/:id/tests` | `{name?,description?}` → 201. Without a name it is temporarily called "未命名測試" (untitled test) |
| GET | `/api/tests/:id/draft` | Only reads the Draft of the current session, or 404 |
| PUT | `/api/tests/:id/draft` | `{editingSessionId,revision,script}` → Draft. An outdated one returns 409 |
| POST | `/api/tests/:id/draft/validate` | `{editingSessionId,revision}` → 202 validation. Checks the actual origin and context |
| POST | `/api/tests/:id/publish` | `{editingSessionId,revision,summaryRunId,confirmed:true}` → 201 Version. Needs the real reports and checks origin and roles. Repeats are idempotent |
| GET | `/api/tests/:id/versions` | `{items:[Version]}`, newest first |

Each Test has only one Draft. Only an actual change to the script increases revision and clears validationRunId. Saving the same content keeps the revision, but the optimistic lock is still checked. A script is at most 2 MiB. An empty draft can be saved but not validated. Every validate pins a snapshot of the script, SHA256 and timeout, and the latest validation Run becomes the basis for publishing that draft.

Publishing locks Workspace, Test, Session and Draft in that order in one DB transaction. It checks the current revision, the content hash, script, timeout and settings of the validation, the succeeded state, the user's confirmation, and that report.html of the current attempt is indexed, readable and has the right size. It also needs a successful summary of the same session, contextRevision and validation attempt. If any condition fails, no version is created. A missing confirmation returns 400, and a mismatch of validation, summary or report returns 409. Repeating the same confirmation returns the original version and does not create another.

DB triggers prevent changes to published versions, past revisions and the script and settings snapshots of Runs. Later draft changes do not affect existing Runs. A published Run only runs published versions, otherwise it returns 409. Runs add `kind`, `draftRevision?` and `versionId?`. `validationRunId` is null for seed versions. Versions created by publishing contain the matching validation Run ID.

There is no separate result ACK from the Server or full reconcile message. When the Manager reconnects, it must send final states in the journal that were not confirmed. A failed send creates no new attempt and does not run the test again automatically.

## Report files

```http
POST /api/manager/runs/:runId/artifacts/report.html
Authorization: Bearer <MANAGER_TOKEN>
X-Attempt-Id: <attemptId>
Content-Type: application/octet-stream

<raw body>
```

A normal run or validation accepts the files below, and author only accepts `author.json` (2 MiB). Uploads and reads both check Run.kind, so files of another kind are not accessible. File names and UUIDs use an allowlist, and symlinks are rejected at every level of the path. A file is written temporarily, synced and renamed atomically before it is recorded in the DB. The key is `run/attempt/sha256/name`. The same content can be uploaded again, and conflicting content returns 409 without replacing the recorded file. No uploads are accepted after the final state.

| Name | File limit | Quota per Run | Download Content-Type |
| --- | --- | --- | --- |
| `report.html` | 64 MiB | Existing rule | `text/html; charset=utf-8` |
| `results.json` | 64 MiB | Existing rule | `application/json` |
| `data/<40 lowercase hex>.png` | 10 MiB | At most 32 PNG files, 64 MiB | `image/png` |
| `data/<40 lowercase SHA1>.zip` | 64 MiB | At most 32 ZIP and MD files together, 128 MiB | `application/zip` |
| `data/<40 lowercase SHA1>.md` | 1 MiB | Same, separate from PNG | `text/markdown; charset=utf-8` |

The Server checks the SHA1 in the file name, the basic ZIP signature PK0304 or PK0506, and Markdown UTF-8. It does not unpack, fully check or run ZIP files. Downloads of both kinds force `Content-Disposition: attachment; filename="<hash.ext>"`, nosniff and `sandbox; default-src 'none'`, and admin pages do not render the Markdown. Video, other extensions, and `trace.zip` or `error-context.md` at the root are not accepted.

GET `/api/runs/:id/artifacts` returns `{items:[{name,size,contentType,url}]}` sorted by name, with only the recorded files of the current attempt that fit the kind. A known Run without files returns an empty array, and an unknown Run 404. Storage keys, tokens and host paths are never returned. Put ZIP and MD download links on a platform page outside the HTML report sandbox. Open a downloaded trace with your local Playwright Trace Viewer.

PNG uses the same upload and download endpoints, and name can be `data/<hash>.png`. report.html keeps its path, and its relative image URLs are not rewritten. PNG is returned as image/png. Upload PNG before the reports and the result. The Server checks the PNG quota under a Run row lock, and uploading the same name again does not count twice. The success check only counts report.html and results.json, so PNG does not affect it.

`report.html` keeps the native report and relative PNG paths. The response sets a CSP sandbox that allows inline scripts and styles, and images from the same origin, data and blob. connect-src stays none and script-src allows no external source, so report scripts cannot control the SPA. The Server injects an in-memory storage shim before the original report script, so Playwright settings can use localStorage and sessionStorage in the opaque sandbox. The data stays on that page and is cleared on reload, without allow-same-origin. The injection only changes the HTTP output. The saved file and SHA256 stay the same, and the response ETag has the suffix `-storage-png-v1`. There is no trace viewer inside the HTML, and the script, connect and download limits are not relaxed for the native trace button or Copy prompt.

For Manager WebSocket output, the full JSON is marshaled first and then sent through the uncompressed single-frame WriteMessage path of the Gorilla server, which supports x/net JSON.Receive. The 4096-byte buffer and 2 MiB script contract stay the same. The regression test for long payloads across libraries is in `internal/gateway/websocket_interop_test.go` (`wsinterop` tag, run with a separate temporary modfile, without a new production dependency).

## Conversations and author

| Method | Path | Request and response |
| --- | --- | --- |
| GET | `/api/tests/:id/conversation` | Only reads the current session. Accepts `?editingSessionId=...` and returns all messages and activeRunId? |
| POST | `/api/tests/:id/messages` | `{editingSessionId,content,revision}` → 202 `{run,conversationId}` |

Each EditingSession has one Conversation, and each Test at most one unfinished author Run, including summary. An empty edit message or one over 16000 Unicode characters returns 400. An outdated revision or an existing author returns 409. The user message and author Run are saved in one transaction. The Run pins the current draft script and revision, and takes the session summary and at most the latest 12 messages, 32000 characters in total, as its dispatch snapshot. The full current user message is kept. Trimming for the model context does not affect the full session history.

author shares FIFO, cancellation and release rules with other Runs. The dispatch is `{kind:"author",script,timeoutMs:180000,author:{conversationId,baseRevision,messages:[{role,content}],validation?}}`. validation is a fixed `{runId,status,error?}` summary of the validation Run of the draft at that time, with an error of at most 4000 Unicode characters. The `read_validation_report` tool of the Runtime uses it and does not read HTML. The Server does not read or forward model keys, and normal runs and validations still send `kind:"run"`.

The Manager uploads `author.json {message,script?,requestValidation}` and returns succeeded. The Server checks the attempt, file size, SHA256, JSON and input snapshot, then in one transaction:

- If baseRevision has not changed, it saves the candidate script. Only a real change creates a revision and clears the old validation.
- If a person changed baseRevision, it does not replace the draft or queue validation. It saves the candidate and an explanation of the conflict.
- Without a script it keeps the original. requestValidation creates a validation Run for the pinned result revision only without a conflict and with a non-empty draft, and the author Worker does not wait for it.
- The assistant message keeps baseRevision, the appliedRevision if changed, any generated proposedScript and the validationRunId that follows. baseScript comes from the existing draft_revisions relation, so differences can still be compared after reopening.

The final author state, assistant message, revision and following validation are committed together. A repeated result is recognized by the originally reported state and returned without applying or queueing anything again. A cancellation or failure applies no candidate, and provider errors use a fixed masked message. An invalid author.json becomes failed and keeps the saved conversation and draft. author only needs author.json to succeed. Validation and publishing still need both reports and confirmation by a person, and nothing is published automatically.

Checking author results needs a persistent `ARTIFACT_DIR`.

## Read-only live view

The viewer uses the WS `GET /api/runs/:id/live` on the same origin, bound to the current Run and attempt, with at most one viewer. The Manager connects to a separate `/api/manager/runs/:id/live?attemptId=...&viewerId=...` with its bearer token. The Server forwards non-trickle WebRTC offers, answers, mode and state, and does not handle RTP. The JPEG fallback uses complete binary messages of at most 1 MiB and keeps only the latest frame.

The viewer and media both support JSON ping and pong. The viewer pings every 10 seconds with a 30-second lease, and media pings do not extend it. Going offline, expiry or a final state stops live view, with live.start and live.stop bound to the viewerId over the control WS. Frames and live errors do not enter the task control handler or change the Run result. ICE settings only come from WHIPPET_LIVE_ICE_SERVERS, and credentials are not logged.

The proxy must support WebSocket upgrade and keep the Host with its port (Nginx `$http_host`) to pass the Origin check. The Server exempts the live WS from the 30-second HTTP request deadline. The live lease and a separate write deadline control the connection instead.

## Checks

The core checks without external modules can run offline. They cover HTTP → fake storage → dispatch and result → real report files, and include FIFO, capacity release, reconnection, cancellation and traversal:

```sh
GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local go test ./internal/server/...
```

When the dependencies are available, build the whole service first, then run the data layer integration check once with a test DB:

```sh
go build ./cmd/server
TEST_DATABASE_URL='postgres://whippet:whippet@localhost:5432/whippet_test?sslmode=disable' \
  go test -tags=integration ./internal/server/assembly -run TestPostgresQueueAndAttemptInvariants -count=1
```

The integration tests create databases with random names from the Flyway template in the same PostgreSQL and delete them at the end. They do not use existing application tables. They need the `CREATE DATABASE` permission. See the [verification rules](../../.agent-rules/verification.md) (Chinese) for running every integration test and connecting a Worker.

## Agent authoring (managed, external and delegated)

Agent management (`/api/admin/agent-sources` and Workspace assignment) decides the authoring route. The Server no longer has any environment variable for a single Corgi track or a Workspace Gateway setting.

- **Managed, direct**: set `WHIPPET_MANAGED_AUTHOR=true` on the Manager. The Server forwards model requests, and the key never leaves the Server.
- **Managed browser seat**: set `WHIPPET_MANAGED_BROWSER=true` on the Manager, independent of `WHIPPET_MANAGED_AUTHOR`. The hello field is `managedBrowser`, used for managed browser tools over MCP or Bridge.
- **External (MCP tasks)**: when `task_claim` or `author_start` returns `task: null`, retry with the original `requestId`. The browser bound to a task uses the seat of that external attempt.
- **Corgi subproject**: optional. Set it up as described in [site sources and workspace subprojects](../../docs/en/guides/corgi-operations-runbook.md). The Server uses the [Corgi Go SDK v0.1.0](https://github.com/kywk/corgi/tree/sdks/go/v0.1.0/sdks/go).

Both switches need an HTTPS `SERVER_URL`. The Manager can mount a private CA with `deploy/compose.runner.ca.yml` and `WHIPPET_SERVER_CA_PATH`, and use `WHIPPET_AUTHOR_INTENT_BASE_URL`, `WHIPPET_AUTHOR_INTENT_MODEL` and `WHIPPET_AUTHOR_INTENT_API_KEY`. [Compose HTTPS settings for Server and Web](#compose-https)

Run IDs, drafts, validation reports and publishing by a person use the regular Whippet pages. MCP interaction and tasks use a Workspace Agent Token. A managed model must support non-streaming Chat Completions. Larger content can use the existing context compression and chunked tools.

End-to-end checks: `scripts/test/agent-access/run.sh` (isolated stack) and `scripts/test/agent-access/bridge-run.sh` (Bridge and MCP).

