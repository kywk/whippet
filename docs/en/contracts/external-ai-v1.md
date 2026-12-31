# External AI interaction v1 contract

English | [繁體中文](../../../contracts/external-ai-v1.md)

Version 1.2 of the [interactive tool registry](../../../contracts/tools/interactive-v1.json) covers batches 0 to 2, and 1.3 adds the opt-in tools of batch 3. Both [clients](../../../integrations/README.md) only ask for the workspace list by default. Deployment and workspace policies can narrow what is visible.

[Architecture](../architecture/external-ai.md) · [Existing platform rules](whippet-v1.md) · [Acceptance](../../requirements/external-ai/acceptance.md) (Chinese)

## Transport and authorization

The new path /mcp/interactive/v1 uses Streamable HTTP, MCP initialize negotiation, tools/list and tools/call. It supports the versions of the Go SDK and rejects an incompatible negotiation. Clients do not need a background heartbeat. It only accepts a user Bearer access token for the target API, and no ID token, Web cookie, Agent Token, shared key or app-only token. Without verification it returns 401 and a Bearer challenge, and with insufficient scope 403. It returns 404 when switched off. The existing /mcp does not change.

Every row below needs workspaceId by default, except workspace_list. read, propose and execute stand for whippet.read, whippet.propose and whippet.execute, and the last two also need read. The permission is the intersection of the scope, the user's existing rights, and the limits of the entry point, workspace and resource. A deployment may narrow it but not extend it. Every write also needs a requestId UUID. IDs are platform UUIDs, and a Stage id is the local string of the Plan. Unknown fields, duplicate keys and invalid types are rejected.

| Batch and tool | Permission and parameters | Successful result |
| --- | --- | --- |
| 0 workspace_list | read | items with workspaceId and name |
| 1 workspace_get_context | read | purpose, role purposes, summary of the approved scope, settingsRevision |
| 1 test_search / test_get | read, with query / testId | Item summaries, or the name, notes, tags and published version of one item |
| 1 catalog_search / catalog_get | read, query / moduleVersionId | moduleTestId, moduleVersionId, purpose, signature, states before and after |
| 1 run_search / run_status | read, testId / runId | runId, version, native status, times and available report |
| 1 report_get | read, runId | Result, stages, redacted error class, link to the report page |
| 2 draft_create | propose, name, description | testId, editingSessionId, revision, contextRevision and planRevision of the new usecase, or review_required and a review link |
| 2 draft_get / plan_get | read, testId, editingSessionId | The versions above and the visible draft summary, or planId, stages, progress and next actions |
| 2 plan_propose | propose, draft key, stages | planId, new planRevision, waiting for confirmation by a person, and link |
| 3 module_propose | propose, draft key, assignmentId, stageId, script, harness | candidateId, intake state |
| 3 validation_request | execute, draft key, candidateId, approvalId | validationRunId |
| 3 run_request | execute, testId, versionId, approvalId | runId |
| 3 summary_propose | propose, draft key, assignmentId, validationRunId, bundleHash, summary | summaryRunId, state |

Lists accept optional cursor and limit, 10 by default and at most 25, and return items and nextCursor. A cursor is bound to the identity, search, workspace and policy revision. By default, the entry point allows 60 reads and 10 writes per person per minute, and 32 KiB of output per call. Larger results are paged, or only a summary and a Web link that needs authorization are returned. The input limit is the smaller of the existing tool limit and 128 KiB. Attachments, the full DOM, raw logs, credentials, Cookies and script text are not returned by default. All free text goes through a field allowlist and redaction, and is left out if it is not clearly safe. Tool text is data and cannot change permissions. To compare reports, the client reads twice, and uses report_get for failures.

## Plans and intake

The draft key is testId, editingSessionId, revision, contextRevision and planRevision. A plan that does not exist yet is shown as 0, and the Server maps it to the native version. Only the current editor can change a draft or stopped plan of an active AI draft. External proposals use the Plan editing and candidate checks. They do not imitate a planner completion, and do not accept Run states, proof of success or confirmed. Each Stage has a unique id, title, action, args and optional bind. reuse and modify pin a moduleVersionId of the same workspace, and an optional moduleTestId must match. create only has the slug, moduleKind (setup, step, page) and description of the module. args are literals or bindings of earlier Stages, within the platform limits.

