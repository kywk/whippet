# Whippet Agent access contract v1 (target)

English | [繁體中文](../../../contracts/agent-access-v1.md)

[Requirements](../../requirements/agent-access/spec.md) (Chinese) · [Architecture](../architecture/agent-access.md) · [Current contract](whippet-v1.md) · [Differences from Corgi](../../requirements/agent-access/corgi.md) (Chinese)

This is the implementation agreement for the first version. The routes and examples are not live yet. It uses UTF-8 JSON, UTC RFC3339 times, UUIDs, and digests of sha256: plus 64 lowercase hexadecimal characters. Examples use short strings for IDs and digests. Unknown fields and duplicate keys are rejected. Settings are written with expectedRevision, starting at 0. Every command that may have side effects carries a stable requestId, scoped to the verified identity, workspace, action and target. Permissions are checked before a replay. The same key and body return the original receipt, and different content returns 409. A one-time secret is never replayed.

## 1. Administration

Uses the existing Web Session and origin check. A stands for `/api/admin` and W for `/api/workspaces/{workspaceId}`. The Server looks up management rights and does not take them from the request body. Managing site-wide sources, credentials and nodes is limited to Superadmin. A Site Admin can assign authorized sources with existing rights. Workspace sources and delivery of test accounts need management rights and must follow the site policy.

| Method and path | Fields and response |
| --- | --- |
| GET, POST A/agent-sources or W/agent-sources | Lists visible sources or creates one. name, kind=direct/external/corgi, enabled, config. W cannot create corgi. Returns id, scope, revision, configured, health and reason. For secrets, only whether they are set |
| PUT, POST {source collection}/{id} and {source collection}/{id}/probe | PUT updates a given version. Without a key the old one stays, and rotation uses a separate write field. POST tests model, tool or handshake and returns each result, traceId and check time |
| GET, PUT A/agent-policy | defaults, allowedOrigins, allowWorkspaceDirect, allowWorkspaceExternal, and grants of workspaceIds and roles for each source. Withdrawing one immediately notifies active work |
| GET, PUT W/agent-assignments | sourceId of each role can be null. Returns the valid source version, state and missing items. Choosing Corgi for the first time returns 202 and linkId, without calling upstream in the transaction |
| GET, PUT W/agent-execution/{instanceId} | Directories, sites, stages, accounts, credentialMode, requireManagedRecheck, explicit confirmation and grant version. An Agent must not change it |
| POST W/agent-execution/{instanceId}/probe | Starts a challenge and returns 202 probeId. GET on the same path plus /{probeId} reads each result. Free commands or URLs are not allowed |
| GET W/corgi-link, POST W/corgi-link/reconcile | Returns the creation and subproject state and aliases. Checking again uses the existing mapping and original key. Nothing is created without an intent to create |
| POST A/agent-sources/{id}/diagnose | Checks both aliases of the parent project and the JWKS now. See the [SDK v2 contract](corgi-consumer-sdk-v2.md) |
| POST W/corgi-link/archive | Permanently archives the subproject of the workspace with requestId, projectId and reason |
| POST {source collection}/{id}/pairings | An authorized administrator chooses roles and workspaceIds. Returns the code, shown once, expiresAt and the installation command. A workspace source is limited to its own workspace |
| POST {source collection}/{id}/instances/{instanceId}/revoke | Revokes an instance, ends new claims, leases and secret delivery, and starts release and reconciliation |

The fields of a direct source are baseURL, protocol (responses or chat_completions), model, engine, credentialRef and budget. When it is created, a dedicated secret input is exchanged for a server-side reference, and references of other sources are not accepted. The scheme, host, port and path prefix are checked, with HTTPS by default. Internal addresses must be listed by the site, are checked again on resolution and connection, and redirects are not followed. The upstream body must not be returned directly to the Web app.

```json
{
  "requestId": "op-12",
  "expectedRevision": 3,
  "assignments": [
    {"role": "workspace-setup", "sourceId": "direct-1"},
    {"role": "qa-author", "sourceId": "external-2"}
  ]
}
```

Example of an execution policy. Only registered rootIds are accepted. relativePath cannot be absolute, leave its parent or link to another root. The instance checks the actual range again whenever it opens a file. Temporary directories are separated by workspace and attempt and cleaned up on release. Existing directories are not emptied.

```json
{
  "requestId": "op-13",
  "expectedRevision": 2,
  "directory": {"mode": "existing", "rootId": "qa", "relativePath": "shop", "access": "read"},
  "origins": ["https://shop.example.test"],
  "stages": ["explore", "script_trial", "validate"],
  "accounts": [{"accountId": "shop-user", "origin": "https://shop.example.test", "credentialMode": "agent_tool"}],
  "requireManagedRecheck": false
}
```

directory.mode is existing or isolated, and access is read or read_write. stages are explore, login_check, script_trial, module_trial, usecase_integration, repair, validate and release_run. A stage that is not listed cannot be delegated. The three sign-in modes managed, agent_tool and agent_direct are set for each account and site. agent_direct also needs confirmDirectDisclosure=true, with the approver, environment and time recorded. Task data cannot raise authorization.

