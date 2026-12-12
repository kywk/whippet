# Corgi 單軌串接介面契約 v1

本契約固定 Whippet 對接 Corgi 單軌（`../corgi` `7f273b2`）的資料儲存、管理 API、消費端／節點端傳輸邊界與錯誤處理規則，供 Server、整合測試與維運手冊共用。[需求規格](../docs/requirements/corgi-single-track/spec.md) · [實作計畫](../docs/tracking/implementation.md#corgi-單軌串接與消費端治理)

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

---

## 資料儲存

資料表與約束以 Flyway baseline `V1__schema.sql` 為準。Project Key 以 SecretVault 加密，AAD 綁定 Workspace、Corgi Workspace、Project 及 Key 版本。輪替遞增版本並使快取失效。

## 三、Whippet Super Admin 管理 API

路徑：`GET / PUT /api/admin/workspaces/{id}/agent-gateway`（僅 `superadmin` 可呼叫）。

### `GET` 成功回應（200）

```json
{
  "corgiWorkspaceId": "whippet",
  "corgiProjectId": "whippet-ws-alpha",
  "keyConfigured": true,
  "keyVersion": 2,
  "keyExpiresAt": "2027-01-15T00:00:00Z",
  "authorTarget": { "type": "group", "id": "whippet-author-chain" },
  "externalTarget": { "type": "agent", "id": "whippet-external" },
  "browserTarget": { "type": "agent", "id": "whippet-browser-verify" },
  "lastHealthErrorCode": null,
  "lastHealthCheckedAt": "2026-12-10T08:00:00Z"
}
```

### `PUT` 請求（首次啟用或完整更新）

```json
{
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

Workspace 已完成設定時，僅更新 Key（其餘欄位省略即沿用現值）：

```json
{
  "projectKey": "gw_project_rotated_once",
  "keyExpiresAt": "2027-04-15T00:00:00Z"
}
```

### 驗證與拒絕規則

| 條件 | HTTP 回應 |
| --- | --- |
| Server 未啟用 Gateway 節點組態 | `503`（`errGatewayUnavailable`） |
| 首次設定 缺少 `corgiWorkspaceId`、`corgiProjectId`、`projectKey` 或三個 target 皆空 | `400`（`ErrInvalid`） |
| `target.type` 非 `agent`／`group`，或同一 `(type, id)` 重複用於不同入口 | `400`（`ErrInvalid`） |
| 有未結清的工作或租約 時嘗試變更 `corgiWorkspaceId` 或 `corgiProjectId` | `409`（`ErrConflict`） |
| 以（新或既有）Project Key 呼叫 Corgi `GET /v1/targets` 失敗（401／403／網路錯誤） | `503`（`errGatewayUnavailable`） |
| 任一指定 `target` 不存在於 Corgi `GET /v1/targets` 清單中（或 `publication_revision == 0`） | `404`（`ErrNotFound`） |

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
| 續期／釋放租約 | `POST /v1/resources/leases/{id}/renew`、`/release` | 依租約 ID 操作 | `200 ResourceLease` |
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

### 派送中斷與對帳

Whippet 在送件前持久化次數，原始送件加上最多兩次同鍵重試。預設退避 1、2 秒，各加最多 250 毫秒抖動。依供應商較長的 Retry-After 等待。401、403 暫停該鍵版本的派送，重新設定 Project Key 後才有資格再試。明確的永久拒絕直接結束。已開始送件而回覆不明時，不另建 Run 或換鍵。取得 task ID 後以該 ID 持續對帳，核對 Workspace、Project、使用者、Agent、attempt、Node 和 lease version。

Worker 成功回條與 Corgi 終態分別保存。已取消的 task 即使有成功產物仍為取消。只有原租約明確回報 `lease_expired` 且無本機停止要求，才可進入人工重驗判定。Worker 回收、結果或必要產物未確認時不得釋放名額。
