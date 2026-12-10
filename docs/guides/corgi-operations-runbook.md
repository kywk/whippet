# 維運團隊作業手冊：在 Corgi 配置與維運 Whippet 服務

適用對象：Corgi 平台管理者（`superadmin`、`ai manager`、`workspace admin`、`workspace manager`）與 Whippet 系統維運（Whippet `Super Admin`）。
適用版本：Corgi 單軌架構（`Workspace ⊃ Project`，對照 `../corgi` `7f273b2`）與 Whippet Corgi 單軌串接版。[需求規格](../requirements/corgi-single-track/spec.md) · [契約介面](../../contracts/corgi-single-track-v1.md)

---

## 一、架構對應與權責分工

Whippet 採「**一 Whippet Workspace 對應一 Corgi Project**」的多租戶架構，統一歸屬於 Corgi 的 `whippet` Workspace 下：

- 每個 Whippet Workspace 在 Corgi 擁有獨立 Project（預算、併行限制、政策、發布清冊、Project Key 皆獨立）。
- Whippet Server 共用一組受管節點（`whippet-managed`）。Corgi `superadmin` 將各 Project 加入受管節點的授權清單，並將選用的外部自管節點（`whippet-external`）授權給需要 MCP 接單的單一 Project。

| 角色 | 負責事項 |
| --- | --- |
| Corgi `superadmin` | 建立 `whippet` Workspace、管理執行節點與 Resource Pool、建立 Company Agents 目錄、指派角色、設定全域治理參數與 Webhook 訂閱 |
| Corgi `ai manager` | 設定模型 Provider（含內網 Outbound Provider）並授權給 `whippet` Workspace |
| Corgi `workspace admin` | 建立各 Whippet Workspace 對應的 Project、設定 Limits／Policy／成本預算、核發／輪替／暫停 Project Key（`prod` Key 需另一位管理者覆核） |
| Corgi `workspace manager` | 配置 Project Agents、Group（`ordered`／`round_robin`）、建立發布草稿、執行預檢並由另一位管理者覆核發布 |
| Whippet `Super Admin` | 保管 Whippet 節點憑證、在 Whippet 管理 API 綁定各 Workspace 的 Corgi Project Key 與 Target、執行 Key 熱輪替 |

---

## 二、一次性初始建置（全平台只需執行一次）

### 2.1 確認 Proxy 與網路（Outbound Session 必要條件）

Whippet Server 內嵌節點透過 Outbound Session 連線 Corgi，確認反向代理（如 Nginx）已符合要求：

- 放行 WebSocket 升級（`proxy_http_version 1.1`、`Upgrade`、`Connection` 標頭），`proxy_read_timeout >= 90s`，`proxy_buffering off`。
- 若部署於子路徑（例如 `/corgi`），確認 `/v1/` 不做 301／302 重新導向，且子路徑正確轉發。
- 若模型供應商位於內網（Corgi 無法主動連入），改以 Corgi **Outbound Provider** 模式部署連出端，不再使用 Whippet 直連模式。

### 2.2 建立 Workspace、Provider 與資源池

1. (`superadmin`) 建立 Workspace：`POST /v1/admin/workspaces` → `{"id":"whippet","name":"Whippet Platform"}`。
2. (`ai manager`) 確認目標 Provider 狀態為 `connected`（Outbound Provider 需確認連出程序已在線），並授權給 `whippet` Workspace（`PUT /v1/admin/workspaces/whippet/provider-grants/...`）。
3. (`superadmin`) 建立共用資源池：`PUT /v1/admin/resource-pools/whippet-pool` → `{"capacity": <總併行席位>}`。

### 2.3 建立 Company Agents 目錄

(`superadmin`) 依 Whippet 三種固定能力建立公司 Agent 並綁定 `(provider_id, model_id)`：

| 用途 | `capability` | `model_route` | 備註 |
| --- | --- | --- | --- |
| 對話撰稿（可建多個不同模型供 Group 備援） | `whippet.author` | `gateway` | 須配置正值 `model_requests` 額度與核准工具清單 |
| 外部 MCP 接單 | `whippet.author.external` | `external` | 使用 `self_managed` Worker 的 MCP AI Manager Provider／模型，模型額度為 `0` |
| Playwright 瀏覽器驗證 | `whippet.browser.verify` | `gateway` | 與受管節點相容；Playwright 執行不消耗模型，但依 Corgi 規則須配置正值模型額度 |