## 2. Bridge and leases

B stands for `/api/agent/v1` and only accepts outbound HTTPS from the external side. The first POST B/pair exchanges a one-time code, installation ID and capability declaration for an instance ID and its own credential. The code is a high-entropy random value, stored only as a digest, valid for 10 minutes and rate limited, and concurrent use of the same code succeeds at most once. If the response is lost, revoke it and pair again. The Bridge keeps the credential in OS secret storage or a restricted file and then uses it as Bearer, never in a URL or on the command line. POST B/rotate checks the current instance and rotates, the old generation stops working, and a lost connection requires pairing again.

| POST path | Input and result |
| --- | --- |
| B/check-in | instanceId, version, environmentHash, skills, playwright, browsers, capacity, activeAttempts. Returns serverTime, heartbeatSeconds, pending challenges and cancel commands |
| B/probes/{id}/result | The original challenge, environmentHash, scopeRevision, directory check, final origin and result of each site, versions and duration. Rejected if expired or not matching. File content is not returned |
| B/claim | requestId and available seats. Returns only one task and lease that fit the current assignment, or 204 with Retry-After without work. A requestId that already claimed a task cannot claim another |
| B/attempts/{id}/heartbeat | Lease triple, progress, completed steps and remote taskId. Returns expiresAt and cancelRequested, and cannot extend the hard deadline |
| B/attempts/{id}/tool | Lease, callId, tool, arguments. Checks permission, deducts the budget and writes a receipt before running once. If the side effect cannot be determined, it returns unknown_result |
| B/attempts/{id}/credentials | Lease, account, target origin and receiving mode. Short-lived and single use, returned with Cache-Control no-store. This endpoint offers no general MCP resource or chat tool |
| B/attempts/{id}/submit | submitId, lease, kind, output or evidence. Checks permission before comparing content, and a repeat does not run again. Returns receiptId, state and related Run |
| B/attempts/{id}/release | Original lease, stop result and cleanup state. A revoked instance cannot use this to read data, and administrators check the release of lost ones separately |
| B/reconcile | Reports existing attempts and submitIds to look up receipts or get stop commands, limited to the same identity and its past range. Does not send new tasks |

The lease triple is attemptId, leaseId and generation, also bound to the run, instance, workspace, expiry and hard deadline. By default, the Bridge sends a heartbeat every 30 seconds with a lease of 90 seconds, and goes to reconciliation when it expires. Unclaimed work waits 5 minutes by default, or the shorter of the task budget and deployment setting. Reconnecting does not reset the used budget. Revocation immediately stops renewal, tools and secrets, and closes the credential channel. The existing MCP task_claim, task_heartbeat, task_tool_call and task_submit keep their meaning for candidates and share backend arbitration with the Bridge. An MCP interaction Token cannot be exchanged for a Bridge credential or the right to formal validation.

```json
{
  "workspaceId": "ws-7", "runId": "run-8", "attemptId": "a-9",
  "leaseId": "l-1", "generation": 1, "instanceId": "bridge-4",
  "expiresAt": "2026-12-17T07:01:30Z", "deadlineAt": "2026-12-17T07:10:00Z",
  "role": "qa-author", "stage": "validate", "execution": "delegated",
  "policyRevision": 3, "scopeRevision": 5, "environmentHash": "sha256:ab",
  "bundleHash": "sha256:cd", "revision": 17, "challenge": "nonce-1",
  "allowedTools": [], "accountRefs": ["shop-user"]
}
```

The other Skills, set of tests, sites and tool budget come from the existing pinned task snapshot. Probes and formal validation use different unpredictable challenges, bound to the instance, task, time limit and scope. agent_tool is used by an approved sign-in component and must not reach the model. agent_direct only delivers to an explicitly approved Agent. If Corgi cannot bind the same actual recipient, delivery is not allowed. After a timeout the secret is not replayed. Permission must be checked again and a new one-time permit issued.

### Permission to execute and secret delivery

1. Pairing a Bridge does not give it credentials. POST B/check-in only returns approved rootIds, the site scope and one-time probe requests. The environment digest covers the instance, host settings, toolchain and browser version. Sites are tested with approved pages without side effects. A probe only writes its own test file and removes it, and does not try to write in a read-only setup. Directory listings and actual page data must not be returned.
2. Dispatch uses the intersection of the assignment, stage policy and capabilities. It checks the actual directory root, final origin, sites required for sign-in and approved version. A change of environment, site, directory or paired identity invalidates old results. The check before running is bound to this attempt. Until it passes, no browser operation or secret is allowed.
3. Credentials are delivered only with a currently authorized user, the specific recipient approved by an administrator, the matching account and sign-in destination, the current stage, a valid lease and an unused permit. The Server looks up the recipient and mode and does not trust model arguments. Only the fields needed to sign in are delivered. Other accounts of a shared Agent, existing Cookies and storage state across sites must not be delivered.
4. The managed path uses the Worker sign-in channel. agent_tool is only used inside a registered tool process, and is refused if the host model cannot be isolated. agent_direct is used through the private channel of the named Agent after explicit approval, and must not be put in CLI arguments, general task content, A2A messages or audit records. Copies under control are removed when the authorized use ends. The user's consent to delivery does not replace checks of output and attachments.
5. The Agent and tools in its trusted environment must stay within the site and directory limits. The platform cannot block arbitrary local actions on a host you manage yourself. A capability check only proves what works at that moment, and delegation can be turned off for sensitive sites. Once an administrator has revoked permission, an existing task cannot reconnect to get new credentials or the right to publish.

