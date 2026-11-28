# Agent Gateway HTTP v1

獨立服務與自治宿主共用此契約。Go module 為 `github.com/whippet/agent-gateway`，套件為 `gateway`。獨立服務入口為 `go run ./cmd/gateway`，預設監聽 `127.0.0.1:8080`。它以 `GATEWAY_DATABASE_URL` 連線至宿主管理的 PostgreSQL 並於啟動套用遷移，以 `GATEWAY_ADMIN_TOKEN` 初始化平台管理身分，以 `GATEWAY_ENCRYPTION_KEY`（base64 編碼的 32 bytes）保護模型憑證。重啟需保留資料庫與加密金鑰。自治宿主可呼叫 `gateway.Open(ctx, gateway.Config{DatabaseURL: dsn, AdminToken: token, EncryptionKey: key})`，掛載 `app.Handler()` 並在關閉時呼叫 `app.Close()`。兩個模式使用相同持久層。

## 通用格式與身分

路徑皆位於 `/v1`。有 JSON body 的請求使用 `Content-Type: application/json`。識別碼為 1–128 個 ASCII 字元，由英數起首，可含英數、點、底線、冒號及連字號。時間使用 UTC RFC 3339。錯誤形狀為 `{"error":{"code":"not_found","message":"Resource not found"}}`，自動化依 `code` 判定。列舉回應使用具名陣列，空清單為 `[]`。

| 身分 | 憑證／授權 |
| --- | --- |
| 消費端後端 | `Authorization: Bearer <project_key>` 取得 Project 及 Workspace 授權，`X-Gateway-User-ID` 傳遞宿主已驗證的使用者。每次請求都須有使用者。任務及外部資源租約限原使用者。 |
| 平台管理者 | Bootstrap Bearer 或管理 session。僅平台管理者可建立 Project、設定資源上限、管理節點及模型。 |
| Project 管理者 | 獨立的 `project_admin` Bearer，僅管理其 Project，且啟用政策不得超過平台上限。 |
| 執行節點 | `Authorization: Bearer <node_token>` 綁定唯一 node_id。其他節點或其他角色不能使用此憑證租用席位。 |
| 宿主內嵌 | `Config.Identity` 為 `gateway.IdentityProvider`，型別為 `func(*http.Request) (gateway.Identity, error)`。由宿主驗證後填入 `Role Role`、`ProjectID string`、`WorkspaceIDs []string`、`UserID string`。空身分表示本次未識別，錯誤回 401。節點使用獨立憑證。 |

失效、撤銷或缺少憑證回 401 `unauthenticated`。有效身分使用其他角色的入口回 403 `forbidden`。已驗證身分查詢其他使用者、Workspace、Project 或節點的資源回 404 `not_found`。啟用政策不允許的能力、工具或模型回 403 `policy_denied`。無效欄位回 400 `invalid_request`。冪等內容不符回 409 `idempotency_conflict`。狀態不符回 409 `invalid_state`。過期或版本錯誤回 409 `stale_lease`。

## 消費端

| 方法與路徑 | Body／參數 | 成功回應 |
| --- | --- | --- |
| `POST /tasks` | `workspace_id`, `capability`, `input` (JSON), `idempotency_key`, optional `tools` (string[]), `model_id`, `model_requests` (整數) | 202 `{"task_id":"…"}` |
| `GET /tasks/{id}` | | 200 Task |
| `POST /tasks/{id}/cancel` | 空 body 或 `{}` | 200 Task |
| `POST /tasks/{id}/resume` | `input` (JSON), `idempotency_key` | 202 `{"task_id":"…"}` |
| `GET /agents?workspace_id=…` | | 200 `{"agents":[Agent]}` |
| `POST /tool-grants/{id}/consume` | `arguments` (JSON) | 200 ToolGrant |

Task 包含 `task_id`, `project_id`, `workspace_id`, `user_id`, `capability`, `status`, `policy_version`, `created_at`, `updated_at`，以及適用時的 `reason_code`、`result_ref`、`attempt`。Attempt 包含 `attempt_id`, `node_id`, `lease_version`, `expires_at`。結果參照為消費端定義的識別碼。狀態為 `queued`, `running`, `waiting_input`, `cancelling`, `succeeded`, `failed`, `cancelled`。固定排隊原因包含 `no_eligible_node`, `capacity_exhausted`, `project_concurrency_exhausted`, `model_not_ready`, `model_budget_exhausted`。固定終止／等待原因包含 `cancelled`, `policy_revoked`, `lease_expired`, `execution_failed`, `input_required`。