### 2.4 建立 Whippet Server 專用節點

(`superadmin`) 呼叫 `POST /v1/admin/nodes` 建立節點（每組憑證僅供單一 Whippet Server 程序使用）：

1. **受管節點（撰稿 + 瀏覽器驗證 + 獨立瀏覽器資源租約）**：

   ```json
   {
     "id": "whippet-managed",
     "name": "Whippet Managed Node",
     "kind": "manager",
     "mode": "managed",
     "model_route": "gateway",
     "pool_id": "whippet-pool",
     "capacity": 4,
     "projects": []
   }
   ```

2. **外部自管節點（MCP 外部接單，若啟用外部接單）**：

   ```json
   {
     "id": "whippet-external",
     "name": "Whippet External Node",
     "kind": "worker",
     "mode": "self_managed",
     "model_route": "external",
     "pool_id": "whippet-pool",
     "capacity": 1,
     "projects": [{"workspace_id":"whippet","project_id":"whippet-external-project"}]
   }
   ```

3. 將一次性 `token` 存入機密管理，注入 Whippet Server 環境變數：
   - `WHIPPET_AGENT_GATEWAY_URL`
   - `WHIPPET_AGENT_GATEWAY_NODE_ID` / `WHIPPET_AGENT_GATEWAY_NODE_TOKEN`
   - `WHIPPET_AGENT_GATEWAY_EXTERNAL_NODE_ID` / `WHIPPET_AGENT_GATEWAY_EXTERNAL_NODE_TOKEN`（啟用 MCP 外部接單時填寫）
   - `WHIPPET_AGENT_GATEWAY_EXTERNAL_PROVIDER_ID` / `WHIPPET_AGENT_GATEWAY_EXTERNAL_MODEL_ID`（對應外部 Agent 綁定的 Provider／模型）
   - `WHIPPET_AGENT_GATEWAY_MANAGER_ID`
   - `WHIPPET_AGENT_GATEWAY_MODEL_IDS`
   - 確認已移除舊版 `WHIPPET_AGENT_GATEWAY_PROJECT_ID`、`WHIPPET_AGENT_GATEWAY_PROJECT_KEY`、`WHIPPET_AGENT_GATEWAY_MODEL_ROUTE`、`WHIPPET_AGENT_GATEWAY_DIRECT_MODELS`。
4. 為各節點與 Project 設定 Corgi 資源政策主機核准，允許對應的 `model_route` 與 `layered_load`。啟動 Whippet Server 後，於 `GET /v1/admin/nodes` 確認節點為 `connected/online`，並宣告 manifest v2 與 `layered_load`。

### 2.5 訂閱消費端治理 Webhook（強烈建議）

(`superadmin`) 透過 `PUT /v1/admin/event-subscriptions/whippet-ops-alerts` 訂閱 `workspace_id: "whippet"` 的治理事件至維運告警服務（Slack／PagerDuty／Alertmanager）：

- 必訂事件：`key.expiring`、`key.suspended`、`key.revoked`、`key.leaked`、`key.handover_pending`、`review.due`、`review.overdue`、`budget.warning`、`budget.exhausted`、`project.status_changed`。
- 告警收端須驗證 `X-Gateway-Signature`（HMAC-SHA256）、檢查時間戳誤差 <= 300 秒並以 `X-Gateway-Event-ID` 持久化去重。

---

## 三、新增 Whippet Workspace（Onboard SOP）

每當有一個新的 Whippet Workspace 要接入 Corgi 時，依序執行：

### 步驟 1：建立 Corgi Project 與政策

(`workspace admin`) 於 `whippet` Workspace 下建立 Project（建議命名 `whippet-<slug>`）：

