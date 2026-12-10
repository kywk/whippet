# Corgi 單軌串接介面契約 v1

本契約固定 Whippet 對接 Corgi 單軌（`../corgi` `7f273b2`）的資料庫增量、管理 API、消費端／節點端傳輸邊界與錯誤處理規則，供 Server、整合測試與維運手冊共用。[需求規格](../docs/requirements/corgi-single-track/spec.md) · [實作計畫](../docs/tracking/implementation.md#corgi-單軌串接與消費端治理)

---

## 一、Server 全域環境變數變更

| 變數 | 狀態 | 說明 |
| --- | --- | --- |
| `WHIPPET_AGENT_GATEWAY_URL` | 保留 | Corgi 根網址（含部署子路徑如 `/corgi`，不含 `/v1`） |
| `WHIPPET_AGENT_GATEWAY_NODE_ID` / `_NODE_TOKEN` | 保留 | 受管節點身分（`whippet.author`、`whippet.browser.verify`） |
| `WHIPPET_AGENT_GATEWAY_EXTERNAL_NODE_ID` / `_EXTERNAL_NODE_TOKEN` | 保留（選用） | 外部自管節點身分（`whippet.author.external`） |
| `WHIPPET_AGENT_GATEWAY_EXTERNAL_PROVIDER_ID` / `_EXTERNAL_MODEL_ID` | 啟用外部節點時必填 | 外部 Worker 在 `worker_pools` 宣告的 MCP AI Manager Provider 與模型，對應已發布外部 Agent 的綁定 |
| `WHIPPET_AGENT_GATEWAY_MANAGER_ID` | 保留 | 綁定的本機 Whippet Manager ID |
| `WHIPPET_AGENT_GATEWAY_MODEL_IDS` | 保留 | 受管節點宣告的 `ready_model_ids`（逗號分隔） |
| `WHIPPET_AGENT_GATEWAY_PROJECT_ID` | **移除** | 改由各 Workspace 在 DB 獨立設定 `corgiProjectId` |
| `WHIPPET_AGENT_GATEWAY_PROJECT_KEY` | **移除** | 改由各 Workspace 透過管理 API 寫入並由 `SecretVault` 加密保存 |
| `WHIPPET_AGENT_GATEWAY_MODEL_ROUTE` | **移除** | 移除 `node_direct`，受管節點固定走 `gateway` 路由 |
| `WHIPPET_AGENT_GATEWAY_DIRECT_MODELS` | **移除** | 不再於 Whippet Server 持有供應商直連綁定與憑證 |

---

## 二、資料庫遷移契約（`060_gateway_single_track.sql`）

遷移執行前必須先檢查：
- `SELECT count(*) FROM gateway_author_dispatches WHERE settled_at IS NULL` 必須為 `0`。
- `SELECT count(*) FROM gateway_browser_reservations WHERE settled_at IS NULL` 必須為 `0`。
- 若任一不為 `0`，以 `RAISE EXCEPTION` 中止遷移。

### 新增資料表 `workspace_gateway_configs`

| 欄位 | 型別 | 約束與說明 |
| --- | --- | --- |
| `workspace_id` | `UUID PRIMARY KEY` | `REFERENCES workspaces(id) ON DELETE CASCADE` |
| `corgi_workspace_id` | `TEXT NOT NULL` | Corgi Workspace ID（符合 `^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,127}$`） |
| `corgi_project_id` | `TEXT NOT NULL` | Corgi Project ID |
| `key_version` | `INTEGER NOT NULL DEFAULT 1` | 每次更新 Key 遞增 1，參與 AES-GCM AAD 與 Client 快取失效 |
| `key_nonce` | `BYTEA NOT NULL` | `SecretVault` AES-GCM nonce |
| `key_ciphertext` | `BYTEA NOT NULL` | `SecretVault` 加密後的 Corgi Project Key |
| `key_expires_at` | `TIMESTAMPTZ` | 選填，維運記錄的 Key 到期日 |
| `author_target_type` / `author_target_id` | `TEXT` | 兩欄同為 NULL 或同為非空；`type IN ('agent','group')` |
| `external_target_type` / `external_target_id` | `TEXT` | 同上 |
| `browser_target_type` / `browser_target_id` | `TEXT` | 同上 |
| `last_health_error_code` | `TEXT` | 最近一次治理／認證錯誤碼（成功時清空為 NULL） |
| `last_health_checked_at` | `TIMESTAMPTZ` | 最近一次健康檢查或錯誤更新時間 |
| `updated_at` | `TIMESTAMPTZ NOT NULL DEFAULT now()` | 最後更新時間 |

> `SecretVault` AAD 格式：`whippet:corgi-project-key:<workspace_id>:<corgi_workspace_id>:<corgi_project_id>:<key_version>`。

### 現有資料表增量

- **`gateway_author_dispatches`**：
  - 新增 `corgi_workspace_id TEXT NOT NULL DEFAULT ''`、`corgi_project_id TEXT NOT NULL DEFAULT ''`。
  - 新增 `target_type TEXT NOT NULL DEFAULT 'agent'`、`target_id TEXT NOT NULL DEFAULT ''`。
  - 新增 `assigned_agent_id TEXT`（Group 派工實際選中的成員 Agent ID）。
  - 新增 `last_gateway_status TEXT`、`last_reason_code TEXT`、`retry_after TIMESTAMPTZ`。
- **`gateway_browser_reservations`**：
  - 新增 `corgi_workspace_id TEXT NOT NULL DEFAULT ''`、`corgi_project_id TEXT NOT NULL DEFAULT ''`、`retry_after TIMESTAMPTZ`。
- **`workspaces`**：保留 `gateway_mode`（`legacy` / `draining` / `gateway`）；原有 `gateway_author_agent_id`、`gateway_external_agent_id`、`gateway_browser_agent_id` 遷移時清空（歷史查詢以 `workspace_gateway_configs` 為準）。

---

## 三、Whippet Super Admin 管理 API

路徑：`GET / PUT /api/admin/workspaces/{id}/agent-gateway`（僅 `superadmin` 可呼叫）。

### `GET` 成功回應（200）

```json
{
  "mode": "gateway",
  "corgiWorkspaceId": "whippet",
  "corgiProjectId": "whippet-ws-alpha",
  "keyConfigured": true,
  "keyVersion": 2,
  "keyExpiresAt": "2027-01-15T00:00:00Z",
  "authorTarget": { "type": "group", "id": "whippet-author-chain" },
  "externalTarget": { "type": "agent", "id": "whippet-external" },
  "browserTarget": { "type": "agent", "id": "whippet-browser-verify" },
  "lastHealthErrorCode": null,
  "lastHealthCheckedAt": "2026-12-10T08:00:00Z",
  "pendingTasks": 0,
  "pendingBrowserLeases": 0
}
```

### `PUT` 請求（首次啟用或完整更新）

```json
{
  "mode": "gateway",
  "corgiWorkspaceId": "whippet",
  "corgiProjectId": "whippet-ws-alpha",
  "projectKey": "gw_project_example_once",
  "keyExpiresAt": "2027-01-15T00:00:00Z",
  "authorTarget": { "type": "group", "id": "whippet-author-chain" },
  "externalTarget": { "type": "agent", "id": "whippet-external" },
  "browserTarget": { "type": "agent", "id": "whippet-browser-verify" }
}
```

### `PUT` 請求（免停機熱輪替 Key）

當 Workspace 已處於 `mode: "gateway"`，僅更新 Key（其餘欄位省略即沿用現值）：

```json
{
  "mode": "gateway",
  "projectKey": "gw_project_rotated_once",
  "keyExpiresAt": "2027-04-15T00:00:00Z"
}
```

### 驗證與拒絕規則

| 條件 | HTTP 回應 |
| --- | --- |
| `mode: "gateway"` 但 Server 未啟用 Gateway 節點組態 | `503`（`errGatewayUnavailable`） |
| 首次設為 `gateway` 缺少 `corgiWorkspaceId`、`corgiProjectId`、`projectKey` 或三個 target 皆空 | `400`（`ErrInvalid`） |
| `target.type` 非 `agent`／`group`，或同一 `(type, id)` 重複用於不同入口 | `400`（`ErrInvalid`） |
| 已有 `pendingTasks + pendingBrowserLeases > 0` 時嘗試變更 `corgiWorkspaceId` 或 `corgiProjectId` | `409`（`ErrConflict`） |
| 以（新或既有）Project Key 呼叫 Corgi `GET /v1/targets` 失敗（401／403／網路錯誤） | `503`（`errGatewayUnavailable`） |
| 任一指定 `target` 不存在於 Corgi `GET /v1/targets` 清單中（或 `publication_revision == 0`） | `404`（`ErrNotFound`） |
| 從 `gateway` 直接切 `legacy`（未先 `draining`），或 `draining` 下仍有在途計數切 `legacy` | `409`（`ErrConflict`） |

---

## 四、Corgi 消費端與節點端對接契約

### 消費端 HTTP 請求與回應對照

| 操作 | 方法與路徑 | Request Body | Response 形狀 |
| --- | --- | --- | --- |
| 探索目標 | `GET /v1/targets` | 無（禁止 query param） | `{"publication_revision": 4, "targets": [{"type":"agent","id":"..."},{"type":"group","id":"...","strategy":"ordered"}]}` |
| 提交任務 | `POST /v1/tasks` | `{"target":{"type":"agent"\|"group","id":"..."},"input":{"run_id":"..."},"idempotency_key":"<run_id>"}` | `202 {"task_id":"..."}` |
| 查詢任務 | `GET /v1/tasks/{id}` | 無 | `200 {"task": Task, "dispatch"?: DispatchTrace}` |
| 取消任務 | `POST /v1/tasks/{id}/cancel` | `{}` | `200 Task`（平鋪） |
| 取得資源租約 | `POST /v1/resources/leases` | `{"node_id":"...","idempotency_key":"<session_id>"}` | `201 ResourceLease` |
| 續期／釋放租約 | `POST /v1/resources/leases/{id}/renew`、`/release` | 同舊版 | `200 ResourceLease` |
| 核銷工具授權 | `POST /v1/tool-grants/{id}/consume` | `{"arguments":{"whippet_arguments_sha256":"..."}}` | `200 ToolGrant` |

> 所有消費端請求必帶 `Authorization: Bearer <workspace_project_key>` 與 `X-Gateway-User-ID: <actor_id>`。

### 節點端 Outbound Session 生命週期

1. 向 `POST /v1/nodes/{node_id}/register` 報到，宣告 `kind`、`model_route`、`capabilities`、`ready_model_ids`、`draining` 與資源能力（manifest v2、`text/plain`、`layered_load`）。受管節點使用 `manager/gateway`。外部節點使用 `worker/external`、單一 Project、容量 1，並宣告空的 `ready_model_ids` 與對應 Provider／模型的 `worker_pools`。
2. 向 `POST /v1/nodes/{node_id}/sessions` 送出協定版本與用戶端資訊。回應提供 `session_id`、心跳間隔與兩種傳輸路徑。優先使用 WebSocket `/stream`，代理回 `400`、`403`、`426` 或 `502` 時降級為 Long-Poll `/poll`。
3. 心跳以伺服器回傳間隔的一半送出，攜帶活躍 `leases` 與 `draining`。收到 `state` 時對帳 assignments，收到 `wake` 時由有容量的受管節點領件。外部節點於 MCP 接單時以指定任務 ID 領件，由最新 Session 狀態確認續租。
4. 節點載入固定的 v2 指示後，向 `POST /v1/nodes/{node_id}/attempts/{attempt_id}/agent-resources/loaded` 提交該 attempt 的載入收據，再交付工作。
5. `session_expired` 會重開 Session 並保留在途租約。`session_superseded` 由原 Session 結束，接手的程序繼續對帳。程序退出時以 `DELETE /v1/nodes/{node_id}/sessions/{session_id}` 關閉連線。

---

## 五、錯誤碼與退避處理矩陣

| Corgi HTTP / `error.code` | Whippet 行為 | 是否將未送出 Run 標為 `failed` |
| --- | --- | --- |
| `401 credential_suspended` | 寫入 `last_health_error_code='credential_suspended'`，設定 `retry_after = now() + 60s`，停止重試 | **否**（恢復後以原冪等鍵續送） |
| `401 unauthenticated` | 寫入 `last_health_error_code='unauthenticated'`，設定 `retry_after = now() + 60s`，發 warning log 等待熱輪替 | **否** |
| `403 project_suspended` | 寫入 `last_health_error_code='project_suspended'`，新送件設 `retry_after = now() + 60s`；既有任務持續 `Lookup` | **否** |
| `429 rate_limited` | 解析 `Retry-After` 標頭（預設至少 5s），寫入 `retry_after`，不影響其他 Workspace | **否** |
| `400 invalid_request`／`403 policy_denied`／`404 not_found`（首次送件前或首次送件） | 記錄 `last_reason_code`，立即結算該筆未受理 Run | **是**（僅限尚未受理的首次請求） |
| `5xx` 或網路逾時 | 指數退避（2s → 4s → 8s → 最大 30s），以相同冪等鍵與內容重送 | **否** |

Whippet 在排隊期間將最近的 `last_reason_code` 透過 Run API 的 `gatewayReasonCode` 欄位回傳。