Task 建立冪等範圍為 Project，續行為 Task。以相同使用者、Workspace、鍵及 JSON 內容重送，回原 task_id。工具順序與 JSON 物件鍵順序無關。等待輸入時已回收原席位，續行會排入新 attempt。每次實際執行以 `attempt_id` 與 `lease_version` 辨識。只有 task owner 可讀結果參照。

Agent 包含 `node_id`, `name`, `kind` (`manager` 或 `worker`), `mode` (`managed` 或 `self_managed`), `pool_id`, `capabilities` (string[]), `ready_model_ids` (string[]), `status` (`online`, `busy`, `draining`, `offline`), `available_slots`, `last_heartbeat_at`（未報到時為 null）。一般查詢只回授權池內的節點，能力與模型就緒依 Project 政策投影。

節點的 `available_slots` 同時受節點、實體資源池（如果設有上限）和 Project 席位限制。原本可接單的節點在池滿時顯示 `busy` 及零個可用席位。同池節點呈現的是共同餘額下各自可用的席位。排隊任務有符合資格的節點且受實體席位阻擋時回 `capacity_exhausted`。

```http
POST /v1/tasks
Authorization: Bearer gw_project_example
X-Gateway-User-ID: user-1
Content-Type: application/json

{"workspace_id":"qa","capability":"summarize","input":{"text":"example"},"tools":["records.read"],"idempotency_key":"order-1"}
```

202 `{"task_id":"task-…"}`。以同一 key 提交其他 Project 的 Workspace 回 404。以同一 Project 的 key 替換使用者讀取此任務回 404。以同一使用者及冪等鍵修改輸入回 409。任務有模型時同時指定 `model_id` 與正整數 `model_requests`。任務缺可用模式時保留排隊。

## 節點與租約

管理者先於 `POST /admin/nodes` 建立節點並交付專用 token。所有方法皆為 POST，路徑以 `/nodes/{node_id}` 開頭。

| 後綴 | JSON body | 成功回應 |
| --- | --- | --- |
| `/register` | `capabilities` (string[]), `ready_model_ids` (string[]), optional `draining` (bool) | 200 NodeHeartbeat |
| `/heartbeat` | optional `draining`, `ready_model_ids`, `leases` (array of `{attempt_id,lease_version}`) | 200 NodeHeartbeat |
| `/claim` | `request_id` (穩定的冪等識別碼), optional `task_id` | 200 `{"assignment":Assignment}` 或 204 |
| `/attempts/{attempt_id}/tool-grants` | `lease_version`, `call_id`, `tool_id`, `arguments` (JSON) | 200 ToolGrant |
| `/attempts/{attempt_id}/model` | `lease_version`, `request_id`, `request` (OpenAI-compatible Chat Completions JSON；Gateway 決定 model 且只支援非串流) | 200 供應商的 JSON 回應 |
| `/attempts/{attempt_id}/finish` | `lease_version`, `status` (`succeeded`, `failed`, `waiting_input`, `cancelled`), `reclaimed` (須為 true), optional `result_ref` | 200 Task |

NodeHeartbeat 為 `{"agent":Agent,"assignments":[Assignment],"heartbeat_interval_seconds":10,"lease_ttl_seconds":30}`，間隔以伺服器實際回傳為準。Assignment 包含 `task_id`, `attempt_id`, `lease_version`, `expires_at`, `project_id`, `workspace_id`, `user_id`, `capability`, `input`, `background`, `tools`, `policy_version`, `cancel_requested`，及適用時的 `reason_code`, `resume_input`, `prior_result_ref`, `model_id`, `model_requests`。節點以 attempt ID 保存本地執行／回收狀態並對帳。`register` 與 `heartbeat` 會回傳未回收的 assignment。需續租時送回目前正在管理的 leases。取消、授權撤銷或逾時後，Heartbeat 的該筆 assignment 指示 `cancel_requested:true`，並僅帶回對帳所需的身分與租約欄位。節點應停止工作及釋放程序後，以原 attempt/version 回 `cancelled`、`reclaimed:true`。

省略 `task_id` 時，Gateway 依入列順序挑選符合 Workspace、政策、能力、模型就緒、模型請求額度及實體／Project 席位的任務。資源池須同時符合提交快照與現行政策。指定 `task_id` 時，候選限該任務，套用相同的授權、就緒與席位檢查。宿主後端驗證其呼叫者與 Workspace，依該身分可領的隊列選擇候選，再以自己的節點憑證接單。指定任務不可派、超出節點範圍或無法查到時都回 204。節點憑證由宿主後端保管，MCP token 由宿主驗證。