- 設定 `limits` 與 `policy`（**注意：`policy` 不得超出 `limits`**，否則送件回 `403 policy_denied`）：
  - `capabilities`：列入 `whippet.author`、`whippet.browser.verify`（若需外部接單再加 `whippet.author.external`）。
  - `tools`：列入該 Workspace 允許的 Whippet 領域工具清單。
  - `resource_pools`：`["whippet-pool"]`。
  - `model_ids`：**必須列入每個指派 Agent 綁定的所有 `model_id`**（缺少會導致發布預檢回 `policy_denied`）。
  - `max_concurrency`：設為正整數（`0` 等同暫停派工）。
  - `model_request_budget`：設為合理額度。
- （選配）設定 Project 成本預算：`PUT .../cost-budgets/{currency}`。

### 步驟 2：將 Whippet 節點授權給新 Project

(`superadmin`) 更新 `whippet-managed`（及 `whippet-external`）的 `projects` 陣列，加入 `{"workspace_id":"whippet","project_id":"<new_project_id>"}`。

### 步驟 3：配置 Project Agents、Group 與發布清冊（雙人覆核）

1. (`workspace manager` A) 在該 Project 配置所需 Agent，並可視需求建立 Group（例如 `whippet-author-chain`，策略 `ordered` 含主備兩個模型 Agent）。
2. 建立發布草稿（`POST .../publication/drafts`），執行預檢（`POST .../preflight`）確認無阻擋項目。
3. (`workspace manager` B 或 `workspace admin`，**不可與提案／編輯者同一人**) 執行核准（`POST .../approve`）並發布（`POST .../publish`）。

### 步驟 4：申請與核發 Project Key

- **非正式環境（`non_prod`）**：由 `workspace admin` 直接核發，必填 `name`、`environment: "non_prod"`、`owner_actor_id`、`owning_team`。**注意預設最長效期 30 天**，務必記下到期日。
- **正式環境（`prod`）**：
  1. 申請人（`workspace admin` A）建立申請單：`POST .../key-requests`（`environment: "prod"`）。
  2. 審核人（`workspace admin` B 或 `superadmin`，**不可自核**）核准：`POST .../key-requests/{id}/approve`（7 天內須完成）。
  3. **原申請人 A 本人**領取一次性憑證：`POST .../key-requests/{id}/issue`（7 天內領取，其他人領取會回 `404`）。
- 立即驗證新 Key：以 `Authorization: Bearer <project_key>` 與 `X-Gateway-User-ID: ops-smoke` 呼叫 `GET /v1/targets`，確認 `publication_revision > 0` 且清單包含目標 `agent`／`group`。

### 步驟 5：在 Whippet 綁定並啟用

(`Whippet Super Admin`) 呼叫 `PUT /api/admin/workspaces/{whippet_ws_uuid}/agent-gateway`：

```json
{
  "mode": "gateway",
  "corgiWorkspaceId": "whippet",
  "corgiProjectId": "whippet-ws-alpha",
  "projectKey": "<一次性 Project Key>",
  "keyExpiresAt": "2027-01-15T00:00:00Z",
  "authorTarget": { "type": "group", "id": "whippet-author-chain" },
  "externalTarget": { "type": "agent", "id": "whippet-external" },
  "browserTarget": { "type": "agent", "id": "whippet-browser-verify" }
}
```

完成後，於該 Whippet Workspace 送出一筆測試撰稿與驗證 Run，確認於預期時間內離開 `queued` 並成功產生候選稿與報告。

---

## 四、日常維運作業 SOP

### 4.1 Project Key 免停機熱輪替（收到 `key.expiring` 告警時）

> Corgi 輪替預設提供 14 天重疊期（同譜系 `lineage_id`），新 Key 可直接查詢舊 Key 建立的任務並重送冪等鍵。

1. (`workspace admin`) 於 Corgi 執行輪替：`POST .../keys/{key_id}/rotate`（可指定 `overlap_days`，同範圍輪替免審）。記下新 Key 的一次性憑證、新 `expires_at` 與舊 Key 的 `revoke_after`。
2. (`Whippet Super Admin`) 呼叫 `PUT /api/admin/workspaces/{id}/agent-gateway`，**僅更新 `projectKey` 與 `keyExpiresAt`**（維持 `mode: "gateway"`，不需排空、不需重啟 Server）。
3. Whippet 會先用新 Key 測試 `/v1/targets`，驗證通過後原子切換並遞增 `keyVersion`。
4. 確認該 Workspace 新送件成功；重疊期滿時核對 `key.rotation_completed` 事件即可（**切勿在切換前提前撤銷舊 Key**，否則在途任務會以 `policy_revoked` 被取消）。

