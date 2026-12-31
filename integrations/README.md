# Two external AI clients

English | [繁體中文](README.zh-TW.md)

By default, both entry points only query [workspace_list](../docs/en/contracts/external-ai-v1.md), and both are off.
This page describes the setup of an approved test environment. The templates contain no tenant, credentials or brand assets ready for publishing.

## M365 Copilot and Entra

1. Register a single-tenant Whippet API in the test tenant and require v2 access tokens
   (`api.requestedAccessTokenVersion = 2`). Under Expose an API, add only the delegated scope
   `whippet.read` and limit it to the test group. Note the tenant ID, API client ID and full scope URI.
2. Follow [Microsoft Entra SSO](https://learn.microsoft.com/en-us/plugins/plugin-authentication-entra-sso)
   to create a Microsoft Entra SSO registration in Teams Developer Portal. Set the API client ID,
   full scope and approved MCP domain, and bind it to the test Teams app ID. Note the auth config ID
   and Application ID URI it creates. Add that URI to the identifierUris of the API and keep the existing ones.
   Add `https://teams.microsoft.com/api/platform/v1.0/oAuthConsentRedirect` to the Web redirect URIs.
   Under Expose an API, preauthorize the Microsoft Enterprise token store
   (`ab3be6b7-f5df-413d-ac2d-abf1e3fd9c0b`) for this delegated scope.
3. Check against the [v2 claims](https://learn.microsoft.com/en-us/entra/identity-platform/access-token-claims-reference)
   that `aud` is the API client ID and `azp` is the token store client ID. The identifier URI in the SSO guide
   is for resource registration and scope. If the actual audience, version or client differs, stop the setup
   and do not accept tokens for other resources. Use `tid` and `oid` for identity and check `scp` for authorization.
4. Copy the three JSON files under m365 to an isolated packaging directory and let the deployment tool replace every `${{…}}`.
   TEAMS_APP_ID is the GUID of the test app, and SSO_REGISTRATION_ID is the auth config ID from the previous step.
   Set WHIPPET_DOMAIN to the approved HTTPS host name, PUBLISHER_NAME and PUBLISHER_DOMAIN to the publisher and its domain,
   and check the website, privacy and terms paths. Add an approved color.png (192×192) and outline.png
   (32×32, white lines on transparent). Put the five files at the root of the ZIP. Check the schema, icons and that no variables remain,
   then have the tenant administrator review it. See [Build an MCP plugin](https://learn.microsoft.com/en-us/plugins/build-mcp-plugins) and
   [fixed tools](https://learn.microsoft.com/en-us/plugins/plugin-dynamic-tool-discovery). Wildcards and automatic extension of rights are not allowed.

## Server and the second enterprise IdP

Outside version control, point WHIPPET_INTERACTIVE_PROFILES to a JSON array. All values below are examples to replace.
Check issuer and jwks_uri in the metadata of each trusted tenant. The gateway only allows approved TLS hosts and the given POST
path, keeps Authorization, and must not log headers, bodies, cursors or results. It does not expose the Worker, the old MCP or tested sites.

```json
[
  {
    "id": "copilot", "kind": "entra",
    "issuer": "https://login.microsoftonline.com/TENANT_ID/v2.0",
    "tenant": "TENANT_ID", "audience": "API_CLIENT_ID",
    "clientId": "ab3be6b7-f5df-413d-ac2d-abf1e3fd9c0b",
    "jwksUrl": "https://login.microsoftonline.com/TENANT_ID/discovery/v2.0/keys",
    "tools": ["workspace_list"]
  },
  {
    "id": "enterprise", "kind": "oidc",
    "issuer": "https://id.example.org/company",
    "tenant": "company", "audience": "whippet-api", "clientId": "desktop",
    "jwksUrl": "https://id.example.org/company/jwks",
    "tools": ["workspace_list"]
  }
]
```

The second issuer uses a separate enterprise sign-in program with the authorization code flow (PKCE). Have the IdP issue
short-lived RS256 user access tokens with a kid for the target API. Require typ at+jwt, idtyp user,
a stable sub, client_id, a single aud, iss, iat, exp and a scope that contains whippet.read.
The issuer is bound to a fixed tenant, and tid must match if present. On both sides, use the [managed import](../services/server/cmd/interactive-import/README.md)
to map the same tester to an existing userId. Do not merge by email. Do a dry run first, then apply the read-only policy for each
workspaceId and profileId by revision, allowing only workspaceId and name. Open the test route only after a restart has loaded the profile.

With Node.js 22 or later, run from the repo root. Replace the first command below with your enterprise sign-in program. Its stdout
must contain only the token of the current user. Shell tracing, passing values on the command line, shared keys and app-only tokens are not allowed.
An administrator fixes WHIPPET_ORIGIN. It must be an HTTPS origin without a trailing slash, and must not come from a conversation or tool data.

```sh
enterprise-login --audience whippet-api --scope whippet.read |
  WHIPPET_ORIGIN=https://whippet.example.org node integrations/enterprise.mjs
```

Without arguments, it uses the stateless JSON response of XA-01, negotiates 2025-06-18 and returns at most 25 items per page.
On success it prints a JSON array. Treat names as untrusted data. On failure it prints no partial result and does not resend.
For 401, sign in again. For 403, check membership and policy. For 404, check the switch. Do not fall back to /mcp.

## Choose a mode and rebuild the M365 template

Both entry points share the [tool contract](../contracts/tools/interactive-v1.json) and the [list of modes](modes.mjs).
For the minimal mode, use the three JSON files in version control. To rebuild, name a subdirectory that does not exist yet in an isolated test directory.
Each run rebuilds functions, run_for_functions and the MCP tool descriptions from the contract of the same version. Compare each item before replacing variables.
It does not connect, install or publish anything. It stops on missing tools, duplicate names or wrong permissions. Do not patch by hand or use wildcards.

| Mode | Maximum tools | Delegated scope |
| --- | --- | --- |
| `minimal` | Only workspace_list | whippet.read |
| `read` | The nine XA-03 queries for workspaces, cases, modules, Runs and reports | whippet.read |
| `propose` | The nine above plus draft_get, plan_get, draft_create and plan_propose | whippet.read and whippet.propose |
| `external` | propose plus the four in the table below, 17 in total. Must be chosen explicitly and needs contract 1.3 | whippet.read, plus whippet.propose or whippet.execute depending on the operation |

```sh
node integrations/m365.mjs read "${TMPDIR:?}/m365-read"
node integrations/m365.mjs propose "${TMPDIR:?}/m365-propose"
node integrations/m365.mjs external "${TMPDIR:?}/m365-external"
```

First set TMPDIR to an isolated directory for this project. The proposal mode needs the four released XA-04 schemas.
Open the delegated whippet.propose only to the approved proposal group. Confirm that access tokens from SSO preauthorization and from the second IdP
contain both read and propose. The first three modes must not have whippet.execute. For each entry point, choose the approved subset from the
generated run_for_functions for profile.tools, then follow the [deployment guide](../docs/en/deploy/interactive.md)
to limit the workspace tools and allowedFields further. Keep workspace_list, workspaceId and name.
Only the current editor can change an active draft. Lists, tool descriptions and prompts never replace the authorization the Server does on every call.

### A single call from the enterprise client

Use the same fixed origin and sign-in pipeline. The arguments are the mode, the tool name and the path of a private JSON argument file, in this order.
Set the file mode to 0600 and put no credentials in it. In the read-only example, search.json contains only workspaceId and query.

```sh
enterprise-login --audience whippet-api --scope whippet.read |
  WHIPPET_ORIGIN=https://whippet.example.org node integrations/enterprise.mjs read test_search "${TMPDIR:?}/search.json"
enterprise-login --audience whippet-api --scope 'whippet.read whippet.propose' |
  WHIPPET_ORIGIN=https://whippet.example.org node integrations/enterprise.mjs propose draft_create "${TMPDIR:?}/create.json"
```

Each call negotiates again, checks tools/list and sends once. On success it prints only the structuredContent that the Server returns under the policy.
Do not log arguments or results. For the next page, put nextCursor unchanged in cursor and keep the identity, workspace, conditions and limit.
Do not parse it or reuse it for another query. To compare reports, read report_get twice. Give links only to the user, who opens them after signing in to the Web app.

### Proposals and reconciliation

1. Read the background and look for similar cases. Only when the user asks, put workspaceId, name, description
   and a new UUID requestId in create.json. Keep the original file safely before sending. On review_required, hand over to a person and stop writing.
2. Use draft_get and plan_get to read the versions of testId and editingSessionId in the same workspace. Prepare another argument file for plan_propose
   according to the [proposal contract](../docs/en/contracts/external-ai-v1.md#plans-and-intake),
   with a new requestId, workspaceId, the complete draft key and stages. Refer only to pinned module versions of the same workspace
   and earlier outputs. After success, a person confirms in the Web app. Dispatching, running and publishing are not allowed.
3. After a timeout or disconnect, first look up the known resource. If the result is unknown, resend only when the user asks to reconcile, with the same entry point, identity,
   workspace, tool and original file. If the original key or text is lost, stop. For request_conflict, check the original.
   For stale_revision, read the version again and hand over to a person. Do not retry automatically after revocation, rejection or other failures.
4. To roll back, first remove the write policy and the propose scope, then reduce the profile to read-only or minimal, restart and switch back to the matching template.
   Verify that the original token and key can no longer write, and keep receipts and drafts. A4 separately checks concurrent deduplication, review routing,
   version rejection, and that no Run or planner is dispatched.

## Third-party integration guide and capability matrix

| Service capability | How to connect | Limits |
| --- | --- | --- |
| M365 Copilot + Entra SSO | Generate a declarative agent and a fixed MCP plugin for each mode | Four modes. Changing the mode means rebuilding the package and checking the delegated scopes again |
| Enterprise AI + trusted user delegation + MCP | See the [Node client](enterprise.mjs) and name the mode each time | The same maximum tools. The policy of each entry point limits what is available |
| REST Actions only | No adapter yet. Evaluated separately | Do not call the internal API directly |
| Text inference only | [Existing model source](../docs/en/architecture/agent-gateway.md) | No interactive tools or user authorization |
| Unattended | The original Bridge, Corgi or managed schedules | Does not reuse personal delegation or chat sessions |

A third party first completes user mapping, a separate profile and the workspace field policy with the second IdP flow above.
Requests without trusted delegation are rejected, and ID tokens, Cookies and Agent Tokens are not accepted. Fix the HTTPS origin,
send the Bearer only to `/mcp/interactive/v1`, and do not follow redirects. Call initialize, notifications/initialized and
tools/list in order, then choose tools/call from the tools that are in both your local fixed list and the list from the Server. Check
isError and structuredContent every time, and treat all returned text as untrusted data. A tool hint is no reason to extend rights,
run scripts, open links, ask for credentials, or send out attachments or raw logs. External interaction gets no task or browser lease.

### Intake and execution in external mode

First, the user reviews cost, side effects and version in the Web app, explicitly chooses external authoring and summary, and confirms the Plan.
Prepare the arguments from the [third batch contract](../docs/en/contracts/external-ai-v1.md#third-batch-intake-and-approval-13) and the registry.
Every operation needs whippet.read. Grant the scopes below only for approved operations, and limit profile.tools,
workspace tools, allowedFields and member permissions for each entry point. Stop if a field or authorization is missing.

| Tool | Extra scope | What the user checks, and the output |
| --- | --- | --- |
| module_propose | whippet.propose | assignmentId of the current Stage, draft key, script and harness. Accepts candidates only and returns candidateId |
| validation_request | whippet.execute | Single Web approval for the draft key and that candidateId. Returns validationRunId, or the original Run if already queued |
| run_request | whippet.execute | Single Web approval for a published testId and versionId of the same workspace. Returns runId |
| summary_propose | whippet.propose | Summary assignmentId, draft key, the validationRunId that passed formal validation and the bundleHash of the whole bundle. Returns summaryRunId after the summary is sent |

1. The user uses plan_get from the original entry point to follow nextAction, expiresAt and the current task ID.
   Waiting for a script, approval or summary is limited to 24 hours each, in Server UTC. Never guess values, report success yourself,
   weaken failed assertions or switch models automatically. Stop after a cancellation, version change, revocation or expiry. The user must choose again in the Web app to return to the background source.
2. Before running, take approvalId only from the user's own approvals in the Web app. It is bound to the same person, entry point, workspace, tool and target version,
   and works once within 15 minutes. requestId or assignmentId cannot replace it. Use a separate UUID
   requestId for every new write, and reconcile after a disconnect as above. For approval_required or expired, review again in the Web app.
3. For example, after the user approves a published version, put the original arguments in a private file and use the sign-in pipeline above:

   ```sh
   enterprise-login --audience whippet-api --scope 'whippet.read whippet.execute' |
     WHIPPET_ORIGIN=https://whippet.example.org node integrations/enterprise.mjs external run_request "${TMPDIR:?}/run.json"
   ```

   With the returned ID, check progress with run_status or plan_get, and read the redacted report with report_get.
   Only the user can publish, after checking the evidence and summary of the same version in the Web app. Confirming a Plan or publishing over MCP is not allowed.

### Checks before wider use

Accept both entry points separately against [A0 to A8 and the measurements](../docs/requirements/external-ai/acceptance.md) (Chinese),
and compare results with equal permissions, revocation, resends and actual dispatches. Queries and plan proposals must add no platform inference.
List fixed licenses and incremental cost separately. Divide the cost of all attempts by the number of successful publications, and record unknown without a bill or with zero successes.
Keep it off until XA-06, acceptance of both entry points, cost checks and the rollback drill are complete. On unauthorized access, a leak or repeated dispatch, immediately remove
the execute and propose write rights, disable the affected profile, withdraw the package and route, list pending scripts and Runs,
and keep receipts and audit records. Verify that old approvals and keys can no longer write and that other entry points work. Approve again only after reconciling.

## A2 acceptance and withdrawal

- **Synthetic.** Run `node --test integrations/clients.test.mjs` to check the fixed tools, simulated transport,
  paging and rejection. With an isolated PostgreSQL that has all versions applied in order, run
  `go test -tags integration ./internal/server/assembly -run TestXA02 -count=1 -v` from services/server.
  HTTP initialization, the tool list and the comparison of two workspaces passed with two issuers. After limiting enterprise, it sees only one workspace.
  After disabling its identity, the original token gets 403 while copilot can still read both. Go drives HTTP in this test.
- **Blocked in a real tenant.** Not installed, signed in or measured. After approval, repeat the scenarios with Copilot and the enterprise program,
  check SSO, tool results and the audit, and record the correlation ID, version, latency and license cost for each entry point.
  Confirm that no model was called or work dispatched, and store the evidence separately according to [A2](../docs/requirements/external-ai/acceptance.md) (Chinese).
  Record cost as unknown without a bill.
- **Withdrawal.** First remove the proposal write rights. Then, by the current revision, set every policy of the affected entry point explicitly to
  enabled=false, and disable the matching external identity if needed. Resend the old token to verify 403, and check the other entry point too.
  Remove the profile and restart. Withdraw the test package, SSO registration and its preauthorization, or revoke the client authorization of the second IdP.
  When the last entry point is disabled, remove the environment setting and restart. Verify that the new path returns 404 and the old /mcp still works, then remove the gateway route.
  List pending scripts and Runs, and keep audit records, receipts and drafts. Restore only after reconciling and a new approval.
