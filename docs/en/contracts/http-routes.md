# HTTP route index

English | [繁體中文](../../../contracts/http-routes.md)

All public Server routes and their access conditions. See the [platform contract](whippet-v1.md) and the topic contracts for fields, status codes and behavior. Where a field is not described, the handler and its tests decide. `services/server/internal/httpapi/routes_test.go` compares the Chinese version of this file with the code. Update both languages when you add or remove a route.

| Access condition | Meaning |
| --- | --- |
| Public | No sign-in needed. With `WHIPPET_ADMIN_TOKEN` set, sign-in also needs the admin key |
| Signed in | Any valid session. The response only contains data visible to the user |
| Workspace member | `qa` or `workspace_admin` of the workspace, or a site management role |
| Workspace administrator | `workspace_admin` of the workspace, or a site management role |
| Site management role | `superadmin` or `site_admin` |
| Super Admin | Only `superadmin` |
| Manager Token | Bearer of a node. Only accesses Runs and browser sessions dispatched to it |
| Agent credential | Bearer issued to a single instance after pairing |
| Inspection Token | Bearer set by the deployment and limited to a workspace |
| Short-lived report link | Authorization code in the URL, valid for 10 minutes |

If a resource given by `{id}` is not visible to the caller, it always returns 404. Routes of optional features are not registered while the feature is off.

There are also two MCP entry points: `/mcp` (Agent Token), and `/mcp/interactive/v1` ([user delegation](external-ai-v1.md)), which is off by default. Super Admins read component status at `/api/admin/health`.

## Sign-in, status and people

| Route | Access condition |
| --- | --- |
| `POST /api/dev-login` | Public |
| `POST /api/dev-logout` | Public |
| `GET /api/me` | Signed in |
| `GET /api/users` | Site management role |
| `PATCH /api/users/{userId}/role` | Super Admin |
| `GET /healthz` | Public |
| `GET /readyz` | Public |

## Site administration

| Route | Access condition |
| --- | --- |
| `GET /api/admin/agent-policy` | Site management role |
| `PUT /api/admin/agent-policy` | Super Admin |
| `GET /api/admin/agent-sources` | Site management role |
| `POST /api/admin/agent-sources` | Super Admin |
| `GET /api/admin/agent-sources/{sourceId}` | Site management role |
| `PUT /api/admin/agent-sources/{sourceId}` | Super Admin |
| `POST /api/admin/agent-sources/{sourceId}/diagnose` | Super Admin |
| `GET /api/admin/agent-sources/{sourceId}/instances` | Site management role |
| `POST /api/admin/agent-sources/{sourceId}/instances/{instanceId}/revoke` | Super Admin |
| `POST /api/admin/agent-sources/{sourceId}/pairings` | Super Admin |
| `POST /api/admin/agent-sources/{sourceId}/probe` | Super Admin |
| `GET /api/admin/managers` | Super Admin |
| `GET /api/admin/managers/{resourceId}` | Super Admin |
| `POST /api/admin/managers/{resourceId}/actions/{action}` | Super Admin |
| `GET /api/admin/workspaces` | Site management role |
| `GET /api/admin/workspaces/{id}` | Site management role |
| `PATCH /api/admin/workspaces/{id}` | Site management role |
| `POST /api/admin/workspaces/{id}/archive` | Site management role |
| `POST /api/admin/workspaces/{id}/restore` | Site management role |

## Workspaces

| Route | Access condition |
| --- | --- |
| `GET /api/workspaces` | Signed in |
| `POST /api/workspaces` | Site management role |
| `GET /api/workspaces/{id}` | Workspace member |
| `PATCH /api/workspaces/{id}` | Workspace administrator |
| `GET /api/workspaces/{id}/archived-tests` | Workspace member |
| `GET /api/workspaces/{id}/catalog` | Workspace member |
| `GET /api/workspaces/{id}/conversation` | Workspace administrator |
| `GET /api/workspaces/{id}/interactive-approvals` | Workspace member |
| `POST /api/workspaces/{id}/interactive-approvals` | Workspace member |
| `GET /api/workspaces/{id}/interactive-reviews` | Workspace member |
| `GET /api/workspaces/{id}/interactive-reviews/{reviewId}` | Workspace member |
| `POST /api/workspaces/{id}/interactive-reviews/{reviewId}` | Workspace member |
| `POST /api/workspaces/{id}/interactive-reviews/{reviewId}/execution` | Workspace member |
| `GET /api/workspaces/{id}/members` | Workspace administrator |
| `PUT /api/workspaces/{id}/members/{userId}` | Workspace administrator |
| `GET /api/workspaces/{id}/message-requests/{key}` | Workspace member |
| `POST /api/workspaces/{id}/message-requests/{key}/cancel` | Workspace member |
| `GET /api/workspaces/{id}/message-requests/{key}/events` | Workspace member |
| `POST /api/workspaces/{id}/messages` | Workspace administrator |
| `GET /api/workspaces/{id}/proposals/{proposalId}` | Workspace administrator |
| `DELETE /api/workspaces/{id}/proposals/{proposalId}/test-accounts/{accountId}/credentials` | Workspace administrator |
| `PUT /api/workspaces/{id}/proposals/{proposalId}/test-accounts/{accountId}/credentials` | Workspace administrator |
| `POST /api/workspaces/{id}/proposals/{proposalId}/verify-login` | Workspace administrator |
| `POST /api/workspaces/{id}/proposals/{proposalId}/{action}` | Workspace administrator |
| `DELETE /api/workspaces/{id}/roles/{roleId}/credentials` | Workspace administrator |
| `PUT /api/workspaces/{id}/roles/{roleId}/credentials` | Workspace administrator |
| `GET /api/workspaces/{id}/run-activity` | Workspace member |
| `PATCH /api/workspaces/{id}/test-accounts/{accountId}` | Workspace administrator |
| `GET /api/workspaces/{id}/tests` | Workspace member |
| `POST /api/workspaces/{id}/tests` | Workspace member |