```json
{"request_id":"host-claim-1","task_id":"task-example"}
```

同一節點的 `request_id` 綁定首次有效請求所指定的 `task_id` 或省略模式。收到 204 後可用相同參數再次輪詢。換成其他 `task_id`、新增或移除 `task_id` 都回 409 `idempotency_conflict`。已成功接單的相同請求在租約有效期間回原 assignment，租約結束後回 409 `stale_lease`。

遷移 `003` 將既有接單收據保留為省略 `task_id` 的模式。同一資料庫上的 Gateway 實例一起升級後即可使用指定接單。

重連及心跳維持原 lease_version。過期結果拒絕，該席位只能以原已指派節點及租約確認回收。相同 finish 重送可拿原回應。節點只在停止工作及回收資源後回報終態，取消中的租約只接受取消確認。

ToolGrant 包含 `grant_id`, `project_id`, `workspace_id`, `user_id`, `task_id`, `attempt_id`, `tool_id`, `expires_at`。同一 attempt 及 call_id 配相同工具與參數時回原 grant，內容不同回 409。已撤權、已取消、租約過期或尚未授權的工具不簽發。節點依其部署設定選擇受信任的工具執行端，工作輸入不提供工具回呼網址。領域後端使用自己的 Project key 與受信任的使用者身分，送相同 arguments 至 consume，並核對回傳的工具及領域權限後執行。Grant 單次消費，重用回 409 `invalid_state`。Gateway 只保存參數摘要，領域後端負責其寫入冪等。

```json
{"lease_version":1,"call_id":"read-1","tool_id":"records.read","arguments":{"record_id":"synthetic-1"}}
```

上述請求在該 attempt 快照及現行政策皆允許 `records.read` 時回 200。改為未授權的 `records.write` 回 403，使用新 attempt 的版本替舊 attempt 提交結果回 409。模型請求由 Gateway 使用設定的憑證送出；每次實際放行最多佔一個額度，同 request_id 不重送供應商。達上限回 409 `model_budget_exhausted`。只有宣告模型就緒的 managed 節點可接需要 Gateway 計量的任務。

模型額度單位是一次供應商請求。每個 attempt 預留 `model_requests`，已放行的請求包含供應商失敗，皆在回收時結算一次並釋放未使用的預留。供應商失敗回 502 `model_provider_failed`，進行中相同請求回 409 `model_request_pending`。模型設定更新以新版本提供給後續 attempt，現有該模型 attempt 走取消與回收。模型請求支援單一非串流 completion 與 function tool 宣告，工具實際執行走授權流程。

## 外部資源租約

消費端可為領域程序占用相同的實體席位。路徑以 `/resources/leases` 開頭。每筆回傳 `lease_id`, `project_id`, `workspace_id`, `user_id`, `node_id`, `lease_version`, `status` (`active`, `cancelling`, `released`), `expires_at`。

| 方法與後綴 | Body | 成功回應 |
| --- | --- | --- |
| POST 集合 | `workspace_id`, `node_id`, `idempotency_key` | 201 Lease |
| GET `/{id}` | | 200 Lease |
| POST `/{id}/renew` | `lease_version` | 200 Lease |
| POST `/{id}/release` | `lease_version`, `reclaimed:true` | 200 Lease |

節點資格依 Project 授權池、節點授權與健康狀態檢查，也計入 Project 併行額度。無席位回 409 `capacity_exhausted`。過期先標記 cancelling，宿主須確認領域程序回收後才釋出。

## 管理登入與設定

同源瀏覽器可用 `POST /admin/session` 與 `{"admin_token":"…" }` 登入。回 200 `{"role":"platform_admin"}` 與 HttpOnly、SameSite=Strict 的 `gateway_admin_session` cookie（HTTPS 下加 Secure），session 存續 8 小時。可設定 `GATEWAY_ADMIN_ORIGIN` 為可信管理頁 origin。GET 同路徑確認登入，DELETE 登出回 204。管理 cookie 只供管理路徑。CLI 及宿主後端可使用管理 Bearer。

管理路徑皆以 `/admin` 開頭。

