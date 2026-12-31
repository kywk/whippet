# HTTP 路由索引

[English](../docs/en/contracts/http-routes.md) | 繁體中文

Server 對外的完整路由與存取條件。欄位、狀態碼與行為見[平台契約](whippet-v1.md)和各專題契約，未寫明的欄位以處理函式與其測試為準。`services/server/internal/httpapi/routes_test.go` 會比對本檔與程式，新增或移除路由時一併更新。

| 存取條件 | 意義 |
| --- | --- |
| 公開 | 不需登入。設有 `WHIPPET_ADMIN_TOKEN` 時，登入另需管理 key |
| 已登入 | 任一有效 session，回應只含本人可見的資料 |
| 工作區成員 | 所屬工作區的 `qa`、`workspace_admin`，或全站管理角色 |
| 工作區管理 | 所屬工作區的 `workspace_admin`，或全站管理角色 |
| 全站管理角色 | `superadmin` 或 `site_admin` |
| Super Admin | 僅 `superadmin` |
| Manager Token | 節點 Bearer。只能存取派給自己的 Run 與瀏覽器 session |
| 接單端憑證 | 配對後發給單一執行個體的 Bearer |
| 檢視 Token | 部署端設定、限定工作區的 Bearer |
| 短效報告連結 | 網址內的授權碼，10 分鐘有效 |

以 `{id}` 指定的資源若不在呼叫者可見範圍，一律回 404。選用功能未啟用時，對應路由不註冊。

另有兩個 MCP 入口：`/mcp`（Agent Token）與預設關閉的 `/mcp/interactive/v1`（[使用者委派](external-ai-v1.md)）。`/api/admin/health` 供 Super Admin 讀取元件狀態。

## 登入、狀態與人員

| 路由 | 存取條件 |
| --- | --- |
| `POST /api/dev-login` | 公開 |
| `POST /api/dev-logout` | 公開 |
| `GET /api/me` | 已登入 |
| `GET /api/users` | 全站管理角色 |
| `PATCH /api/users/{userId}/role` | Super Admin |
| `GET /healthz` | 公開 |
| `GET /readyz` | 公開 |

## 全站管理

| 路由 | 存取條件 |
| --- | --- |
| `GET /api/admin/agent-policy` | 全站管理角色 |
| `PUT /api/admin/agent-policy` | Super Admin |
| `GET /api/admin/agent-sources` | 全站管理角色 |
| `POST /api/admin/agent-sources` | Super Admin |
| `GET /api/admin/agent-sources/{sourceId}` | 全站管理角色 |
| `PUT /api/admin/agent-sources/{sourceId}` | Super Admin |
| `POST /api/admin/agent-sources/{sourceId}/diagnose` | Super Admin |
| `GET /api/admin/agent-sources/{sourceId}/instances` | 全站管理角色 |
| `POST /api/admin/agent-sources/{sourceId}/instances/{instanceId}/revoke` | Super Admin |
| `POST /api/admin/agent-sources/{sourceId}/pairings` | Super Admin |
| `POST /api/admin/agent-sources/{sourceId}/probe` | Super Admin |
| `GET /api/admin/managers` | Super Admin |
| `GET /api/admin/managers/{resourceId}` | Super Admin |
| `POST /api/admin/managers/{resourceId}/actions/{action}` | Super Admin |
| `GET /api/admin/workspaces` | 全站管理角色 |
| `GET /api/admin/workspaces/{id}` | 全站管理角色 |
| `PATCH /api/admin/workspaces/{id}` | 全站管理角色 |
| `POST /api/admin/workspaces/{id}/archive` | 全站管理角色 |
| `POST /api/admin/workspaces/{id}/restore` | 全站管理角色 |

## 工作區

