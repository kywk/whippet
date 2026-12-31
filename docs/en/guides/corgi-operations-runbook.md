# Set up a Corgi v2 parent project and workspace subprojects

English | [繁體中文](../../guides/corgi-operations-runbook.md)

## Switch to Corgi Go SDK v0.1.0

1. Deployments without Corgi can skip the Gateway steps. For others, first confirm that the Gateway matches the agentId contract of `1f1e4f76`, and keep the previous Server and Gateway images and settings.
2. Pause new dispatches and let the original service finish its lookups. Check every open dispatch, stop hold and subproject creation. If a result is unknown, look it up with the original messageId or externalProjectId first. Do not switch or resend until everything is reconciled.
3. Check the actual Project ID, Gateway prefix, TLS and key scope. List approved aliases in targets. Leave it empty only to allow all, and do not enter an asterisk. nodeId keeps its name in the existing database and reconciliation JSON, and its value matches the upstream agentId.
4. Switch the Server and Gateway together. First diagnose the parent project and check the subprojects, then verify receipts, cancellation and stop checks with synthetic tasks. Resume intake after they pass. The SDK does not resend automatically if the connection breaks during creation. Look it up first, and if it must still be created, use the original key and content.
5. If verification fails, keep intake stopped and finish reconciliation with the version that created the tasks. When no work is in progress, restore the images and settings as a pair and repeat the checks. The original Run must not be repeated.


Sites without Corgi can use direct models or external agents. Before upgrading, close old dispatches, keep the workspace mapping and a database backup, and update the Server and Web app together.

## Switch to Corgi 4d7acc01

