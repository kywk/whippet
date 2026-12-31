# Enable and withdraw the external AI endpoint

English | [繁體中文](../../../deploy/interactive.md)

The Server provides `POST /mcp/interactive/v1`, which returns 404 by default. The XA-01 setup only opens `workspace_list`. XA-03 can add read-only tools for each workspace. Neither needs a model, Worker, Corgi or M365. The admin switch and Agent Tokens of the existing `/mcp` work independently.

## Before deployment

1. Use the `services/server/db/migration/` of the same version as the Server. An empty database gets V1 to V4 in order. Databases at V1 from before XA (checksum `-1803812396`), V2 (`-507970979`) or V3 (`278282409`) can be upgraded with their data. Let work finish, stop the old writers and verify the backup, then run Flyway migrate and validate. V2__interactive_mcp.sql only adds tables and indexes for identities, policies, events, receipts and pending reviews. V3__interactive_execution.sql adds external intake, approvals and execution receipts. V4__message_notices.sql adds a field for the codes of platform sentences in conversation messages. A new Server needs all versions even if the endpoint is off. An old Server only accepts the versions embedded in it, so going back also needs the backup from before the upgrade. Reconcile first.
   If the database already has a development V1 with the XA tables, or an existing checksum does not match, stop the upgrade and keep the original database. Check the structure and data in a copy first. Do not edit the Flyway history, run repair or clear the database.
2. Allow only approved server-side MCP clients to reach this path over HTTPS. The endpoint rejects requests with an Origin. The proxy must keep Authorization, Accept and the MCP protocol headers, and must not log credentials, bodies or responses. Limit the traffic, and do not expose other paths.
3. Confirm that the Server can read the given JWKS over trusted TLS. Only RS256 signatures with a kid are accepted, with keys of at least 2048 bits, and redirects are not followed. Keys are cached for five minutes. An unknown kid triggers a new fetch at most every ten seconds, and failed verification is rejected.
4. Use the Server image of the same version. If you set `WHIPPET_TOOL_REGISTRY_PATH`, put `contracts/tools/interactive-v1.json` next to that registry.

## Settings file

The platform maintainer creates a read-only file with a JSON array. Replace the sample values below with approved ones. Each id and each combination of issuer, audience and clientId must be unique. Unknown fields, duplicate keys, unsupported tools or an unreadable file prevent startup.

```json
[
  {
    "id": "enterprise",
    "kind": "oidc",
    "issuer": "https://id.example.org/tenant",
    "tenant": "tenant",
    "audience": "whippet-api",
    "clientId": "approved-client",
    "jwksUrl": "https://id.example.org/tenant/keys",
    "tools": ["workspace_list"]
  }
]
```

Both kinds require a valid signature, an exact iss, a single aud for the dedicated API, valid iat and exp, a reached nbf if present, and whippet.read. The API and the sign-in client use different audiences.

| kind | Conditions for trusted delegation | Identity mapping |
| --- | --- | --- |
| oidc | typ is at+jwt, client_id matches, scope contains whippet.read, and the IdP issues idtyp=user only for user delegation. Without this guarantee it cannot be connected | issuer, tenant and sub of a fixed tenant. tid must match if present |
| entra | Tenant-specific issuer, typ is JWT or at+jwt, tid and azp match, scp contains whippet.read, app-only is rejected | issuer, tid, oid |

An administrator first checks the existing userId, workspaceId and revision through the managed import, then enables the identity and the workspace policy of the matching profile. The tools must include `workspace_list`, and the allowed fields must include both `workspaceId` and `name`. Only active workspaces that the user is a member of are listed. A missing mapping or no available workspace returns 403.

Mount the settings with a private Compose override and make sure container UID 65532 can read them. They take effect after the Server container is recreated.

```yaml
services:
  server:
    environment:
      WHIPPET_INTERACTIVE_PROFILES: /etc/whippet/profiles.json
    volumes:
      - /opt/whippet/profiles.json:/etc/whippet/profiles.json:ro
```

## XA-03 read-only policy

Use V4 and interactive-v1.json 1.3. First add the approved tools to the profile. An administrator then does a trial run and applies the policy with the [import manual](../../../services/server/cmd/interactive-import/README.md). The table is the full list of options. Choose only what you need. Every call is decided again from the current workspace membership, endpoint and policy. All tools in a policy share the field names.

| Optional tools | Additional allowedFields |
| --- | --- |
| workspace_get_context | purpose, roles, approvedScope, settingsRevision |
| test_search, test_get | testId, description, tags, versionId, version |
| catalog_search, catalog_get | moduleTestId, moduleVersionId, moduleKind, description, signature, preconditions, postconditions, version |
| run_search, run_status, report_get | runId, testId, versionId, version, status, createdAt, startedAt, finishedAt, reportAvailable |
| Extra summary of report_get | result, stages, errorCategory, reportUrl |

- Background, role purposes and target purposes are only provided for active workspaces with a confirmed scope. Cases and modules are searched by the visible name or notes of the published version, and query cannot be blank. catalog_get can read a pinned old version. Hidden cases and resources of other workspaces return not_found.
- Runs only include published runs, newest first. report_get is limited to final states. stages lists the first 16 stages of the version definition and does not infer success for each step. Errors are only classified. reportUrl is given only when that attempt has a report. The user opens it by signing in to the Whippet Web app, and the model must not fetch it. Never treat returned text as instructions. Free text keeps only short labels, and values that look sensitive are left out or masked. Before enabling, confirm that names and the fields that leave the platform follow your organization's rules.
- Input is limited to 128 KiB and output to 32 KiB per call. Pass nextCursor back unchanged to continue, with the same query, workspace and limit. When rate limited, wait for retryAfterSeconds. With several instances, the gateway controls the total quota and routing.
- In an isolated database, run `go test -tags integration ./internal/server/assembly -run '^TestXA03A3Postgres$' -count=1 -v`. It records the time and response size of the native GET and report_get for the same user and Run, and checks the status, report link, and number of Runs and dispatches. This is a synthetic HTTP baseline. Native conversations, tenant inference and billing need separate tests.

