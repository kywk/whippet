# Corgi 單軌串接與消費端治理規格

Whippet 後端與內嵌執行節點對齊 Corgi 單軌架構（`Workspace ⊃ Project`、消費端調度 v1、消費端治理與對外常駐連線，基準 `../corgi` `7f273b2`）。[契約介面](../../../contracts/corgi-single-track-v1.md) · [實作計畫](../../tracking/implementation.md#corgi-單軌串接與消費端治理) · [分工任務](../../tracking/delegation.md#corgi-單軌串接與消費端治理) · [維運手冊](../../guides/corgi-operations-runbook.md) · [給 Corgi 的消費端建議](../../tracking/handoff/corgi-consumer-feedback.md)

## 問題陳述

Whippet 現行的 Corgi 整合以舊版 `9e28b36`（`Project ⊃ Workspace`）為基準，全站僅設定單一 `PROJECT_ID` 與 `PROJECT_KEY`，請求時傳入 `workspace_id`，並使用舊版 `GET /v1/agents`、`POST /v1/nodes/{id}/heartbeat` 與 `node_direct` 直連模型路徑。

Corgi 完成單軌重建後，上述舊介面與模型皆已失效或移除：

- 範圍反轉為 `Workspace ⊃ Project`，每支 Project Key 固定綁定唯一 `(workspace_id, project_id)`，請求禁止帶範圍欄位。
- 目標探索與送件改為 `GET /v1/targets` 與具型別的 `target: {type, id}`；任務查詢回傳包裝結構 `{task, dispatch?}`；外部資源租約移除 `workspace_id`。
- 節點心跳 HTTP 路由 `/heartbeat` 已移除，改為 Outbound Session（WebSocket `/stream` 與 Long-Poll `/poll`）。
- 消費端新增嚴格治理狀態（Key 到期、重疊期輪替、`401 credential_suspended`、`403 project_suspended`、`429 rate_limited` 與新增排隊原因）。

若不進行架構與協定對齊，Whippet 無法接入新版 Corgi，也無法善用 Corgi 的每 Project 獨立預算、發布清冊、Group 備援分流與無縫 Key 輪替能力。

## 解決方案

將 Whippet 的 Corgi 整合升級為「**每 Whippet Workspace 對應一個獨立 Corgi Project 與 Project Key**」的多租戶架構：

- 各 Whippet Workspace 的 Corgi 範圍與 Project Key 由 Super Admin 透過管理 API 設定，以既有的 `SecretVault`（AES-GCM）加密存於 PostgreSQL，支援不重啟、不排空的熱輪替。
- 三個調度入口（對話撰稿、MCP 外部接單、Playwright 瀏覽器驗證）皆支援 Corgi `agent` 與 `group` 目標，讓維運團隊可在 Corgi 端直接調整模型備援（`ordered`）與分流（`round_robin`），無須修改 Whippet 設定。
- 移除 Whippet 內嵌節點的 `node_direct` 直連模型邏輯（內網 Provider 改由 Corgi Outbound Provider 承接），並將受管與外部自管節點升級至 Corgi Outbound Session。
- Whippet 實作完整的 API 層韌性與退避機制，辨識 Key 暫停、Project 暫停、限流與新排隊原因，同時提供維運團隊完整的 Corgi 配置與日常維運作業手冊。

## 使用者故事

1. 作為 Whippet Super Admin，我希望為每個 Whippet Workspace 綁定各自的 Corgi `(workspace_id, project_id)` 與 Project Key，使各團隊在 Corgi 擁有獨立的預算、併行政策、發布清冊與稽核邊界。
2. 作為 Whippet Super Admin，我希望透過管理 API 更新某個 Workspace 的 Corgi Project Key，且系統會先以新 Key 驗證 `/v1/targets` 通過後再原子切換，使我能在 Corgi 的 14 天輪替重疊期內零停機、免重啟完成換 Key。
3. 作為 Whippet Super Admin，我希望在設定 Workspace 路由時可以為撰稿、外部接單與瀏覽器驗證分別指定 Corgi 的 `agent` 或 `group` 目標，使 Corgi 維運團隊能透過 Group 進行模型備援或負載分流，而不需更改 Whippet 設定。
4. 作為 Whippet Super Admin，我希望系統在已有未結清的 Gateway 任務或瀏覽器租約時禁止修改 `corgiWorkspaceId` 或 `corgiProjectId`，僅允許同 Project 內的 Key 熱輪替與 Target 更新，避免在途任務對帳斷鏈。
5. 作為 Whippet Super Admin，我希望查詢 Workspace 的 Gateway 設定時能看到綁定的 Corgi 範圍、Key 版本、到期日備註、最近健康錯誤碼與在途計數，且 API 絕不回傳明文 Project Key。
6. 作為 Whippet Workspace 成員（QA／管理員），我希望在對話撰稿與 Playwright 驗證送件至 Corgi 後，若任務停在 `queued`，能看到 Corgi 回傳的明確排隊原因（如額度用盡、併行上限、節點未就緒），方便判斷等待或回報維運。
7. 作為 Whippet Workspace 成員，我希望當 Corgi Group 在主模型未送出（`not_sent`）而自動切換備援成員 Agent 時，我的撰稿 Run 能正常綁定最終成功領件的成員快照並完成候選稿產生與驗證。
8. 作為 Whippet Workspace 成員，我希望在 Key 輪替重疊期內，原先已送出的撰稿或驗證任務仍可持續追蹤狀態、取消或讀回結果，不會因切換新 Key 而失敗。
9. 作為外部 MCP Agent（持 Workspace Agent Token），我希望在新版 Corgi 單軌架構下仍可透過 Whippet 的 `task_claim`、`task_submit` 與獨立瀏覽器資源租約完成撰稿與驗證，且跨 Workspace 與跨 Token 的存取均被嚴格拒絕。
10. 作為系統維運人員，我希望當某個 Workspace 的 Corgi Project Key 被暫停（`401 credential_suspended`）時，Whippet 立即停止對該 Workspace 的重試並記錄健康狀態，且不將待送 Run 誤判為失敗；待我在 Corgi 恢復 Key 後，Whippet 能自動以原冪等鍵續送完成。
11. 作為系統維運人員，我希望當某個 Corgi Project 暫停（`403 project_suspended`）時，Whippet 暫緩新任務送件，但持續追蹤既有在途任務直至完成或取消。
12. 作為系統維運人員，我希望當某個 Project Key 觸發限流（`429 rate_limited`）時，Whippet 尊重 `Retry-After` 標頭進行退避，不會在 1 秒輪詢迴圈中持續打爆 Corgi，也不影響其他 Workspace 的正常調度。
13. 作為系統維運人員，我希望 Whippet Server 內嵌節點透過 Corgi Outbound Session（優先 WebSocket、Proxy 不支援時自動降級 Long-Poll）維持連線與租約，並在收到 `wake` 通知時即時領件。
14. 作為系統維運人員，我希望不再需要在 Whippet Server 維護供應商金鑰與 `node_direct` 直連設定，所有模型連線與計費帳本都統一歸由 Corgi（含 Outbound Provider）管理。
15. 作為 Corgi 平台維運人員，我希望有一份標準化的作業手冊，明確記載如何建立 `whippet` Workspace、初始節點、新 Workspace Onboard（含雙人覆核發布與 `prod` Key 審核領取）、Key 熱輪替、離職交接與 Webhook 告警訂閱。

## 實作決策

1. **多租戶範圍與憑證加密儲存**：
   - 每個 Whippet Workspace 獨立保存一組 `corgi_workspace_id`、`corgi_project_id`、`key_version`、加密後的 Project Key（沿用現有 `SecretVault` AES-GCM，AAD 綁定 `workspace_id`、`corgi_workspace_id`、`corgi_project_id` 與 `key_version`）與選填的 `key_expires_at`。
   - Server 全域環境變數移除 `PROJECT_ID`、`PROJECT_KEY`、`MODEL_ROUTE` 與 `DIRECT_MODELS`，全域設定保留 Corgi URL、節點 ID／Token、對應 Whippet Manager ID 與受管節點 `MODEL_IDS`。啟用選用外部節點時，加設其 Worker pool 的 Provider／模型綁定，並在 Corgi 將該節點授權給單一 Project。
   - 依 Workspace 與 `key_version` 快取消費端 HTTP client，熱輪替更新 `key_version` 後立即生效。
2. **具型別 Target（`agent` / `group`）與對帳規則**：
   - 三個調度入口改存 `(type, id)`，管理 API 與送件前皆以 `GET /v1/targets` 確認目標已發布且存在。
   - 因 Corgi 單軌 `/v1/targets` 目前不回傳 `capability`，設定期僅驗目標存在，能力錯配仍沿用現有的執行期能力對帳（收到首份可信 `Task` 或 `Assignment` 時若能力不符，立刻取消並記錄 `gateway_capability_mismatch`）。
   - 當 `target.type == "group"` 時，不要求 `task.agent_id == target.id`，改於首次取得 `Dispatch` 或 `Assignment` 時記錄實際成員 `assigned_agent_id`；若 Group 因 `not_sent` 備援換成員重試且本地 Worker 尚未啟動，允許以新 attempt 重新綁定快照。
3. **單軌消費端 HTTP 契約對齊**：
   - `GET /v1/targets` 取代 `GET /v1/agents?workspace_id=...`。
   - `POST /v1/tasks` 僅送 `target`、`input`、`idempotency_key` 三欄。
   - `GET /v1/tasks/{id}` 解碼包裝結構 `{task, dispatch?}`；`POST /v1/tasks/{id}/cancel` 與節點 `finish` 維持解碼平鋪 `Task`。
   - `POST /v1/resources/leases` 僅送 `node_id`、`idempotency_key`（移除 `workspace_id`）。
   - 所有跨界比對（`owns` / `matchesTask` / `matchesAssignmentWork` / `ConsumeGrant`）改比對該筆派工保存的 `corgi_workspace_id` 與 `corgi_project_id`，同時維持 Whippet 本地 `workspace_id` 的使用者與 Token 權限驗證。
4. **移除 `node_direct` 與遷移 Outbound Session**：
   - 刪除 Whippet Server 的直連模型設定、直連租約追蹤與 `reserve/settle` 呼叫邏輯；模型呼叫統一走受管節點的 `gateway` 路由。
   - 內嵌受管節點與外部自管節點移除舊 `/heartbeat` 呼叫，改走 `POST /v1/nodes/{node_id}/sessions` 開啟 session，優先連線 WebSocket `/stream`，被 Proxy 拒絕時自動降級 Long-Poll `/poll`，透過 session 傳遞 `heartbeat`（含 `leases` 與 `draining`）並響應 `wake` 與 `session_superseded`。
   - 外部接單的 `renewExternalGateway` 改由外部節點的 session 狀態／心跳確認取代原同步 `/heartbeat` 呼叫。
5. **消費端治理錯誤與退避策略**：
   - 記錄每個 Workspace 的 `last_health_error_code` 與 `last_health_checked_at`，以及每筆派工的 `last_gateway_status`、`last_reason_code` 與 `retry_after`。
   - `401 credential_suspended`：停止重試新送件、寫入健康錯誤、設定退避時間，**不**將未送出 Run 結算為失敗。
   - `403 project_suspended`：暫停新送件，既有任務持續 `Lookup` 直到終態。
   - `429 rate_limited`：解析整數秒 `Retry-After`，寫入 `retry_after` 退避，不阻塞其他 Workspace。
   - `401 unauthenticated`：標記健康錯誤並退避，等待維運透過管理 API 熱輪替 Key。
6. **資料庫遷移與排空守門**：
   - Migration `060_gateway_single_track.sql` 比照 `053` 檢查所有未結清的 `gateway_author_dispatches` 與 `gateway_browser_reservations` 皆為 0 筆，否則中止遷移。

## 測試策略與縫合點（Testing Decisions）

測試以「**最高層可觀察外部行為**」為優先，不測試內部私有狀態或實作細節：

1. **主要測試縫合點（Seam）**：
   - **HTTP／WebSocket 邊界縫合點**：使用模擬 Corgi HTTP + Outbound Session（WS／Long-Poll）測試伺服器，驗證 Whippet `agentgateway` 套件與 `server` 控制器對外發出的請求格式、標頭、錯誤處理、退避行為與狀態收斂（單一最高邊界，避免在內部加過多 mock 介面）。
   - **真實整合縫合點**：隔離 PostgreSQL + 真實 Corgi 單軌二進位檔（`../corgi`）+ 真實 Whippet Server、Manager 與 Docker Worker，沿用既有的 `gateway-whippet-smoke.py` 與 `gateway_*_postgres_test.go` 作為先例（Prior Art）。
2. **涵蓋模組與行為驗證**：
   - `agentgateway` 傳輸層：單軌請求欄位嚴格性（不帶多餘欄位）、`{task, dispatch?}` 解碼、`Retry-After` 解析、Outbound Session WS 連線與自動降級 Long-Poll、接收 `wake` 與 `session_superseded`。
   - `server` 路由、調度與韌性：多 Workspace 各自獨立 Key 加密存讀與熱輪替、在途任務禁止改 Project 範圍、`agent` 與 `group` 目標送件與對帳、能力錯配取消、瀏覽器租約與工具授權核銷、`401 credential_suspended`／`403 project_suspended`／`429 rate_limited` 退避與恢復。
   - 端到端 Smoke：雙 Workspace 獨立 Project Key 隔離、Group 備援、熱輪替、三種撰稿引擎（builtin／Vercel／Pi）、MCP 互動與外部接單、排空與回切 `legacy`。

## 驗收情境

| 編號 | 驗收情境（從正常入口驗證） |
| --- | --- |
| A1 多租戶與隔離 | 建立兩個 Whippet Workspace（A、B），各綁定不同 Corgi Project 與獨立 Project Key。各自送出撰稿與驗證任務，確認 Corgi 稽核歸屬正確 Project；跨 Workspace、跨使用者與跨 Token 查詢或操作皆回 404。 |
| A2 Group 目標與換模 | Workspace A 綁定 Corgi `ordered` Group。送出撰稿成功並記錄實際成員快照；在 Corgi 發布新版清冊切換 Group 順序後，不修改 Whippet 設定再送一筆，確認套用新成員模型且舊任務歷史不變。 |
| A3 Key 熱輪替與治理韌性 | 在途任務執行中於 Corgi 輪替 Key 並透過 Whippet Super Admin API 熱更新，確認不重啟即切換成功且原在途任務續查完成。分別模擬 `401 credential_suspended`、`403 project_suspended`、`429 rate_limited`，確認停止狂打、不誤殺待送 Run，恢復後以原冪等鍵成功續送。 |
| A4 Outbound Session 與節點復原 | Whippet 內嵌受管與外部節點透過 WS Outbound Session 上線；模擬 Proxy 拒絕 WS 升級（426/502）確認自動降級 Long-Poll 仍正常領件與續租；模擬 Gateway 重啟後節點自動重連並對帳在途租約。 |
| A5 五入口相容與移除直連 | 驗證內建、Vercel、Pi 對話撰稿、Playwright 驗證、MCP 互動瀏覽器（新版資源租約無 `workspace_id`）與 MCP 外部接單全部通過；確認舊 `node_direct` 環境變數已移除且不影響啟動。 |
| A6 升級排空與回切 | 演練 `gateway` → `draining`（確認待清計數歸零）→ `legacy` 回切，重讀既有歷史報告 SHA-256 一致；確認未排空時執行遷移 `060` 或切換 Project 範圍會被安全拒絕。 |

## 排除範圍（Out of Scope）

- 不在 Whippet 實作 Corgi 消費端治理 Webhook 收端（由維運告警管道直接訂閱 Corgi 事件）。
- 不保留或升級 Whippet 的 `node_direct` 直連模型協議（改由 Corgi Outbound Provider 承接）。
- 本階段不強制重寫 Whippet Web 管理畫面（先交付完整 Super Admin HTTP API 與維運手冊；Web UI 表單可於後續或並行獨立切片跟進）。
- 不在本專案修改 `../corgi` 原始碼（消費服務端發現的 Corgi 建議調整已另行整理於交接文件，供 Corgi 團隊評估排程）。
