# Whippet 與 Corgi 消費端 SDK 契約 v2

> 這是舊 CS 草案。開工請改用 [AA 版本](agent-access-v1.md)。

**狀態為提案，尚未切換。** v2 是 Whippet 整合契約版本。線上協定採 A2A 1.0 HTTP+JSON、Corgi HTTP v1 與既有節點 Session。本文以 Corgi `06fd495` 的實作為查核基準，Whippet 舊行為見[單軌契約 v1](corgi-single-track-v1.md)。範圍見[遷移規格](../docs/requirements/corgi-consumer-sdk/spec.md)，[管理 API 與儲存結構](../docs/architecture/corgi-consumer-sdk.md)另列。

## 介面邊界與 SDK 缺口

| 用途 | Corgi 現況 | v2 接法與缺口 |
| --- | --- | --- |
| 探索 | Go 模組 `github.com/whippet/corgi/sdks/go` 有 `ListAgents`、`Agent(alias)`、`FromCardURL`、`DiscoverCard` | `GET /v1/agents` 的 `items[].alias`、`card_url` 與 `next_cursor` 只供找到發布入口。目錄未提供舊 target 類型、成員清單、路由、principal 或完整業務 Schema。按發布別名配置並核准輸入輸出。 |
| 送件、查詢、取消 | `AgentClient.SendMessage`、`GetTask`、`CancelTask` 回傳 `*Task` | 使用 SDK 的非同步送件與主動查詢。A2A Task 沒有舊版 dispatch、attempt、user_id 或 result_ref 可供驗證。節點歸屬另由 Assignment 確認。 |
| 工具核銷、瀏覽器席位 | Gateway 有下述 HTTP v1 端點，該版 Go 消費端 SDK 未提供對應方法 | 須由 Corgi 官方 SDK 補齊有型別的核銷、預約、查詢、續租與釋放能力，缺少時阻擋切換，Whippet 不自行補 HTTP 用戶端。此處只定義線上格式，未宣稱 SDK 已實作。 |
| 節點 | Node Token、Session、領件、回報載入、工具授權與 finish 屬節點協定 | 保留獨立節點端，補讀 `output_required` 並支援 `output`。消費端 SDK 不持有 Node Token。 |

所有路徑均保留部署前綴。使用已信任的 Gateway 與核准的名片來源，核對 `supportedInterfaces[]` 的 `protocolBinding=HTTP+JSON`、`protocolVersion=1.0` 及 `url`。禁止將 Bearer 轉送至未核准來源。下文以該介面 URL 為 A2A 基底，例如 `/agents/whippet-author/http`。HTTP v1 端點從 Gateway 根路徑解析。

## 主體與歸屬

**現況。** 消費端只送 `Authorization: Bearer <token>`。Corgi 依憑證解析 Workspace、Project、consumer 與 principal。Project Key 對應服務主體，同一 lineage 輪替後沿用主體。OAuth 服務與委派主體各自有授權範圍。`X-Gateway-User-ID` 無法指定主體。Assignment、ToolGrant 與 ResourceLease 的 `user_id` 是 Corgi principal ID。

**提案。** 本期只使用 Project Key。Whippet 以原登入者 Actor ID 驗證本地 Workspace、Run 與工具權限。另以經驗證的服務身分查詢取得預期 Corgi principal ID，與 Workspace、Project、憑證 lineage、發布別名一起固定。現行 SDK 的目錄與 Task 均無法查得該 ID，需由 Corgi 提供可信綁定資料或補查詢能力。缺值或不符時停止交付，不從第一筆未核對的領件推定身分。共享服務金鑰也必須逐 Run 驗證本地歸屬。查詢、取消、核銷及租約對帳沿用原授權範圍，禁止改用另一把無關金鑰接管。

### CS-01 待新增的可信身分來源

建議由 Corgi 提供 `GET /v1/consumers/self` 與 Go SDK `CurrentConsumer(ctx)`。此路徑及方法為新提案，須在 Corgi 契約確認後才能實作。以本次 Project Key 驗證，只回本身的 `workspace_id`、`project_id`、`consumer_id`（Key 譜系）與 `principal_id`，忽略外部指定身分，不接受代查參數，不回金鑰。無效憑證、停權及範圍不符均拒絕。不得從 Key 字串推算主體。

設定與輪替時先經 SDK 查驗，核對預期範圍，保存受驗證的綁定。必須驗證同譜系輪替前後主體不變、不同譜系不得接手在途工作。若科基已有等價可信介面，CS-01 直接記錄實際名稱及驗證結果，省略新增端點。

## 送件與追蹤

