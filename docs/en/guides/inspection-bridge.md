# Inspections and Feedback Desk

English | [繁體中文](../../guides/inspection-bridge.md)

Whippet runs inspections with published versions and stores the final state of every Run. A bridge program on the internal network pulls the results, creates team tickets in Feedback Desk, and writes the ticket links back to the published run history in Whippet.

## Setup

Point `WHIPPET_INSPECTION_CONFIG` on the Server to a managed JSON file. Sources are separated by Workspace and environment. Each source is bound to a target site origin, a Feedback Desk origin, a project and a reviewed test version. During deployment, generate two separate 32-byte random values, convert them to base64url tokens, and give one to the bridge and one to the inspection scheduler. The file holds only the SHA-256 of each token as lowercase hexadecimal. Restart the Server to apply changes.

```json
{
  "sources": [
    {
      "workspaceId": "10000000-0000-4000-8000-000000000001",
      "environment": "qa",
      "projectSlug": "sandbox-todomvc",
      "targetOrigin": "https://todo.qa.example",
      "feedbackDeskOrigin": "https://feedback.example",
      "bridgeTokenSha256": "<SHA-256 of the bridge token>",
      "scheduleTokenSha256": "<SHA-256 of the schedule token>",
      "tests": [
        {
          "testId": "20000000-0000-4000-8000-000000000001",
          "versionIds": ["30000000-0000-4000-8000-000000000001"],
          "checkKey": "todo.title",
          "testTitle": "Save a todo",
          "assertionTitle": "The todo title is visible"
        }
      ]
    }
  ]
}
```

The approved site must be the only target origin in the test version snapshot, and the default test URL must point to it. The test version must have passed normal validation and been published by a person. `testTitle` above is the Playwright `test()` title. `assertionTitle` is the custom message of `expect(locator, "The todo title is visible")`. Use a reviewed version with a single Playwright test that actually visits the approved site and runs the named assertion. When adding an approved version, you can keep earlier version IDs so that final states not yet processed can still be looked up.

## Service interface

Service requests authenticate with `Authorization: Bearer <token>`. The scheduler and the bridge each use their own token. Test drafts and validation use the [Workspace Agent MCP](mcp-agent.md).

Paths in the table are relative to `/api/inspections/workspaces/{workspaceId}/runs`.

| Operation | Identity | Path and content |
| --- | --- | --- |
| Schedule an inspection | Scheduler | `POST` to the base path. Send `testId`, `versionId`, `environment` and `requestId`. Returns `202` and `runId` |
| Pull final states | Bridge | `GET ?after=<cursor>&limit=<1..100>`. Returns `items`, and `nextCursor` if the page is not empty |
| Look up a final state | Bridge | `GET /{runId}`. Returns the final state of the same Run and its current attempt |
| Write back a link | Bridge | `POST /{runId}/links`. Send `attemptId`, `projectSlug` and `reportPublicId`. Returns these three fields with `runId` and `workspaceId` |

Each schedule uses a fixed UUID as `requestId`. Resending the same schedule returns the original Run, and changed parameters return a conflict. After the bridge processes a page, it saves `nextCursor` for the next `after`. A final state contains `workspaceId`, `testId`, `runId`, `versionId`, `environment`, `purpose`, `status`, `finishedAt` and `outcome`. Runs that started also have `startedAt` and `attemptId`.

`assertion_failed` means that the isolated run reached the approved target, the named assertion of the same attempt was confirmed to fail, and the report was saved. This result includes `checkKey`, `failureSignature` and `reportUrl`, and the bridge can create a ticket from it. Other results are `passed`, `infrastructure`, `cancelled`, `timed_out` and `unverified`. The bridge only keeps these in its own processing records for the team to follow up.

`reportUrl` points to the Whippet sign-in endpoint for people. The ticket link is built from the managed Feedback Desk origin and the ticket ID, and Feedback Desk checks access when it is opened. Resending the same link returns the original receipt. Trying to replace a linked ticket returns a conflict.

## Retest after a deployment

Add `deploymentProofPath` to the same source, for example `/.well-known/deployment.json`. The confirmed Workspace and the published version snapshot must point to the same approved target. The `checkKey` of the example test can be used directly for retests. To cover other checks, add `checkKey`, `testTitle` and `assertionTitle` to the `retestChecks` array in the same test configuration. Each check matches a different native Playwright `expect`. The test name and custom assertion message must match the reviewed script.

The target site must serve its pages, assets and deployment proof from the same deployment snapshot. The proof is JSON with `projectSlug`, `environment`, `deploymentId` and `artifactRevision`. Every HTTP response served by that origin must carry the same `X-Whippet-Deployment-Id` and `X-Whippet-Artifact-Revision`, including the proof endpoint, pages, JS and API. The deployment tool uses a new deployment ID each time it activates a snapshot, also when it restores an old artifact.

Currently, a target can be trusted only if it is an HTTP test site whose responses the isolated Runner can observe through the scope proxy. HTTPS CONNECT traffic stays unverified. The Runner checks the deployment proof before, during and after the run, and checks the target responses that the test actually read. A missing response, service error, mixed versions or an assertion that did not run returns an unverified result. The Whippet service interface itself can use HTTPS.

- To schedule, use the existing schedule bearer and send `POST /api/retests/workspaces/{workspaceId}/runs` with `testId`, `versionId`, `environment`, `deploymentId`, `artifactRevision` and a sorted `checkKeys` list without duplicates. Returns `202` and `runId`. Resending the same project, environment, deployment, test and version uses the same Run, and changed data for a scheduled retest returns a conflict. A new schedule needs the version that is published at that time.
- To look up a result, use the existing bridge bearer and send `GET /api/retests/workspaces/{workspaceId}/runs/{runId}`. It returns `409` while running. In a final state, `purpose` is `deployment_retest`, with `deploymentId`, `artifactRevision`, `checks` and the available `attemptGeneration`. Each check is `passed`, `failed` or `skipped`. A pass must cover all requested checks. A verifiable assertion failure includes `failureSignature`. The protected `reportUrl` is provided only for a pass or an assertion failure with complete proof.
- Feedback Desk uses the retest Run ID to connect the deployment, test version and affected feedback. Retests stay in this dedicated interface, and the pull of daily inspections returns inspections only.
