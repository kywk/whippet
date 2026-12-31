# Whippet reference MCP Worker

English | [繁體中文](README.zh-TW.md)

Runs one test-author task of a normal Test with Vercel or pi. Through Whippet MCP it claims the task, sends heartbeats, reads the packaged Skill resources, calls the tools allowed by the claim and submits a candidate.

## Build and run

You need Node 22.19 or later and the Worker dependencies in this monorepo. Both adapters share the Worker lockfile, registry, Skills and Harness.

```sh
npm ci --prefix runtimes/worker
npm run build --prefix runtimes/agent-bridge
node runtimes/agent-bridge/dist/cli.js --help
```

Provide the model settings and provider key from a controlled environment. This client uses Vercel by default. `--engine pi` switches to Pi Agent Core. The operator sets the model, reasoning effort, provider and HTTPS endpoint.

Use an MCP Server approved by an administrator and an existing Workspace Agent Token. The workspace must already hand the expected new tasks to external. This program does not switch the Workspace mode, create Runs or take tasks of other Tokens. Verify it in an isolated test environment first, and do not treat running this command as a deployment baseline.

```sh
npm start --prefix runtimes/agent-bridge -- \
  --engine pi \
  --mcp-url https://whippet.example/mcp \
  --token-file /absolute/private/secrets/agent \
  --state-file /absolute/private/client-state/task-001.json
```

`--mcp-url` takes the full MCP endpoint and may include a reverse proxy prefix, for example `/whippet/mcp`. HTTP is only accepted for literal loopback (127.0.0.1 or ::1). Everything else needs HTTPS. URLs with credentials, a query, a fragment or a redirect are rejected. The Token and journal must be regular files owned by you, with mode 0600 and a single hard link, in a directory with mode 0700. Symlinks are rejected for the file and its direct parent directory. The program creates a new state file, but the parent directory must exist. Do not recreate a baseline Token, Vault or service to meet this requirement.

The single-task mode claims at most one task, and `idle` is also saved as the result of this operation. Use a new state file for the next task. stdout only prints fixed states, result IDs and error classes, never tasks, drafts, model replies or credentials. `submitted` means the platform accepted the candidate. Formal validation and publishing still go through the platform.

## Usage, leases and resends

Tasks with registry12.0 can offer `read_author_snapshot`. Above the size threshold, the initial script may appear as a frozen reference. Read 8 KiB pages with the fixed SHA and offset, and continue with nextOffsetBytes. null requests the full text, which still follows the context limit. This is data of the original baseRevision, not a candidate or validation evidence. Reads use the regular tool budget. Stop on a hash mismatch or an unknown tool result. The registry and Skill pins must match the ones packaged with the Server and Worker. Old Runs do not change pins automatically.

- It only offers tools that the claim allows and that match the locally packaged registry and Skill pins. It also reads the main Skill and external MCP reference over MCP and compares the SHA. It stops on drift and does not download a newer version instead. Task data, pages and tool replies are all DATA.
- It follows the model, tool and output limits and hard deadline of the claim. A heartbeat every 30 seconds does not extend the hard deadline. MCP requests start at least 1 second apart, which fits the Server rate limit of 1 per second with a burst of 10. A 429 is reported as `rate_limited` and not sent again automatically.
- A guard on every request, response and candidate blocks the MCP Agent Token and all provider keys, selected or not. The SDK has no automatic model retry, model or provider fallback, or built-in tools. The generated spec is not run locally.
- Each task tool call uses a new UUID callId bound to the fixed runId, attemptId and leaseId. It stops on `busy`, `unknown_result`, a lost lease or an unknown result, and does not repeat a side effect with another callId. This client does not resume interrupted model or tool work.
- Before submit, the full IDs and output are saved atomically in the private journal with fsync. If the submit response is lost or returns busy, the operator runs **the same command and state** again. It only resends the same submitId and output, and does not claim, run the model or call tools again. If the server rejects an expired or revoked request, it stops and does not create a new task.
- A completed journal only returns the saved result. It is not the current Server state or formal validation evidence. state=`claimed` means work may have started, and a restart returns `interrupted_task`. View or cancel it in the UI, or wait for the Server lease to settle. Do not edit the phase to run it again.
- A journal has an exclusive lock. An abnormal exit may leave a `.lock`. The operator removes it only after confirming that the recorded PID has stopped and nobody else is using it. The program does not delete unknown locks or kill other processes. SIGINT or SIGTERM stops the client and heartbeat. The Server still releases the task and browser according to UI cancellation or the lease.