以同一別名送出 `POST /message:send`，帶 `A2A-Version: 1.0`、`Content-Type: application/a2a+json` 與 `Accept: application/a2a+json`。以下為 Whippet 提案，三種能力共用此輸入。Run ID 同時填入 `messageId` 和唯一資料欄位 `run_id`，不傳腳本、提示、金鑰或本地使用者資料。

```json
{
  "message": {
    "messageId": "run-42",
    "role": "ROLE_USER",
    "parts": [{"data": {"run_id": "run-42"}}]
  },
  "configuration": {"returnImmediately": true}
}
```

- HTTP 送件回應讀 `task.id`，SDK 已拆除外層包裝。保存 Task ID、`contextId` 與原送件內容。回應遺失且尚無 Task ID 時，在相同消費端、主體、別名下重送原訊息，首次送件未帶的 context 或 task 不得補入。若領件早於提交確認，先對帳同一 Task，再啟動 Worker。
- `GET /tasks/{id}` 直接回 Task。核對 ID 與已知 context。`POST /tasks/{id}:cancel` 送 `{}`，持續查至終態。本機取消意圖須另存，Corgi 的 `cancelling` 仍映射為 `TASK_STATE_WORKING`。
- `TASK_STATE_SUBMITTED`、`TASK_STATE_WORKING` 繼續追蹤。`TASK_STATE_INPUT_REQUIRED`、`TASK_STATE_AUTH_REQUIRED` 記錄不支援的互動狀態，請求取消並追蹤回收，不自動補件或另建任務。`TASK_STATE_FAILED`、`TASK_STATE_REJECTED`、`TASK_STATE_CANCELED` 均不得發布成功。`TASK_STATE_COMPLETED` 仍須通過下述回條驗證。未知值保留待對帳。

## 節點 Assignment

沿用 `/v1/nodes/{node_id}` 下的註冊、Session、心跳與 `POST /claim`。重試同次領件沿用 `request_id`，204 表示尚未領到。external 依 MCP 接單指定 `task_id`。下列配對屬 Whippet 提案，發布別名可指向 Agent 或 Group，實際 `agent_id` 依核准的成員範圍驗證，不能拿別名直接比較。

| 用途 | capability | kind / model_route | 條件 |
| --- | --- | --- | --- |
| 受管撰寫 | `whippet.author` | `manager/gateway` | 對應就緒模型與受管模型預算 |
| 受管驗證 | `whippet.browser.verify` | `manager/gateway` | 只交付已核准的驗證工作 |
| 外部撰寫 | `whippet.author.external` | `worker/external` | `self_managed`、單一 Project、容量 1。發布設定 `model_requests=0`，節點 `worker_pools` 的 `provider_id`、`model` 匹配外部 Provider 與模型。外部 Worker 仍走節點領件。 |

首次交付須核對完整 Assignment 的 `workspace_id`、`project_id`、`user_id`、`task_id`、`agent_id`、`capability`、`model_route`、`input.run_id`、`output_required=true`。外部另核對 `worker_provider_id`、`worker_model` 與席位。固定節點 ID、`attempt_id`、正值 `lease_version` 與 `expires_at`，另存 Whippet 的 host attempt ID。兩種 attempt ID 不能互換。依 `tools` 與本地授權取交集，按 `agent_resources` 完成載入及 `/attempts/{attempt_id}/agent-resources/loaded` 回報後才放行。

續租與取消依原 Session 對帳。收到 `cancel_requested=true`、租約失效或所有權不明時停止新操作並回收。Session 中斷或任務終態本身無法證明程序已停止。

## 工具授權與席位

**工具。** 節點以 `POST /v1/nodes/{node_id}/attempts/{attempt_id}/tool-grants` 送 `lease_version`、`call_id`、`tool_id` 及 `arguments`。Whippet 沿用既有 `{"whippet_arguments_sha256":"<摘要>"}` 作為 arguments。消費端以 `POST /v1/tool-grants/{id}/consume` 送相同 `arguments`。Corgi 已綁定 MCP 的工具還須在請求 JSON 頂層帶核准的 `binding_sha256`，未綁定者省略。

兩步均回 200 ToolGrant，核對 `grant_id`、`workspace_id`、`project_id`、`user_id`、`task_id`、`attempt_id`、`tool_id` 與 `expires_at`。以原 attempt 和 call ID 綁定工具及參數。核銷回應遺失須對帳原授權與本地執行收據，不能只因 409 就重做工具。

**瀏覽器席位。** 此租約獨立於任務 attempt。以 `/v1/resources/leases` 為基底，使用消費端憑證。Corgi `contracts/http-v1.md` 的建立表格另列 `workspace_id`，實作 `internal/gateway/resources.go` 的請求結構只有以下兩欄，範圍由憑證決定。

