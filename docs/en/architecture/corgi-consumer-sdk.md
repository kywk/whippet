# Corgi v2 consumer architecture

English | [繁體中文](../../architecture/corgi-consumer-sdk.md)

[internal/corgi](../../../services/server/internal/corgi/) in the Server implements the [SDK contract](../contracts/corgi-consumer-sdk-v2.md). assembly provides the database, decryption of source keys and the existing flow that applies authoring results. The Web app only calls the Whippet admin API.

## REST Discovery and automatic subprojects

The [Corgi Go SDK v0.1.0](https://github.com/kywk/corgi/tree/sdks/go/v0.1.0/sdks/go) adds `/v1` after the Gateway prefix. Rudy Discover reads `/projects/{project}/agents` page by page and gets routes by alias. Subprojects are created through `/projects/{parent}/subprojects` of the parent project, with the fixed external ID `whippet-<workspace UUID>`.

- Diagnosing a parent project always reads the latest source settings, looks up the aliases and gets the JWKS. There is no permanent connection to the parent project.
- corgi_links stores the intent to create, original name, parent project, external ID and creation key for each workspace. A background process gets a short lease before calling Rudy EnsureSubproject to find or create the subproject. Directory and creation responses are limited to 8 MiB. Extra read retries are off, and Whippet schedules repeated lookups. Archiving uses GetSubproject and ArchiveSubproject of the official SDK. Once the actual ID is known, only that project is checked, and periodic lookups stop after archiving.
- GetSubproject first decides whether a subproject is archived or paused. Otherwise, the two role aliases in ListAgents decide what is available. Only `status=available` can receive work, and Rudy Resolve confirms the state, route and card again before dispatch. An alias that is `paused` keeps its mapping, and a background or manual check updates its availability. Existing tasks still use their original route for lookup and cancellation.

## What is stored before switching to the Rudy task API

Whippet stores dispatch progress with the same `messageId`. Corgi identifies tasks by `taskId`, and only additional input needs `contextId`. There is no additional input flow yet. Old progress keeps the value, and new tasks leave it empty.

1. When preparing a dispatch, it stores the source version, subproject mapping, alias and original message ID. A new send first calls Resolve, then a markSending transaction checks permissions, the lease and the time limit again and marks that it may have been sent. If the write fails, it stops.
2. This flow uses a Send that returns immediately and does not wait for a stream. If it changes to an entry with OnTask, the callback must save the ID first. There is no callback when the result is unknown.
3. When the call returns, the same progress is updated from Result.Status and the task ID. If Send or Recover got a taskId, it is saved even if a later read fails. If the result is unknown and there is no taskId, it only looks up with the original key, and goes to manual reconciliation when overdue.

After a restart, TaskRecord is restored from the original source version and mapping. Moving to another Gateway is not allowed. Existing tasks use Get, Cancel, Recover or Subscribe directly and can finish even if the alias is paused. A subscription only triggers a lookup, and the schedule catches up after a disconnect. If the result of a cancellation is unknown, it looks up first. Only stop evidence from a later Get can be passed to checkStop.

## Standard A2A 1.0 HTTP+JSON and receipt/v1

Under `/projects/{id}/agents/{alias}/http/v1/` of the actual subproject, it uses `POST message:send`, `GET tasks/{taskId}` and `POST tasks/{taskId}:cancel`. It requires `A2A-Version: 1.0` and receipt/v1 in `A2A-Extensions`. The SDK also declares resources/v1 and usage/v1.

- dispatch_attempts pins the source version, mapping, alias, messageId, input and time limit. Permissions are checked again before sending, and taskId is stored after acceptance. A restart looks up the original task. Cancellation comes before a late success.
- On completion, Rudy verifies receipt/v1 from the raw response bytes. Rudy takes the receipt only from Task metadata, and uses the Ed25519 public key from `/v1/.well-known/jwks.json` to check the JWS, the taskId and the SHA-256 of the raw bytes of the single JSON data object. If the key is temporarily unavailable, the task is kept and checked later. After verification, only the verified node, attempt and digest are stored. The candidate is still checked against the role format and workspace permissions.

See the [operations runbook](../guides/corgi-operations-runbook.md) for deployment and troubleshooting.

## Dispatch protection after cancellation

Whippet is a class B consumer. workspace-setup and qa-author are dispatched through the Server. The built-in Worker, MCP tasks and third-party Harnesses do not claim Corgi Outbound work or send execution.stop. Corgi authoring only accepts candidates and grants no tools or publishing rights.

- Work that was not sent and can be shown not to have been accepted is cancelled directly. Once it may have arrived, the Run lock, original operation key and lease version block old results. Cancellation, timeout, revocation and a remote cancelled state all keep the original dispatch, and a late success is not applied. If the original source version or subproject does not match, it does not switch to the new endpoint.
- dispatch_attempts.progress.corgi uses the existing JSONB. cancelIntent records the request, cancelLookup means that the next step is a lookup, cancelAccepted records the reply, and a2aState stores the upstream state. The intent to look up is saved before cancel is sent. SSE only triggers queries. Without a taskId it uses recovery/v1 and the original messageId, and goes to manual handling if still unknown at the time limit.
- binding comes from a separate claim record checked by an administrator, and is kept apart from the verified executor. A normal cancellation has no completion receipt, so the current SDK alone cannot provide a trusted execution identity. stop records the time of the check. See reason and agent_audit for problems. Records are only written when the state or evidence changes, to avoid repeated writes from polling.
- Process exit, slot release and business reconciliation are judged separately. Complete evidence moves to the reconciling phase while the dispatch stays cancelling. corgi_capacity keeps blocking the same source and subproject. Role assignment and new routes also check open dispatches of the same role in the workspace, and access can still be revoked. It is closed only after each item is reconciled, and the original Run cannot be repeated. New work must still pass the current authorization and input checks.