| 路由 | 存取條件 |
| --- | --- |
| `GET /api/workspaces` | 已登入 |
| `POST /api/workspaces` | 全站管理角色 |
| `GET /api/workspaces/{id}` | 工作區成員 |
| `PATCH /api/workspaces/{id}` | 工作區管理 |
| `GET /api/workspaces/{id}/archived-tests` | 工作區成員 |
| `GET /api/workspaces/{id}/catalog` | 工作區成員 |
| `GET /api/workspaces/{id}/conversation` | 工作區管理 |
| `GET /api/workspaces/{id}/interactive-approvals` | 工作區成員 |
| `POST /api/workspaces/{id}/interactive-approvals` | 工作區成員 |
| `GET /api/workspaces/{id}/interactive-reviews` | 工作區成員 |
| `GET /api/workspaces/{id}/interactive-reviews/{reviewId}` | 工作區成員 |
| `POST /api/workspaces/{id}/interactive-reviews/{reviewId}` | 工作區成員 |
| `POST /api/workspaces/{id}/interactive-reviews/{reviewId}/execution` | 工作區成員 |
| `GET /api/workspaces/{id}/members` | 工作區管理 |
| `PUT /api/workspaces/{id}/members/{userId}` | 工作區管理 |
| `GET /api/workspaces/{id}/message-requests/{key}` | 工作區成員 |
| `POST /api/workspaces/{id}/message-requests/{key}/cancel` | 工作區成員 |
| `GET /api/workspaces/{id}/message-requests/{key}/events` | 工作區成員 |
| `POST /api/workspaces/{id}/messages` | 工作區管理 |
| `GET /api/workspaces/{id}/proposals/{proposalId}` | 工作區管理 |
| `DELETE /api/workspaces/{id}/proposals/{proposalId}/test-accounts/{accountId}/credentials` | 工作區管理 |
| `PUT /api/workspaces/{id}/proposals/{proposalId}/test-accounts/{accountId}/credentials` | 工作區管理 |
| `POST /api/workspaces/{id}/proposals/{proposalId}/verify-login` | 工作區管理 |
| `POST /api/workspaces/{id}/proposals/{proposalId}/{action}` | 工作區管理 |
| `DELETE /api/workspaces/{id}/roles/{roleId}/credentials` | 工作區管理 |
| `PUT /api/workspaces/{id}/roles/{roleId}/credentials` | 工作區管理 |
| `GET /api/workspaces/{id}/run-activity` | 工作區成員 |
| `PATCH /api/workspaces/{id}/test-accounts/{accountId}` | 工作區管理 |
| `GET /api/workspaces/{id}/tests` | 工作區成員 |
| `POST /api/workspaces/{id}/tests` | 工作區成員 |

## 工作區 Agent 與 Corgi

| 路由 | 存取條件 |
| --- | --- |
| `GET /api/workspaces/{id}/agent-assignments` | 工作區成員 |
| `PUT /api/workspaces/{id}/agent-assignments` | 工作區管理 |
| `GET /api/workspaces/{id}/agent-credentials/{instanceId}` | 工作區管理 |
| `GET /api/workspaces/{id}/agent-execution/{instanceId}` | 工作區管理 |
| `PUT /api/workspaces/{id}/agent-execution/{instanceId}` | 工作區管理 |
| `POST /api/workspaces/{id}/agent-execution/{instanceId}/probe` | 工作區管理 |
| `GET /api/workspaces/{id}/agent-execution/{instanceId}/probe/{probeId}` | 工作區管理 |
| `GET /api/workspaces/{id}/agent-sources` | 工作區管理 |
| `POST /api/workspaces/{id}/agent-sources` | 工作區管理 |
| `GET /api/workspaces/{id}/agent-sources/{sourceId}` | 工作區管理 |
| `PUT /api/workspaces/{id}/agent-sources/{sourceId}` | 工作區管理 |
| `GET /api/workspaces/{id}/agent-sources/{sourceId}/instances` | 工作區管理 |
| `POST /api/workspaces/{id}/agent-sources/{sourceId}/instances/{instanceId}/revoke` | 工作區管理 |
| `POST /api/workspaces/{id}/agent-sources/{sourceId}/pairings` | 工作區管理 |
| `POST /api/workspaces/{id}/agent-sources/{sourceId}/probe` | 工作區管理 |
| `GET /api/workspaces/{id}/agent-tokens` | Super Admin |
| `POST /api/workspaces/{id}/agent-tokens` | Super Admin |
| `DELETE /api/workspaces/{id}/agent-tokens/{tokenId}` | Super Admin |
| `GET /api/workspaces/{id}/agent-tool-audit` | Super Admin |
| `GET /api/workspaces/{id}/browser-sessions` | 工作區管理 |
| `GET /api/workspaces/{id}/corgi-link` | 工作區成員 |
| `POST /api/workspaces/{id}/corgi-link/archive` | 工作區管理 |
| `POST /api/workspaces/{id}/corgi-link/reconcile` | 工作區管理 |