| 操作 | 本文 | 回應 |
| --- | --- | --- |
| POST 集合 | `{"node_id":"browser-1","idempotency_key":"session-42"}` | 201 ResourceLease |
| GET `/{id}` | 無 | 200 ResourceLease |
| POST `/{id}/renew` | `{"lease_version":1}` | 200 ResourceLease |
| POST `/{id}/release` | `{"lease_version":1,"reclaimed":true}` | 200 ResourceLease |

核對 `lease_id`、`workspace_id`、`project_id`、`user_id`、`node_id`、`lease_version`、`status` 與 `expires_at`。僅未過期的 `active` 可用。建立回應遺失沿用原 Session ID 重送，續租或釋放不明時先查原租約。`cancelling` 停止工作，確認本機已回收後才送 release，確認 `released` 才結清。

## 成功輸出與驗證

**現況。** Corgi 發布任務成功須以字串 `output` 傳入完整 JSON，最多 32,768 個 UTF-8 位元組。`result_ref` 欄位須整個省略。Gateway 以 `artifactId=answer`、`mediaType=application/json` 發布 data，清空 Task 的舊參照。`gateway_verified` 另會先執行必要驗證。

**提案。** 完整成果只存 Whippet。確認必要產物齊備、Worker 已停止且資源已回收後，以節點憑證呼叫 `POST /v1/nodes/{node_id}/attempts/{attempt_id}/finish`。範例縮寫兩個識別碼並使用示意摘要，實際 Run ID 使用 Whippet UUID。

```json
{
  "lease_version": 1,
  "status": "succeeded",
  "reclaimed": true,
  "output": "{\"schemaVersion\":1,\"runId\":\"run-42\",\"hostAttemptId\":\"host-7\",\"outcome\":\"succeeded\",\"evidenceSha256\":\"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef\"}"
}
```

重送須使用相同租約版本與原始 output 字串。失敗與取消分別送 `failed`、`cancelled`，同樣需確認回收，省略 output 與 result_ref。消費端從完成 Task 的 `artifacts[].parts[].data` 讀取下列物件。

```json
{
  "schemaVersion": 1,
  "runId": "run-42",
  "hostAttemptId": "host-7",
  "outcome": "succeeded",
  "evidenceSha256": "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
}
```

只接受唯一的 answer 回條，data 固定為上述五欄。版本為整數 1，兩個 ID 必須與原 Run 及本地執行回條一致，outcome 固定為 succeeded。摘要為該次已封存成果清單原始 UTF-8 JSON 位元組的 SHA-256，以 64 位小寫十六進位表示，驗證時使用同一份原始位元組。缺件、重複、摘要不符、已取消或本地回條未成功均不得發布，保留對帳證據。

## 錯誤與驗收案例

Go SDK 可用 `IsAPIError` 取得 `StatusCode`、`Code`、`RetryAfter` 與 `Retryable`。HTTP v1 讀 `error.code`，A2A HTTP 錯誤可能使用 ErrorInfo reason 或 status。禁止只解析訊息文字、記錄 RawBody 或將 JSON-RPC 負數錯誤碼當成 HTTP 狀態。

| 情境 | 預期處理 |
| --- | --- |
| 送件逾時、429、502、503、504 | 尊重 Retry-After，有限退避，沿用相同訊息對帳。驗證只建立一個 Task 且 Worker 只執行一次。 |
| 400、同一 messageId 改內容、409 `idempotency_conflict` | 停止重試，保留原請求識別與衝突原因。 |
| 401、403、404、跨主體查詢 | 暫停受影響操作，核對授權與歸屬。404 可能代表不可見，禁止推定已取消或已回收。 |
| 409 `capacity_exhausted`、`stale_lease`、`invalid_state` | 容量不足排隊。失效租約停止執行。狀態衝突查原收據，不自動換 ID。 |
| 受管與 external 各成功一次 | 驗證同一 Run 的 Assignment、工具授權、finish、answer 與本地成果逐一吻合。交換 principal 或 host attempt 時拒絕。 |
| finish 回應遺失、取消與成功回條競態、缺少 answer | 以原提交和 GetTask 對帳。不得重跑、以已取消成果覆蓋終態，或在回收未確認時釋放名額。 |

以上為待執行驗收案例。查核來源為 Corgi 的 `contracts/a2a.md`、`contracts/agent-{consumers,nodes-v1}.md`、`sdks/go/{client,agent,types,errors}.go`、`internal/gateway/{consumer_identity,invocation,nodes,agent_resource_finish,artifact_contract,tools,upstream_mcp,resources}.go` 與 `internal/protocol/a2a/task.go`。