Example of the stages field of plan_propose, assuming that a pinned version without parameters exists.

```json
[
  {"id":"s1","title":"Open the list","action":"reuse","moduleVersionId":"11111111-1111-4111-8111-111111111111","args":{}},
  {"id":"s2","title":"Check the total","action":"create","module":{"slug":"check-count","moduleKind":"step","description":"Check the list and the number of exported items"},"args":{}}
]
```

plan_get returns assignmentId only to the assigned author, bound to the [intake snapshot](../architecture/external-ai.md). approvalId comes from the user's approvals in the Web app. It is bound to the operator, entry point, tool, target version and time limit, and is used up once in a transaction. It cannot authorize confirming a Plan or publishing. The same validation that was already queued automatically only returns the existing Run. Every long task returns an ID first, and its state is queried later. Authorized work does not wait for a model to poll.

## Resends and errors

If a proposal was replaced by a newer version, resending with the original key returns the original plan reference and version, `status=superseded` and `nextAction=plan_get`. Read again, then the user checks it. Review links are relative to the approved Web site. See [review and choosing similar cases](../deploy/interactive.md#xa-04-drafts-and-plans).

The current authorization is checked first, then the receipt. The same operation key and normalized input return the original resource reference under the current policy, without running again or using another approval. The same key with different content returns request_conflict. A new key with an old version returns stale_revision, which must be read again and handled by a person. For parallel requests, the unique key and version condition accept only one. After a disconnect, reconcile with the original key. Do not change the key and retry blindly.

Protocol errors use the SDK. A tool failure returns isError=true, with code, retryable and correlationId in structuredContent.error and only a safe summary in the text. Other workspaces and invisible resources are always not_found. invalid_input, forbidden, stale_revision, request_conflict, approval_required and expired are not retried automatically. rate_limited and temporarily_unavailable can wait for retryAfterSeconds. For an unknown result, query the state first. No error may switch the model automatically.

## Third batch intake and approval (1.3)

Uses the parameters, draft key, UUIDs, strict input and receipt rules above. The deployment must list the tools explicitly and the workspace policy must allow them too. Without this setup, the existing flow stays. propose and execute need whippet.propose and whippet.execute, and both need whippet.read. The platform stores waiting, approvals and intake. It creates no waiting Worker task and gives no sensitive data to the model. All times are Server UTC, and expiry is decided at the time of the transaction.

- On the review page of the Web app, the user explicitly chooses external authoring and summary, with the existing confirmation by a person. Only the current Stage is open at a time. Waiting for a script and for a summary is limited to 24 hours each, a candidate waiting for approval to 24 hours, and a single execution approval to 15 minutes. They are bound to the user, profile, workspace, tool version, operation, resource version and input snapshot. After cancellation, a version change, revocation or expiry nothing is accepted. Returning to background work needs an explicit choice in the Web app. MCP cannot confirm a Plan or publish.
- Depending on the field policy, plan_get can also return assignmentId, stageId, candidateId, validationRunId, bundleHash, expiresAt and nextAction, only for the user and the original entry point. An approval ID is only given after approval by a person in the Web app. requestId and approvalId cannot replace each other.
- In module_propose, script is a non-empty string and harness is an object like update_module_candidate.module, with slug, moduleKind, exportName, signature, inputs, returns, preconditions, postconditions and harness. It uses the shared module input limits and AI origin checks. It only accepts a candidate and returns candidateId and status. Validation results must not be provided.
- validation_request uses the approvalId issued in the Web app for that candidateId, queues a separate formal validation and returns validationRunId. run_request only runs a published testId and versionId of the same workspace that was approved in the Web app, and returns runId. Using up the approval, queueing and the receipt are one transaction, and a resend only reads the original reference.
- bundleHash in summary_propose is the hash that the platform provides after checking the successful formal validation and the candidates. summary uses the external SummaryOutput with the required strings message, description and backgroundSummary, and optional name and an array of strings suggestedTags. After the shared check, it returns summaryRunId and status. Publishing still needs a check of the full evidence and confirmation by a person.