| 方法與後綴 | Body／參數 | 成功回應 |
| --- | --- | --- |
| GET `/projects` | | 200 `{"projects":[Project]}` |
| POST `/projects` | `id`, `name`, optional `background`, `limits`, `policy` | 201 Project |
| GET `/projects/{project_id}` | | 200 Project |
| PATCH `/projects/{project_id}` | optional `name`, `background` | 200 Project |
| GET `/projects/{project_id}/workspaces` | | 200 `{"workspaces":[Workspace]}` |
| PUT `/projects/{project_id}/workspaces/{workspace_id}` | `name`, `enabled` | 200 Workspace |
| PUT `/projects/{project_id}/policy` | `expected_version`, `policy`, optional `limits` (平台管理專用) | 200 Project |
| GET/POST `/projects/{project_id}/keys` | POST `name`, optional `role` (`project` default／`project_admin`), `workspace_ids` | 200 `{"keys":[Key]}`／201 `{"key":Key,"token":"…"}` |
| POST `/projects/{project_id}/keys/{key_id}/rotate` | 空 body 或 `{}` | 201 `{"key":Key,"token":"…"}` |
| DELETE `/projects/{project_id}/keys/{key_id}` | | 204 |
| GET `/projects/{project_id}/models` | | 200 `{"models":[Model]}` |
| PUT `/projects/{project_id}/models/{model_id}` | `name`, `endpoint` (Chat Completions URL), `model` (供應商名稱), `enabled`, optional `credential` (更新時省略則沿用，空字串清除) | 200 Model |
| GET `/nodes` | | 200 `{"nodes":[Node]}` |
| POST `/nodes` | `id`, `name`, `kind`, `mode`, `pool_id`, `capacity` (正整數), `project_ids` | 201 `{"node":Node,"token":"…"}` |
| PUT `/nodes/{node_id}` | `name`, `kind`, `mode`, `pool_id`, `capacity`, `project_ids`, optional `enabled` | 200 Node |
| GET `/resource-pools/{pool_id}` | 平台管理專用 | 200 ResourcePool |
| PUT `/resource-pools/{pool_id}` | `{"capacity":1}`，平台管理專用 | 200 ResourcePool |
| GET `/tasks?project_id=…` | Project 篩選可省略 | 200 `{"tasks":[Task]}`，結果參照由原使用者查詢 |
| GET `/audit?project_id=…&after_id=…&limit=…` | 游標為前頁最後一筆的數字 ID，limit 預設 50、上限 200 | 200 `{"events":[AuditEvent]}` |

Project 為 `{id,name,background,policy_version,limits,policy,model_requests_used,model_requests_reserved}`。Policy 與 limits 的共用形狀如下。預設空陣列／零，`max_concurrency:0` 暫停派工。每個 allowlist 精確比對識別碼。`expected_version` 落後回 409 `version_conflict`。只有平台管理者可給 Project 管理角色。Project 管理者可管理自己名下的 consumer keys，使用範圍必須在已分配 Workspace 內。

```json
{
  "workspace_ids": ["qa"],
  "capabilities": ["summarize"],
  "tools": ["records.read"],
  "resource_pools": ["shared"],
  "model_ids": ["assistant"],
  "max_concurrency": 1,
  "model_request_budget": 40
}
```

Workspace 為 `{id,project_id,name,enabled}`，不同 Project 可使用同一 ID。Key 為 `{id,project_id,name,role,workspace_ids,created_at,revoked_at}`，revoked_at 可為 null。輪替發新 key，舊 key 於撤銷前可並行使用。模型 Model 為 `{id,project_id,name,endpoint,model,enabled,credential_configured,version}`。Node 包含 Agent 欄位，加上 `capacity`, `project_ids`, `enabled`。AuditEvent 為 `{id,at,action,outcome,project_id?,workspace_id?,user_id?,task_id?,attempt_id?,node_id?,tool_id?,policy_version?}`，省略無關欄位。稽核僅保存範圍識別碼與結果碼。

### 實體資源池上限

ResourcePool 為 `{pool_id,capacity,occupied_slots,available_slots}`。未設定上限的池回 `capacity:null` 和 `available_slots:null`，節點與 Project 各自的限制照常生效。PUT 接受非負整數，零代表暫停新保留，`{"capacity":null}` 恢復預設。容量調降可使 `occupied_slots` 高於上限，此時 `available_slots` 為零，既有保留繼續對帳。

共用一組實體資源的節點各自使用獨立的 node token，並配置相同的 `pool_id`。Gateway 在同一交易檢查與保留節點、Project、資源池席位。不同 Project 的任務與外部租約各占池內一席。開始取消、租約逾時或調整節點歸屬時，席位仍計入保留當時的池，直到原執行端確認回收。資料庫升級時，既有保留以當時的節點池歸屬納入計算。

同一資料庫上的 Gateway 實例一起升級至遷移 `002` 後，再設定共用上限。節點持續使用原有 v1 登錄、接單及回收介面。