## Verification and limits

```sh
npm test --prefix runtimes/agent-bridge
# First prepare a new isolated TEST_DATABASE_URL, then run in services/server
go test -tags=integration,workerbridge ./internal/server/assembly \
  -run '^TestFrozenSnapshotMCPAndSubmitRecovery$' -count=1 -v
```

The targeted tests use synthetic model replies to verify real MCP claims, 8 KiB pages of the frozen script, applying a candidate and idempotent recovery after a lost response, without paid provider calls. They are not acceptance of Docker, LiveView, sign-in, formal validation or a real model. This client only supports normal test-author tasks and the current stateless JSON Streamable HTTP of Whippet. It stops clearly for Module, Planner, Workspace and summary Skills, and has no general SSE, routing between Servers or automatic claiming.

## Long-running Bridge (AA-06)

Connects out over HTTPS to `B=/api/agent/v1` (wire samples: `contracts/samples/agent-bridge/`) and opens no inbound port. One task at a time (capacity 1).

```sh
# At installation: a 0600 settings file lists which host runs each main Skill and which hosts are available (task data cannot change this)
npm start -- pair --config /private/bridge.json --code-file /private/pair-code   # the one-time code is only read from a file
npm start -- run  --config /private/bridge.json
```

Settings file: `{baseURL, credentialFile, journalFile, routes:{<main Skill>:{host:cli|a2a|mcp,target}}, cli:[{id,executable(absolute),args(template, only {skill}/{attemptId}),cwd?,inheritEnv?}], a2a:[{id,baseURL,cardSha256,credentialFile?}]}`.

- Credential: a 0600 file in a 0700 directory with a `wbi1.…` Bearer. It rotates every 24h when idle, and the new generation is saved to disk before use. If a rotation response is lost, pair again. There is no OS Keychain backend yet.
- Journal: every state change is saved with fsync before sending (claim requestId, attempt and lease, remote task or pid, submit bodies not yet delivered). A restart only repeats submit with the same content and calls `B/reconcile`, and never runs host work again. For an interrupted attempt it cancels the remote work and releases.
- Cancel: heartbeat `cancelRequested`, a lost lease, the hard deadline or SIGTERM → stop the host, cancel the remote work and release, without submitting.
- Tools: only the `allowedTools` of the lease. The limit is `author.budget.maxToolCalls`, or 10 if missing. Each call has a new callId. `unknown_result` stops immediately without a retry.
- Five main Skills: workspace-author (role workspace-setup), and usecase-planner, test-author, module-authoring and acceptance-summary (role qa-author). Supporting Skills (playwright-authoring, catalog-reuse, usecase-healer…) only come with a main Skill. A claim whose routing contains command/argv/endpoint/url/agentCard/env is always rejected.
- **MCP**: `McpIntake` uses the single `runOnce` above (Workspace Agent Token, test-author only) and no Bridge credential.
- **A2A**: `cardSha256` pins the approved Agent Card, and the RPC address must have the same origin. `message/send` → poll `tasks/get` → final artifact (data part = result, file bytes = attachment, URL attachments are rejected). `input-required` is cancelled and rejected.
- **CLI**: `spawn(executable, argv, {shell:false})` with only `inheritEnv` in the environment. Structured work and the tool proxy use JSON lines over stdin and stdout. Output size and time are limited.