## 測試、編輯週期與發佈

| 路由 | 存取條件 |
| --- | --- |
| `GET /api/tests/{id}` | 工作區成員 |
| `POST /api/tests/{id}/archive` | 工作區成員 |
| `GET /api/tests/{id}/conversation` | 工作區成員 |
| `GET /api/tests/{id}/draft` | 工作區成員 |
| `PUT /api/tests/{id}/draft` | 工作區成員 |
| `POST /api/tests/{id}/draft/summary` | 工作區成員 |
| `POST /api/tests/{id}/draft/validate` | 工作區成員 |
| `GET /api/tests/{id}/editing-session` | 工作區成員 |
| `POST /api/tests/{id}/editing-session` | 工作區成員 |
| `GET /api/tests/{id}/editing-sessions/{sessionId}` | 工作區成員 |
| `GET /api/tests/{id}/editing-sessions/{sessionId}/custom-report` | 工作區成員 |
| `PUT /api/tests/{id}/editing-sessions/{sessionId}/custom-report` | 工作區成員 |
| `POST /api/tests/{id}/editing-sessions/{sessionId}/custom-report/adopt` | 工作區成員 |
| `POST /api/tests/{id}/editing-sessions/{sessionId}/custom-report/decision` | 工作區成員 |
| `POST /api/tests/{id}/editing-sessions/{sessionId}/custom-report/previews` | 工作區成員 |
| `GET /api/tests/{id}/editing-sessions/{sessionId}/custom-report/previews/{previewId}` | 工作區成員 |
| `POST /api/tests/{id}/editing-sessions/{sessionId}/discard` | 工作區成員 |
| `GET /api/tests/{id}/editing-sessions/{sessionId}/events` | 工作區成員 |
| `POST /api/tests/{id}/editing-sessions/{sessionId}/replace-with-new-test` | 工作區成員 |
| `POST /api/tests/{id}/editing-sessions/{sessionId}/similar-test` | 工作區成員 |
| `POST /api/tests/{id}/messages` | 工作區成員 |
| `PATCH /api/tests/{id}/metadata` | 工作區成員 |
| `GET /api/tests/{id}/plan` | 工作區成員 |
| `PUT /api/tests/{id}/plan` | 工作區成員 |
| `POST /api/tests/{id}/publish` | 工作區成員 |
| `GET /api/tests/{id}/runs` | 工作區成員 |
| `POST /api/tests/{id}/runs` | 工作區成員 |
| `GET /api/tests/{id}/versions` | 工作區成員 |
| `GET /api/tests/{id}/versions/{versionId}` | 工作區成員 |
| `GET /api/tests/{id}/versions/{versionId}/conversation` | 工作區成員 |

## Plan