1. Operations and site administrators first agree on the times and time zone for stopping, rebuilding and resuming. After stopping, wait for running tasks to end, use the [reconciliation query](#cancellation-and-manual-reconciliation) to confirm that no dispatch is open, finish business reconciliation and take a backup. After the rebuild, old tasks can no longer be looked up in the Gateway.
2. Corgi operations clears and rebuilds the **Corgi database**. The Whippet database keeps its history. Get the new Workspace, parent project, subproject and Agent IDs, and issue new consumer API Keys and upstream Agent credentials. Other services that receive Webhooks must recreate their subscriptions and update the signing key. Whippet does not subscribe to Webhooks.
3. Old taskIds only remain for tracing history. Clear external discovery caches and ETags. Whippet looks up directly every time and stores no ETag. For each workspace, compare the source, parent project, external ID and actual subproject ID in `corgi_links`. An existing mapping is not rebound by changing the Key or checking again. Changing the source endpoint, parent project or Access Client may return 409 `corgi_mapping_impact`. If there are old mappings, operations and the database administrator must first test the rebinding in an isolated copy. Keep intake stopped until then, and do not delete history or archive subprojects instead of rebinding.
4. The Corgi administrator publishes the aliases again and sets task and cost budgets. A priced Outbound Agent without a matching budget rejects work, and one scope must use one currency. `limitMicros` is one millionth of a currency unit, sent as a decimal string. 100 US dollars is `"100000000"`. Confirm the accounting unit from the originally approved amount, and check whether TWD is in dollars or cents. Do not derive it from old settled or reserved amounts. Daily and monthly budgets renew automatically in UTC. `shadow` only observes, and `hard` blocks tasks over the budget.
5. Follow the steps below to check the parent project, JWKS, and the subproject and both aliases of every workspace. Resume at the agreed time only after everything passes.

## Prepare the connection

Keep the deployment prefix in the Gateway URL, and leave out `/v1`, which the SDK adds. From the Server container, check DNS, the connection and the certificate host name. Mount a private CA as described in the [deployment guide](../../../deploy/README.md#gateway-with-a-lab-ca), or use the [Lab Masa settings](../../../deploy/lab-masa/README.md). The TLS trust root verifies the Gateway, and the JWKS verifies task receipts.

## Site administrator

1. Ask the Corgi administrator to publish `workspace-setup` and `qa-author` in the existing parent project, and to allow Agent discovery, creating and reading subprojects, sending, querying and cancelling over A2A, and JWKS. Permanent archiving needs separate remote authorization.
2. Under the site Agent sources, add Corgi and enter the HTTPS Gateway (for example `https://gateway.example.com/gw`), the parent project ID or slug, and the Workspace API Key. The Access Client ID is only for reference. Limit the workspaces and roles that can use it.
3. After saving, check the connection. If ListAgents fails, first check the prefix, TLS and key permissions. If an alias is missing, check whether it is published in the parent project. If JWKS fails, confirm that the Gateway provides an Ed25519 public key for signatures. The diagnosis does not change remote resources. When calling `POST /api/admin/agent-sources/{sourceId}/diagnose`, HTTP 200 is not enough. Confirm `ok=true` and that REST Discovery, both aliases and JWKS passed.

## Workspace administrator

After assigning a role to Corgi for the first time, wait for the subproject to be created in the background. Both roles share one subproject. Note the external ID and actual ID, ask the Corgi administrator to publish the required aliases in that subproject, then check again.

| Status shown | What to do |
| --- | --- |
| Creating | If the last response was lost, the system first looks up the external ID. Keep the original request and key settings. |
| Needs setup, Partially available | Only aliases with the status `available` are used. If an alias is `paused`, check the connection and check again after a direct address change is approved or the service recovers. If the status is unknown, check the Gateway version first. |
| Unavailable, Paused, No access | Check the subproject state, publishing and source grants. Check again after it recovers, and do not create another subproject. |
| Archived | Stop new dispatches and keep the original mapping for reconciliation. |

Removing an assignment or archiving a Whippet workspace does not archive the remote subproject. When all tasks are closed and the subproject is no longer needed, archive it permanently, check the ID and enter a reason. This cannot be undone. If the version conflicts, check again before deciding.

## Dispatch acceptance

Use `GET /api/workspaces/{id}/corgi-link` to check the source, actual subproject ID and aliases. To check again, POST JSON with a unique `requestId` to the same path plus `/reconcile`. If the result is unknown, keep the original request ID.

For `local_rejected`, check the local endpoint policy, card capabilities and input contract. `gateway_rejected` means that the Gateway rejected the request. A temporary `not_sent` is retried automatically with the original messageId.

Send one settings task and one authoring task, and record messageId and taskId. contextId may be empty for new tasks, and old values are kept. The Agent must return a single JSON `data` object with the receipt in Task metadata. For `receipt_keys_unavailable`, check the JWKS service and wait for the automatic retry. The task does not need to be sent again. For `receipt_invalid`, check the Gateway JWKS, signing key ID, task ID and digest of the raw output. If receipt/v1 is missing or cannot be verified, do not apply the result, and do not manually resend a dispatch with an unknown result.

A budget rejection may only show an A2A internal error, which does not prove that the budget is used up. Look up the original task first, and keep reconciling while the result is unknown. After confirming `TASK_STATE_REJECTED`, ask the administrator to check the budget, currency and amount. When the problem is solved, the user starts a new task. The original messageId only returns the rejected task.

See the [acceptance steps](../../guides/agent-gateway-integration.md) (Chinese) and the [admin API](../contracts/corgi-consumer-sdk-v2.md).

## Cancellation and manual reconciliation

stop/v1 needs at least Gateway 87243496. Before switching to 4d7acc01, complete the database rebuild described above. Update the Gateway, managed Outbound Worker, Whippet Server and Web app in this order, so that an old Server does not claim work at the same time. Whippet has no schema change here. Before upgrading, list cancelled dispatches closed by the old version, and allow new dispatches only after confirming that no processes or side effects remain. Old records are not reopened automatically.

1. Trace from the Run state and corgi.cancel_requested, corgi.stop_check and corgi.reconciliation_required in agent_audit. A successful cancel only means that the API answered. If the taskId is known, missing evidence, denied access, disconnects and time problems are looked up regularly, usually every 30 seconds or after a longer Retry-After. Reloading only reads the Whippet state. Check the Gateway trust root, original grants, time synchronization and supervisor reports. If IDs do not match, look at the original execution record. Do not copy an ID from the data being verified.
2. An authorized database operator uses the read-only query below. Do not export the full progress, keys or task input. Keep the basis for each check in a ticket, and handle all related work one by one.

```sql
SELECT d.workspace_id, a.run_id, d.source_id, d.source_version,
       a.progress #>> '{corgi,projectId}' AS project_id,
       a.corgi_operation_key AS message_id, a.remote_task_id AS task_id,
       a.progress #>> '{corgi,reason}' AS reason, a.progress #> '{corgi,stop}' AS stop
FROM dispatch_attempts a JOIN agent_dispatches d USING (run_id)
WHERE a.corgi_operation_key IS NOT NULL AND a.state <> 'closed';
```

3. Take attemptId and nodeId from the supervisor claim record only for a trusted local Outbound with a single claim that can be checked independently. The tool for the database operator is built in services/server with `go build -o ~/workspace/corgi-reconcile ./cmd/corgi-reconcile`. Provide a dedicated DATABASE_URL in an existing secure way and pass one JSON object on standard input. The fields below are examples. Replace them with values you have checked. ticket only contains the ticket number.

```json
{
  "action": "bind", "ticket": "OPS-123", "workspaceId": "<workspace UUID>",
  "runId": "<run UUID>", "sourceId": "<source UUID>", "sourceVersion": 1,
  "projectId": "<child>", "messageId": "<original message>", "taskId": "<original task>",
  "attemptId": "<supervisor attempt>", "nodeId": "<managed node>"
}
```

4. bind only accepts a remote task that is already cancelled. It then queues a lookup and cannot be overwritten. When you see corgi_release_pending, wait for the slot report. Only corgi_stop_confirmed can be closed. First check every child task, external operation, output and business idempotency. When all are resolved, keep the same IDs, change action to settle, and add `"childrenSettled": true, "effectsSettled": true, "resultsReviewed": true`. The tool records corgi.stop_bind and corgi.stop_settle with the database account and ticket. Closing frees the local capacity and the queue continues, but the original task is not sent again. Check authorization and the input version before starting a new operation.
5. Never assume that Direct or remote work, several attempts, missing evidence from an old version, unsupported reports, a changed source, missing trusted IDs or a conflicting late result is safe. If evidence is missing, ask the original Gateway and node administrators. On a conflict or wrong binding, keep it blocked and escalate. The tool cannot force a release, and changing the database to create evidence is not allowed. Before rolling back, stop dispatches and save the list of open work. Until reconciliation is done, do not let an old scheduler get this work.