## Workspace agents and Corgi

| Route | Access condition |
| --- | --- |
| `GET /api/workspaces/{id}/agent-assignments` | Workspace member |
| `PUT /api/workspaces/{id}/agent-assignments` | Workspace administrator |
| `GET /api/workspaces/{id}/agent-credentials/{instanceId}` | Workspace administrator |
| `GET /api/workspaces/{id}/agent-execution/{instanceId}` | Workspace administrator |
| `PUT /api/workspaces/{id}/agent-execution/{instanceId}` | Workspace administrator |
| `POST /api/workspaces/{id}/agent-execution/{instanceId}/probe` | Workspace administrator |
| `GET /api/workspaces/{id}/agent-execution/{instanceId}/probe/{probeId}` | Workspace administrator |
| `GET /api/workspaces/{id}/agent-sources` | Workspace administrator |
| `POST /api/workspaces/{id}/agent-sources` | Workspace administrator |
| `GET /api/workspaces/{id}/agent-sources/{sourceId}` | Workspace administrator |
| `PUT /api/workspaces/{id}/agent-sources/{sourceId}` | Workspace administrator |
| `GET /api/workspaces/{id}/agent-sources/{sourceId}/instances` | Workspace administrator |
| `POST /api/workspaces/{id}/agent-sources/{sourceId}/instances/{instanceId}/revoke` | Workspace administrator |
| `POST /api/workspaces/{id}/agent-sources/{sourceId}/pairings` | Workspace administrator |
| `POST /api/workspaces/{id}/agent-sources/{sourceId}/probe` | Workspace administrator |
| `GET /api/workspaces/{id}/agent-tokens` | Super Admin |
| `POST /api/workspaces/{id}/agent-tokens` | Super Admin |
| `DELETE /api/workspaces/{id}/agent-tokens/{tokenId}` | Super Admin |
| `GET /api/workspaces/{id}/agent-tool-audit` | Super Admin |
| `GET /api/workspaces/{id}/browser-sessions` | Workspace administrator |
| `GET /api/workspaces/{id}/corgi-link` | Workspace member |
| `POST /api/workspaces/{id}/corgi-link/archive` | Workspace administrator |
| `POST /api/workspaces/{id}/corgi-link/reconcile` | Workspace administrator |

## Tests, editing sessions and publishing

| Route | Access condition |
| --- | --- |
| `GET /api/tests/{id}` | Workspace member |
| `POST /api/tests/{id}/archive` | Workspace member |
| `GET /api/tests/{id}/conversation` | Workspace member |
| `GET /api/tests/{id}/draft` | Workspace member |
| `PUT /api/tests/{id}/draft` | Workspace member |
| `POST /api/tests/{id}/draft/summary` | Workspace member |
| `POST /api/tests/{id}/draft/validate` | Workspace member |
| `GET /api/tests/{id}/editing-session` | Workspace member |
| `POST /api/tests/{id}/editing-session` | Workspace member |
| `GET /api/tests/{id}/editing-sessions/{sessionId}` | Workspace member |
| `GET /api/tests/{id}/editing-sessions/{sessionId}/custom-report` | Workspace member |
| `PUT /api/tests/{id}/editing-sessions/{sessionId}/custom-report` | Workspace member |
| `POST /api/tests/{id}/editing-sessions/{sessionId}/custom-report/adopt` | Workspace member |
| `POST /api/tests/{id}/editing-sessions/{sessionId}/custom-report/decision` | Workspace member |
| `POST /api/tests/{id}/editing-sessions/{sessionId}/custom-report/previews` | Workspace member |
| `GET /api/tests/{id}/editing-sessions/{sessionId}/custom-report/previews/{previewId}` | Workspace member |
| `POST /api/tests/{id}/editing-sessions/{sessionId}/discard` | Workspace member |
| `GET /api/tests/{id}/editing-sessions/{sessionId}/events` | Workspace member |
| `POST /api/tests/{id}/editing-sessions/{sessionId}/replace-with-new-test` | Workspace member |
| `POST /api/tests/{id}/editing-sessions/{sessionId}/similar-test` | Workspace member |
| `POST /api/tests/{id}/messages` | Workspace member |
| `PATCH /api/tests/{id}/metadata` | Workspace member |
| `GET /api/tests/{id}/plan` | Workspace member |
| `PUT /api/tests/{id}/plan` | Workspace member |
| `POST /api/tests/{id}/publish` | Workspace member |
| `GET /api/tests/{id}/runs` | Workspace member |
| `POST /api/tests/{id}/runs` | Workspace member |
| `GET /api/tests/{id}/versions` | Workspace member |
| `GET /api/tests/{id}/versions/{versionId}` | Workspace member |
| `GET /api/tests/{id}/versions/{versionId}/conversation` | Workspace member |

