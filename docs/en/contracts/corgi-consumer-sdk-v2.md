# Whippet and Corgi Go SDK v2 contract

English | [繁體中文](../../../contracts/corgi-consumer-sdk-v2.md)

The Server uses Rudy v0.2.0 and the [Corgi Go SDK v0.1.0](https://github.com/kywk/corgi/tree/sdks/go/v0.1.0/sdks/go). The Gateway address contains the deployment prefix without `/v1`, which the SDK adds. The Server authenticates with the Workspace API Key stored in the site source. The key never enters tasks, diagnostics or frontend responses.

## Site and workspaces

| Whippet API | Request and response |
| --- | --- |
| POST /api/admin/agent-sources/{sourceId}/diagnose | Site management permission. Reads the parent project and JWKS now and returns `{projectId,checkedAt,ok,checks:[{check,status,reason?}]}`. status is ok or failed. Check ok even with HTTP 200. |
| GET /api/workspaces/{id}/corgi-link | Returns `{link:null}` or the workspace mapping. link contains projectId, externalProjectId, status, revision, aliases and the time of the last check. There may be no projectId while it is being created. |
| POST /api/workspaces/{id}/corgi-link/reconcile | Someone who manages the workspace settings sends `{requestId}`. Returns the updated link. |
| POST /api/workspaces/{id}/corgi-link/archive | With the same permission, sends `{requestId,projectId,reason}`. The actual ID must match the workspace mapping. The mapping is kept after permanent archiving. |

The diagnosis uses Rudy Discover to check workspace-setup and qa-author of the parent project page by page, then FetchJWKS to check the Ed25519 public key. The subproject is discovered separately. Each item in aliases is `{name,available,reason?}`. Only `status=available` is accepted. A paused alias reports `alias_paused`, one that is not listed `alias_not_published`, and a missing or unknown status `alias_status_unknown`. The background check looks up subprojects again if they are not archived.

The contract baseline is Corgi `1f1e4f76588b2efd73f5cba9ca4ee2a244da7077`. Lists and single lookups read Agent.Status of the SDK directly.

The first assignment records the intent to create, with `whippet-<workspace UUID>` as externalProjectId. Rudy EnsureSubproject first looks up externalProjectId, and creates the project with the original name and Idempotency-Key only after confirming that it does not exist. If the response is lost it looks up first, and Whippet schedules checks with the same key while unconfirmed. The subproject must match the parent project, external ID and original name. Archiving still uses the official SDK. GetSubproject reads the actual ID and state. ArchiveSubproject uses the remote revision just read, and checks again on a conflict. link.revision belongs to Whippet.

## A2A 1.0 HTTP+JSON

For a new dispatch, Rudy Resolve checks the availability, route and card by the actual subproject ID and role alias. Send checks the directory, card and business contract again, sets `configuration.returnImmediately=true`, and the message has the fixed messageId, ROLE_USER and a single data part. A task is identified by taskId. Whippet sends no additional input, so new tasks need no contextId, and old values are kept. Existing tasks are looked up with their original source version, Gateway, subproject and alias, without resolving a paused alias again. Lookups use Get. Rudy creates `a2a.state` from `status.state` of the task. If the state is missing, a field with this name in the remote metadata is not used. The intent to cancel and the lookup mark are saved before Cancel is called. If the result of cancelling is unknown, it calls Get first and cancels the same taskId again only if the task has not ended. A cancel response is not evidence that it stopped.

From Rudy v0.1.2, if an A2A protocol field is repeated or differs only in case (such as `parts` and `PARTS`), Rudy reports `InvalidResponse` and Whippet does not use the result. A confirmed taskId can still be used for lookups. If no taskId can be confirmed after sending, only the original messageId can find the task. This check does not cover business data inside `data` and `metadata`.

If Rudy reports `not_sent`, Exposed is cleared. A definite rejection ends the dispatch, and a temporary failure can be tried again with the original messageId. Of the explicit rejections, only rate limiting is retried after RetryAfter. If the result of sending is unknown, it only looks up, and goes to manual reconciliation if it cannot be confirmed. `TASK_STATE_REJECTED` is final and is not sent again automatically.

A rejection by the local contract or endpoint policy is recorded as `local_rejected`, and a general rejection by the Gateway as `gateway_rejected`. Temporarily not sent (`not_sent`) and missing keys for verification (`receipt_keys_unavailable`) each back off from 1 second, doubling to 32 seconds on repeated failures. They use `retryStep` of the same dispatch, which resets when the reason changes or it recovers. If upstream asks for longer, RetryAfter applies, but the original time limit comes first. At the limit, a dispatch that was not sent ends as timed out, and an accepted task is cancelled.

A completed task must have exactly one Artifact with a single part, and `data` must be a JSON object. The JWS is only taken from `https://corgi.internal/ext/receipt/v1` in Task metadata. Rudy verifies the receipt with the Gateway JWKS and checks the task, signature, receipt fields and SHA-256 of the raw bytes of the `artifacts[0].parts[0].data` value itself. Do not encode it again, sign the outer array, put the receipt in the Artifact or wrap the JSON in text. A missing, changed or unverifiable receipt is never applied. If the key is temporarily unavailable, the task is kept and checked later. workspace-setup only accepts a proposal object, and qa-author only a candidate object. A receipt grants no tools, secrets, formal validation or publishing.

## Recovery of long tasks after a disconnect (WP-03)

Rudy Recover looks up the original target and messageId directly, without reading the card again. The Gateway must support `https://corgi.internal/ext/recovery/v1`. If it is not supported or the lookup fails, this does not mean that the task was not accepted.

- Without a taskId, it uses the frozen source version, subproject, alias and original messageId. It calls `GET /v1/tasks?pageSize=1` on the Agent HTTP base, with the URI above in `A2A-Extensions`, and `Corgi-Message-Id` as the UTF-8 bytes of the original messageId in base64url without padding.
- The response must repeat the extension. `Corgi-Lookup: found` needs exactly one item in `tasks`, and `unknown` an empty array. A missing or inconsistent field is rejected. The lookup only returns a summary. A taskId that is found is saved immediately, then used to look up the task and verify the completion receipt. The known ID is kept even if reading the result fails. Not found, deleted and failed lookups all keep the capacity. It is only looked up until the time limit, then handed to manual reconciliation if still unconfirmed.
- For a known taskId, Rudy Subscribe continues SSE with `POST /v1/tasks/{id}:subscribe` and the JSON body `{}`. Events are only notifications. After a disconnect, the original taskId is looked up when due, and the task and receipt from GetTask decide the result.

## Cancellation and release with stop/v1

The Server pins the official SDK in go.mod and go.sum. Receipts and stop evidence read agentId, while existing progress and reconciliation input still use nodeId. The Gateway and Server must be upgraded together.

Only the GetTask response of the original Gateway is used. According to the [upstream contract](https://github.com/kywk/corgi/blob/1f1e4f76588b2efd73f5cba9ca4ee2a244da7077/contracts/a2a.md#outbound-停止查證-stopv1), `https://corgi.internal/ext/stop/v1` in Task.metadata has no offline signature. ConfirmedStop of the SDK checks TASK_STATE_CANCELED, Task.id, taskId, attemptId, agentId, and that the positive integer UTC milliseconds satisfy canceledAtMs ≤ stoppedAtMs ≤ releasedAtMs ≤ now. The expected taskId comes from the saved dispatch, and the execution identity from a separate trusted record. A stop time alone is only for display.

The Run stays cancelling, and the activity summary may have an error reason code. If switching or assigning again is blocked, it returns HTTP 409 and corgi_reconciliation_required. Even after a successful check, [manual reconciliation](../guides/corgi-operations-runbook.md#cancellation-and-manual-reconciliation) must be completed.