| 路由 | 存取條件 |
| --- | --- |
| `POST /api/plans/{id}/cancel` | 工作區成員 |
| `POST /api/plans/{id}/confirm` | 工作區成員 |
| `POST /api/plans/{id}/publish` | 工作區成員 |
| `POST /api/plans/{id}/stages/{stageId}/continue` | 工作區成員 |
| `GET /api/plans/{id}/stages/{stageId}/retry` | 工作區成員 |
| `POST /api/plans/{id}/stages/{stageId}/retry` | 工作區成員 |
| `POST /api/plans/{id}/stages/{stageId}/split` | 工作區成員 |
| `GET /api/plans/{id}/summary` | 工作區成員 |
| `POST /api/plans/{id}/summary` | 工作區成員 |

## Run、報告與即時畫面

| 路由 | 存取條件 |
| --- | --- |
| `GET /api/browser-sessions/{sessionId}/leases/{leaseId}/live` | 工作區管理 |
| `GET /api/runs/{id}` | 工作區成員 |
| `GET /api/runs/{id}/artifacts` | 工作區成員 |
| `GET /api/runs/{id}/artifacts/{name...}` | 工作區成員 |
| `POST /api/runs/{id}/cancel` | 工作區成員 |
| `POST /api/runs/{id}/continue` | 工作區成員 |
| `GET /api/runs/{id}/evidence` | 工作區成員 |
| `GET /api/runs/{id}/live` | 工作區成員 |
| `GET /api/runs/{id}/report-view/{reportGrant}/{name...}` | 短效報告連結 |

## 唯讀檢視與複測

| 路由 | 存取條件 |
| --- | --- |
| `GET /api/inspections/workspaces/{workspaceId}/runs` | 檢視 Token |
| `POST /api/inspections/workspaces/{workspaceId}/runs` | 檢視 Token |
| `GET /api/inspections/workspaces/{workspaceId}/runs/{runId}` | 檢視 Token |
| `POST /api/inspections/workspaces/{workspaceId}/runs/{runId}/links` | 檢視 Token |
| `POST /api/retests/workspaces/{workspaceId}/runs` | 檢視 Token |
| `GET /api/retests/workspaces/{workspaceId}/runs/{runId}` | 檢視 Token |

## Manager

| 路由 | 存取條件 |
| --- | --- |
| `POST /api/manager/browser-sessions/{sessionId}/leases/{leaseId}/credentials/resolve` | Manager Token |
| `GET /api/manager/browser-sessions/{sessionId}/leases/{leaseId}/live` | Manager Token |
| `GET /api/manager/connect` | Manager Token |
| `POST /api/manager/runs/{id}/artifacts/{name...}` | Manager Token |
| `POST /api/manager/runs/{id}/attempts/{attemptId}/agent-gateway/{operation}` | Manager Token |
| `POST /api/manager/runs/{id}/attempts/{attemptId}/credentials/resolve` | Manager Token |
| `POST /api/manager/runs/{id}/attempts/{attemptId}/tools` | Manager Token |
| `GET /api/manager/runs/{id}/live` | Manager Token |

## 外部 Agent 接單

| 路由 | 存取條件 |
| --- | --- |
| `PUT /api/agent/v1/attempts/{id}/artifacts/{artifactId}` | 接單端憑證 |
| `POST /api/agent/v1/attempts/{id}/credentials` | 接單端憑證 |
| `POST /api/agent/v1/attempts/{id}/credentials/grant` | 接單端憑證 |
| `POST /api/agent/v1/attempts/{id}/heartbeat` | 接單端憑證 |
| `POST /api/agent/v1/attempts/{id}/release` | 接單端憑證 |
| `POST /api/agent/v1/attempts/{id}/submit` | 接單端憑證 |
| `POST /api/agent/v1/attempts/{id}/tool` | 接單端憑證 |
| `POST /api/agent/v1/check-in` | 接單端憑證 |
| `POST /api/agent/v1/claim` | 接單端憑證 |
| `POST /api/agent/v1/pair` | 一次性配對碼 |
| `POST /api/agent/v1/probes/{id}/result` | 接單端憑證 |
| `POST /api/agent/v1/reconcile` | 接單端憑證 |
| `POST /api/agent/v1/rotate` | 接單端憑證 |