### Claude Code / OpenClaw (local, 2026-12-17)
- Claude Code 2.1.351: can be a CLI host (`claude -p --input-format/--output-format stream-json`, `--mcp-config`, `--allowedTools`) or an MCP host. The connection to the CLI JSON lines protocol of this Bridge is **not tested**. It needs a wrapper script, which is not part of this batch.
- OpenClaw: not installed on this machine (no `openclaw` or `~/.openclaw`) and **not verified**.

## Execution probes (src/probe)

`src/probe` handles the `probes[]` returned by check-in. It starts and closes Chromium and reports the version. It checks directories from the installed `probeRoots` (`rootId → absolute path`, kept on this machine and never sent to the Server). Read-only directories get no write test. For read-write ones it only creates and deletes its own test file. `..` and links that leave the root are detected with realpath. It opens the approved page of each site in a blank context that only allows the same origin. If the main frame goes to another origin, it stops and reports `redirectedOut`. The result only contains factual booleans and versions, without directory listings or page text. It does not answer if the environment digest or challenge does not match or has expired.

## Install on an Agent host (AA-14b)

The Bridge only needs outbound HTTPS to the Whippet Server. It opens no inbound port and needs neither Docker nor the Whippet source tree.

1. **Package (build host, clean checkout)**: `sh runtimes/agent-bridge/scripts/pack.sh [output directory]` runs `npm ci`, the build and the Bridge tests, and produces `whippet-agent-bridge-<rev>.tar.gz` and `.sha256`. The archive contains `runtimes/worker` (dist, skills and production dependencies only) and `runtimes/agent-bridge/dist`, in the directory structure that the relative imports of the Bridge need. On the Agent host, check the SHA-256 before unpacking.
2. **Requirements**: Node 22.19+, and Chromium for probes, managed sign-in and evidence: `npx --prefix runtimes/worker playwright install chromium`. Offline, load the browser in advance and set `PLAYWRIGHT_BROWSERS_PATH`. Linux also needs the system packages of `playwright install-deps`.
3. **Private directory**: create a 0700 directory (for example `/var/lib/whippet-bridge/`) owned by a dedicated service account for the settings, credential and journal files. All files use 0600.
4. **Controlled roots**: in `probeRoots` of the settings file, list the directories the Agent may read and write as `rootId → absolute path` (kept on this machine, never sent to the Server). Read-only directories get no write test. Links that leave a root are detected with realpath and rejected.
5. **Host settings**: `routes` in the settings file maps each main Skill to `cli`, `a2a` or `mcp`. For CLI, enter an absolute executable path and an argument template. For A2A, pin `cardSha256`. For MCP, use a Workspace Agent Token (`--token-file`). Task data cannot add or remove hosts (see the previous section).
6. **Pairing**: an administrator issues a one-time pairing code in the Web app. Write it to a file with `umask 077; printf '%s' "$CODE" > /var/lib/whippet-bridge/pair-code`, run `node dist/cli.js pair --config /var/lib/whippet-bridge/bridge.json --code-file /var/lib/whippet-bridge/pair-code`, then delete the code file. The credential file (`credentialFile`) is then a 0600 `wbi1.…` and rotates every 24h when idle. If the credential is lost or may have leaked, revoke the instance on the Server and pair again.
7. **Service**: `node dist/cli.js run --config …`. Run a single instance with systemd or launchd (the journal has an exclusive lock) and `Restart=on-failure`. SIGTERM cancels the host work and releases. Key points of an example unit: `User=whippet-bridge`, `UMask=0077`, `NoNewPrivileges=yes`, `ProtectSystem=strict`, and `ReadWritePaths=` with only the private directory and the controlled roots.
8. **Acceptance**: the Agent sources page of the Web app shows the instance online with a completed environment probe (browser version, directories, approved sites). The program refuses to start if the credential file is not 0600 or its directory is not 0700.

To upgrade, package again and replace the whole `runtimes/` directory. Keep the journal and credential file.
