# 給 Corgi 專案的消費服務端調整建議（2026-12-10）

本文件以 Whippet 作為多租戶消費服務端（同時具備 Consumer Project Key 呼叫與內嵌領域執行節點角色）的實作視角，檢視同層 `../corgi`（`develop @ 7f273b2`）後彙整的建議調整項目，供 Corgi 團隊開票或排程參考。[Whippet 單軌串接規格](../../requirements/corgi-single-track/spec.md)

---

## P0：契約文件與實作不一致（會直接導致消費端串接失敗）

### 1. `POST /v1/resources/leases` 契約殘留 `workspace_id`，實際送出會回 `400 invalid_request`

- **證據**：
  - `../corgi/contracts/http-v1.md`（L159–L162）仍記載 `POST 集合` 的 Body 為 `workspace_id, node_id, idempotency_key`。
  - `../corgi/internal/gateway/resources.go`（L102–L108）實際只宣告 `node_id` 與 `idempotency_key`，且 `decode(op.request, &body, false)` 嚴格拒絕未知欄位。
- **消費端影響**：依 `http-v1.md` 實作外部資源租約（如 Whippet 獨立瀏覽器席位）會直接吃 `400 invalid_request`。
- **建議**：修正 `contracts/http-v1.md` 移除 `workspace_id`，並核對 `contracts/openapi-v1.json` 一致。

### 2. `GET /v1/tasks/{id}` 回傳包裝結構 `{task, dispatch?}` 與 `http-v1.md` 描述及 `cancel` 不一致

- **證據**：
  - `../corgi/internal/gateway/workbench_dispatch_store.go`（L169–L195）中 `getTask` 一律回傳 `{"task": Task, "dispatch"?: ...}`。
  - `../corgi/internal/gateway/tasks.go`（L257）的 `cancelTask` 則直接回傳平鋪的 `Task`。
  - `../corgi/contracts/http-v1.md`（L62）寫 `200 Task，Group 送件附調度軌跡`，容易誤導消費端以平鋪結構解碼（與 `contracts/workbench-dispatch-v1.md` L9 的 `{task, dispatch?}` 描述不一致）。
- **消費端影響**：消費端 `Lookup` 若照 `http-v1.md` 解成平鋪 `Task` 會拿到空值，或誤把 `Cancel` 當包裝結構解碼。
- **建議**：立即更新 `contracts/http-v1.md` 與 `docs/guides/consumer-integration.md`，明確標註 `GET /v1/tasks/{id}` 回傳 `{"task": Task, "dispatch"?: ...}` 並附 JSON 範例，同時註明 `cancel` 回傳平鋪 `Task`。

---

## P1：消費服務端整合痛點與防呆缺口

### 3. 新增消費端自檢端點 `GET /v1/key-context`

- **痛點**：多租戶消費服務為每個內部 Workspace 保存並熱輪替獨立 Project Key 時，目前只能呼叫 `GET /v1/targets` 測試 Key 是否存活，無法得知這把 Key 實際綁定的 `(workspace_id, project_id)`、`lineage_id`、`environment`、`expires_at` 與 `revoke_after`。若維運輪替時誤貼了別的 Project 或不同譜系的 Key，在途任務查詢將全數變成 `404 not_found`。
- **建議**：新增唯讀消費端端點 `GET /v1/key-context`（走 `gateConsumer`，不回傳憑證原值），回傳 `workspace_id`、`project_id`、`key_id`、`lineage_id`、`environment`、`expires_at`、`revoke_after`，讓消費端在設定與熱輪替時可強制核對範圍與譜系並自動同步到期日。

### 4. `GET /v1/targets` 建議補回唯讀的 `name` 與 `capability`（或 `capabilities`）

- **證據**：`../corgi/internal/gateway/workbench_dispatch.go`（L22–L26）的 `workbenchTargetRoute` 僅輸出 `type`、`id`、`strategy`。
- **痛點**：擁有多種領域能力的消費端（如 Whippet 的 `whippet.author`、`whippet.author.external`、`whippet.browser.verify`）在設定路由時無法驗證目標是否具備預期能力，填錯只能等到執行期才觸發 `gateway_capability_mismatch` 取消任務。
- **建議**：在 `GET /v1/targets` 的每筆目標補上 `name` 與 `capability`（Group 回傳去重後的 `capabilities: string[]`）。這些資訊在任務執行時本來就會回傳（`Task.capability`），不增加資訊洩漏風險，卻能大幅提升設定期防呆。

### 5. 送件失敗（`404`／`403`）區分更明確的診斷原因

- **痛點**：當某目標從 `/v1/targets` 消失或送件回 `404`／`403` 時，消費端難以快速區分是「未發布」、「Group 停用」還是「違反 Project Policy」。
- **建議**：在 `POST /v1/tasks` 的錯誤回應提供可辨識的 `reason_code` 或清楚的 `error.message`（區分 `target_not_published`、`group_disabled`、`policy_denied`），加速消費端與維運排錯。

---

## P2：SDK 封裝與可觀測性增強

### 6. 抽離輕量公開 Go SDK（Consumer Client 與 Node Session Client）

- **現況**：`../corgi/runtime` 雖已包含 `session_client.go`，但與通用 `corgi-node`／`ChatWorker` 耦合較深；自訂領域執行器（如 Whippet 內嵌節點）若直接引入會帶入多餘依賴，自行實作則易與 session epoch／supersede 規則出現落差。
- **建議**：抽離輕量公開套件（如 `pkg/consumer`、`pkg/nodesession`），封裝單軌 Consumer API、`Retry-After` 與 Outbound Session（WS + Long-Poll 自動退化、心跳、`wake`／`session_superseded` 事件）。

### 7. `GET /v1/tasks/{id}` 在 `queued` 狀態附帶 `queued_at`

- **現況**：`docs/guides/consumer-integration.md` 建議消費端為 `queued` 設定等待上限，但經 `waiting_input` → `resume` 重排入列的任務，`created_at` 仍是最初建立時間。
- **建議**：於 `queued` 狀態可選回傳 `queued_at`（最近一次入列時間），讓消費端精準計算排隊等待時間。