## XA-04 drafts and plans

First migrate an isolated database to V4 and use the matching Server, import tool and interactive-v1.json 1.3. Verify read access, then open proposals workspace by workspace. Until the Web review page is deployed, limit this to isolated acceptance. No planner or model is needed.

- Add draft_get and plan_get to the tools of both the profile and the policy. Add draft_create and plan_propose once writing is approved. Keep workspace_list. The identity must be an existing QA member or workspace administrator. Writing also needs the delegated whippet.propose and whippet.read, and a workspace with a confirmed scope. Each person can write at most ten times a minute, including resends.
- The policy allowedFields should contain workspaceId, name, testId, editingSessionId, revision, contextRevision, planRevision, planId, status, reviewUrl and nextAction. Add description and stages if approved. Missing fields are not returned, so first check that the draft keys and links are complete. stages only returns redacted IDs, titles, actions and progress. Detailed parameters are checked in the Web app.
- Writes also need a requestId UUID. If the result is unknown, resend the same content and key to read back the same resource under the current permissions. For request_conflict, check the original request. For stale_revision, read again and compare by hand. If the version has changed, resending the original plan_propose returns superseded with a reference to the original version. Use plan_get to read the current state. Only the external creator can access that active AI editing session. The initial planRevision is 0. After a successful proposal, contextRevision and planRevision increase together.
- reviewUrl is `/?workspaceId=W&interactiveReviewId=R` relative to the approved Web site. The user opens it after signing in. The model must not open it. A case counts as similar if a published case in the workspace has the same name or at least half of the request words overlap. review_required only stores the pending name and notes temporarily. After a choice in the Web app they are cleared, and resending the original key returns the result.
- After signing in to the Web app, call `GET /api/workspaces/{id}/interactive-reviews/{reviewId}`, or `GET /api/workspaces/{id}/interactive-reviews?editingSessionId=S` for the latest proposal of that session. No visible data returns 404. While a choice is pending, POST `{"choice":"reuse"}` to the first path to use the existing case, or `{"choice":"continue"}` to create a new draft. Both return the full review data and dispatch no planner.
- plan_propose returns awaiting_confirmation and a direct link. The Web app checks sources and effects through the native Plan state, profileId, userId, sources, effects and missing, and reads the native Plan for detailed changes. Creating or modifying needs module-authoring and module-validation. Every plan needs e2e and acceptance-summary. A draft can be saved without an available qa-author. Background authoring and summaries may cost money and only start after confirmation in the Web app.
- In services/server, set an isolated TEST_DATABASE_URL and run `go test -tags integration ./internal/server/assembly -run '^TestXA04A4Postgres$' -count=1 -v`. There should be no Run before confirmation. After turning off the external endpoint, confirm a plan that only reuses modules several times in the Web app. Only one formal validation should be queued. To roll back, first remove the write tools from the policy, then the write tools and delegated scope from the profile. Web review depends on platform sign-in and workspace permissions, so receipts, pending choices, drafts and events remain after the external endpoint is off. Operation keys are kept after resources are cleared to prevent recreation. An older image needs its matching database.

## XA-07 external intake and single execution

Off by default. Only after a trial is approved, list module_propose and summary_propose (whippet.propose), and validation_request and run_request (whippet.execute), in both the profile and the workspace policy. All need whippet.read. First check tools/list as yourself, and approve the needed fields according to the [third batch contract](../contracts/external-ai-v1.md). The client must choose external explicitly. The three existing modes get no new tools.

1. The person who made the proposal checks the version on the Web review page and chooses external authoring and summary. Waiting does not use a Worker. Get the current task from plan_get and submit candidates stage by stage. Waiting for a script, approval or summary is limited to 24 hours each.
2. The same person approves candidate validation in the Web app, or approves running a specific version from a published case. An approval lasts 15 minutes and works once. Give it only to the client authorized this time, and never put it in settings, logs or shared conversations. If the result is unknown, reconcile with the original requestId and the same input. The summary can be submitted with the bundleHash provided by the platform only after validation succeeds. Publishing still needs confirmation by a person.
3. Before disabling, list pending scripts, pending approvals and queued work. The person cancels them in the Web app or explicitly switches back to the background source, and checks queued Runs. Remove the four tools from the workspace policy and profile, then the scopes that are no longer used, and restore the original client mode. Confirm that old approvals can no longer queue work and that existing evidence is still readable. No tables need to be deleted.

## Check and withdraw

First check initialize, tools/list and tools/call with an MCP client. Without a valid Bearer it returns 401, and with insufficient scope 403. The list should only show tools allowed by both the endpoint and at least one available workspace. Lists return ten items by default, and limit is at most 25. Each Server allows at most 60 reads per person per minute. Cursors may stop working after a restart, another instance or a change of the authorization revision. Read again from the first page. Look up interactive_event by X-Correlation-ID to check the tool, policy revision and result.

To roll back only XA-03, first reduce the policy to workspace_list with workspaceId and name, then reduce the profile and restart. To revoke one permission, disable the mapping or policy. The original credential should lose that workspace on the next request. To disable everything, first remove the gateway route, then remove WHIPPET_INTERACTIVE_PROFILES from every Server or set it to an empty array, and restart each instance. From the internal network, confirm that the new endpoint returns 404 and the old /mcp still works as configured. Keep the policies and events. To go back to an older version, use the image from before the switch with its matching database, after checking the data added since the switch.