## 3. Evidence and publishing

Files use Server storage and access control, with PUT B/attempts/{id}/artifacts/{artifactId}. It checks the instance, lease, size, type, content digest and actual bytes. A fixed ID plus digest deduplicates them, and conflicts are rejected. An external URL cannot replace a file. Files first enter an isolated area and can be read with permission after masking and an integrity check. A trace or recording that cannot be confirmed as safe is not shown.

```json
{
  "submitId": "s-1", "attemptId": "a-9", "leaseId": "l-1", "generation": 1,
  "kind": "evidence",
  "evidence": {
    "workspaceId": "ws-7", "runId": "run-8", "instanceId": "bridge-4",
    "stage": "validate", "revision": 17, "bundleHash": "sha256:cd",
    "scriptHash": "sha256:ef", "environmentHash": "sha256:ab",
    "scopeRevision": 5, "policyRevision": 3, "challenge": "nonce-1",
    "playwright": "1.55.0", "browser": "chromium", "browserVersion": "140",
    "startedAt": "2026-12-17T07:00:10Z", "endedAt": "2026-12-17T07:00:40Z",
    "status": "passed", "tests": [{"id": "cart", "status": "passed", "assertions": [{"id": "total", "status": "passed"}]}],
    "artifacts": [{"id": "report", "kind": "report", "sha256": "sha256:aa", "bytes": 1224}]
  }
}
```

- kind=candidate only allows the existing candidate fields and rejects validated, proof and selfTest. kind=evidence only allows a collector that was issued the matching task. A text reply is invalid. Before validation, Whippet pins the expected tests and required assertions, and marks results as waiting for a re-check if they cannot be compared independently. On receipt it checks the start and end, tests, pinned scripts and references, environment, files, results in the report and current permission. Failures contain redacted errors and usable diagnostics. A missing required report, empty set, missing test, skipped required assertion or conflict cannot be accepted.
- Receiving a result, passing validation and permission to publish are three separate states. accepted, failed, rejected, stale and requires_recheck are stored with reasons. Only a valid success of the validate stage that meets the re-check policy can be evidence for publishing. The publishing transaction locks the current revision, set of modules, summary, account and scope versions, evidence and user authorization again. Any difference rejects the whole batch.
- If the result is unknown, look up the original receipt first. A repeated submitId only returns the same receipt. After submission, different content or another submitId cannot change it. A late result, or one after cancellation, is only kept for audit and must not trigger validation or publishing.

### Implementation shape (2026-12-18, AA-11)

- Attachment `PUT B/attempts/{id}/artifacts/{artifactId}?sha256=…&leaseId=…&generation=…`, with kind derived from Content-Type and the actual bytes as the body.
- A formal validation task contains `sealedScript` (plan syntax) or `files` (Playwright bundle), `executionScope.stage` (validate or release_run) and a challenge in the format `c1.<hex>`.
- The expected Playwright set is fixed when the task is issued. Only a top-level `test('literal', …)` and the straight-line `expect`, `expect.soft` and `expect.poll` in its body can be compared independently, with ids `t1..tn` and `a1..ak` in order. Scripts with describe, only, skip, hooks, loops, branches, helpers or expect outside a test are marked requires_recheck. More actual expects than frozen ones is expectation_mismatch.
- Digests in the evidence JSON have the prefix `sha256:`, and the database stores 64 hex characters. The Server writes results.json and report.html from the accepted result.
- release_run evidence is not proof for publishing. It needs no re-check and is not compared with the draft revision.

## 4. Error handling

Uses error.code and error.message, and adds traceId, retryable, and reason and params when they can be public. 429 has Retry-After. `reason` is a [message code](whippet-v1.md#message-codes). The table shows the Whippet classes. Original Corgi codes are stored separately as redacted diagnostics.

| HTTP | Typical codes | What to do |
| --- | --- | --- |
| 400 / 422 | invalid_request, unsupported_protocol, evidence_invalid | Fix the input or validate again. Original secrets are not returned |
| 401 / 403 / 404 | invalid_identity, grant_revoked, not_found | Stop access. Resources out of scope are not revealed |
| 409 | revision_conflict, lease_stale, not_configured, idempotency_conflict, unknown_result | Read the settings again, wait for the alias to be published or reconcile, depending on the reason. Do not resend blindly |
| 429 / 503 | capacity_busy, source_offline, provider_unavailable | Wait for the given time only if not accepted yet. If it was sent and the result is uncertain, reconcile first |