### 4.2 更換模型或調整備援順序（免改 Whippet）

若 Whippet 綁定的是 Corgi `group`（例如 `whippet-author-chain`）：

1. 在 Corgi 建立新發布草稿，調整 Group 內的成員 Agent 或順序。
2. 跑預檢 → 第二位管理者覆核 → 發布。
3. **Whippet 端完全不需要任何變更或重啟**，下一筆任務立即生效。

### 4.3 負責人離職交接（`key.handover_pending`）

1. (`superadmin`) 執行 `POST /v1/admin/actors/{actor_id}/offboard`。
2. 接手管理者於 **14 天內**以自己身分登入 Corgi 執行接手（`POST .../keys/{key_id}/claim`），避免逾期被自動暫停（`handover_overdue`）。
3. 若已逾期暫停，先執行 `claim` 接手，再由具 `key.suspend` 權限者執行 `resume` 恢復。

### 4.4 定期 Key 複核（`review.due`）

- `prod` 譜系每 90 天、`non_prod` 每 180 天會觸發複核提醒（到期前 14 天發 `review.due`）。
- 務必於寬限期（14 天）內執行 `POST .../key-reviews/{review_id}/attest`（`outcome: "keep"`），否則將以 `review_overdue` 自動暫停 Key。

---

## 五、異常排錯速查表

| 現象／錯誤碼 | 原因 | 維運處理步驟 |
| --- | --- | --- |
| `queued`：`no_eligible_node` | 無符合資格節點在線，或節點 `projects` 未包含該 Project | 檢查 `GET /v1/admin/nodes` 確認 `whippet-managed` 為 `connected/online`，且 `projects` 含該 `(workspace_id, project_id)` |
| `queued`：`model_not_ready` | Provider 斷線或節點 `ready_model_ids` 未包含目標模型 | 檢查 Corgi Provider `connection_state`（Outbound Provider 是否在線）與 Whippet `WHIPPET_AGENT_GATEWAY_MODEL_IDS` |
| `queued`：`capacity_exhausted`／`project_concurrency_exhausted`／`key_concurrency_exhausted` | 資源池、Project 或 Key 併行上限滿載 | 觀察是否為尖峰；若長時間不退，檢視是否有卡住未回收的 attempt，或調高對應併行上限 |
| `queued`：`model_budget_exhausted`／`model_cost_route_unavailable` | Project 模型額度或成本預算用盡 | 檢查 Project 額度與成本帳本，必要時調整預算 |
| `queued`：`resource_policy_host_not_ready` | Agent 帶資源政策但節點未申報或未獲核准 | 檢查 `GATEWAY_ADMIN_CONFIG.agent_resource_policy_host_approvals` |
| `401 credential_suspended` | Project Key 被暫停（閒置、交接逾期、複核逾期或人工暫停） | Whippet 已自動停止重試。查明原因並排除後於 Corgi 執行 `resume`，Whippet 會自動以原冪等鍵續送 |
| `401 unauthenticated` | Key 過期、撤銷或外洩通報撤銷 | 立即透過 Corgi 輪替或重新核發 Key，並於 Whippet 執行熱更新 |
| `403 project_suspended` | Project 處於暫停狀態 | 確認暫停原因，完成後將 Project 狀態切回 `active` |
| `404 not_found`（送件時） | Target 未發布、Group 被停用，或模型違反 Project Policy | 用 Key 查 `GET /v1/targets`；檢查 Corgi 發布清冊與 Group `disabled` 狀態 |
| `429 rate_limited` | 超過 Key 每秒請求數上限 | Whippet 會自動依 `Retry-After` 退避；若頻繁發生，以 `PATCH .../keys/{id}` 調高 `rate_limit_rps` |