## Plan

| Route | Access condition |
| --- | --- |
| `POST /api/plans/{id}/cancel` | Workspace member |
| `POST /api/plans/{id}/confirm` | Workspace member |
| `POST /api/plans/{id}/publish` | Workspace member |
| `POST /api/plans/{id}/stages/{stageId}/continue` | Workspace member |
| `GET /api/plans/{id}/stages/{stageId}/retry` | Workspace member |
| `POST /api/plans/{id}/stages/{stageId}/retry` | Workspace member |
| `POST /api/plans/{id}/stages/{stageId}/split` | Workspace member |
| `GET /api/plans/{id}/summary` | Workspace member |
| `POST /api/plans/{id}/summary` | Workspace member |

## Runs, reports and live view

| Route | Access condition |
| --- | --- |
| `GET /api/browser-sessions/{sessionId}/leases/{leaseId}/live` | Workspace administrator |
| `GET /api/runs/{id}` | Workspace member |
| `GET /api/runs/{id}/artifacts` | Workspace member |
| `GET /api/runs/{id}/artifacts/{name...}` | Workspace member |
| `POST /api/runs/{id}/cancel` | Workspace member |
| `POST /api/runs/{id}/continue` | Workspace member |
| `GET /api/runs/{id}/evidence` | Workspace member |
| `GET /api/runs/{id}/live` | Workspace member |
| `GET /api/runs/{id}/report-view/{reportGrant}/{name...}` | Short-lived report link |

## Read-only inspection and re-tests

| Route | Access condition |
| --- | --- |
| `GET /api/inspections/workspaces/{workspaceId}/runs` | Inspection Token |
| `POST /api/inspections/workspaces/{workspaceId}/runs` | Inspection Token |
| `GET /api/inspections/workspaces/{workspaceId}/runs/{runId}` | Inspection Token |
| `POST /api/inspections/workspaces/{workspaceId}/runs/{runId}/links` | Inspection Token |
| `POST /api/retests/workspaces/{workspaceId}/runs` | Inspection Token |
| `GET /api/retests/workspaces/{workspaceId}/runs/{runId}` | Inspection Token |

## Manager

| Route | Access condition |
| --- | --- |
| `POST /api/manager/browser-sessions/{sessionId}/leases/{leaseId}/credentials/resolve` | Manager Token |
| `GET /api/manager/browser-sessions/{sessionId}/leases/{leaseId}/live` | Manager Token |
| `GET /api/manager/connect` | Manager Token |
| `POST /api/manager/runs/{id}/artifacts/{name...}` | Manager Token |
| `POST /api/manager/runs/{id}/attempts/{attemptId}/agent-gateway/{operation}` | Manager Token |
| `POST /api/manager/runs/{id}/attempts/{attemptId}/credentials/resolve` | Manager Token |
| `POST /api/manager/runs/{id}/attempts/{attemptId}/tools` | Manager Token |
| `GET /api/manager/runs/{id}/live` | Manager Token |

## External agent tasks

| Route | Access condition |
| --- | --- |
| `PUT /api/agent/v1/attempts/{id}/artifacts/{artifactId}` | Agent credential |
| `POST /api/agent/v1/attempts/{id}/credentials` | Agent credential |
| `POST /api/agent/v1/attempts/{id}/credentials/grant` | Agent credential |
| `POST /api/agent/v1/attempts/{id}/heartbeat` | Agent credential |
| `POST /api/agent/v1/attempts/{id}/release` | Agent credential |
| `POST /api/agent/v1/attempts/{id}/submit` | Agent credential |
| `POST /api/agent/v1/attempts/{id}/tool` | Agent credential |
| `POST /api/agent/v1/check-in` | Agent credential |
| `POST /api/agent/v1/claim` | Agent credential |
| `POST /api/agent/v1/pair` | One-time pairing code |
| `POST /api/agent/v1/probes/{id}/result` | Agent credential |
| `POST /api/agent/v1/reconcile` | Agent credential |
| `POST /api/agent/v1/rotate` | Agent credential |
