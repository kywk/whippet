# Corgi v2 消費端架構

Server 的 [internal/corgi](../../services/server/internal/corgi/) 負責[SDK 契約](../../contracts/corgi-consumer-sdk-v2.md)。assembly 注入資料庫、來源金鑰解封及既有撰稿結果套用流程。Web 只呼叫 Whippet 管理 API。

## REST Discovery 與自動 Subproject

[Corgi Go SDK v0.1.0](https://github.com/kywk/corgi/tree/sdks/go/v0.1.0/sdks/go) 在 Gateway 前綴後加入 `/v1`。由 Rudy Discover 透過 `/projects/{project}/agents` 分頁探索，按別名取得路由。子案由母案的 `/projects/{parent}/subprojects` 建立，外部代號固定為 `whippet-<工作區 UUID>`。

- 母案診斷每次讀取最新來源設定，依序探索別名及取得 JWKS。沒有常駐母案連線。
- corgi_links 以工作區為單位保存建立意圖、原始名稱、母案、外部代號和建立鍵。背景程序取得短租約後才呼叫 Rudy EnsureSubproject 查找或建立子案。目錄及建案回應限制為 8 MiB，停用額外讀取重試，重查由 Whippet 排程。封存沿用官方 SDK 的 GetSubproject 與 ArchiveSubproject。已知正式 ID 後只核對既有案，封存後停止週期查詢。
- 子案狀態先依 GetSubproject 判斷封存或暫停，其餘由 ListAgents 的兩個角色別名決定可用性。只有 `status=available` 可送件，派工前再用 GetAgent 確認狀態和路由。別名 `paused` 不會移除映射，背景核對或手動重新核對會更新可用性。既有任務仍沿用原路由查件與取消。

## 切換 Rudy 任務 API 的保存條件

目前派工仍使用官方 SDK。切換前須確認 Rudy 能保留原始 `contextId`，並讓以下三個寫入點依同一 `messageId` 更新同一筆派工。

1. 送件前用 `Resolve` 核對並保存目標、來源及版本、原訊息識別碼，狀態記為 `unknown`。寫入失敗即停止送件。
2. 使用有 `OnTask` 的入口時，在回呼中先保存任務編號與紀錄，再等待。送件結果不明時沒有回呼。
3. 呼叫返回時先處理 `Result.Status` 和非空的 `Result.Task`，即使同時有錯誤也要保存。沒有紀錄時保留既有識別資訊。遇到 `UnknownOutcome` 只依原鍵查回，不重新送件。

重啟時重新核對原目的地與目前權限。已知 taskId 直接查件，否則以原 messageId 查回。不得改用新版本來源的端點。

## 標準 A2A 1.0 HTTP+JSON 與 receipt/v1

在正式子案的 `/projects/{id}/agents/{alias}/http/v1/` 下使用 `POST message:send`、`GET tasks/{taskId}` 和 `POST tasks/{taskId}:cancel`。要求 `A2A-Version: 1.0` 與 `A2A-Extensions` 中的 receipt/v1，SDK 同時宣告 resources/v1 與 usage/v1。

- dispatch_attempts 固定來源版本、映射、別名、messageId、輸入與期限。送件前重驗權限，送件後保存 taskId 和 contextId。重啟後查回原任務。取消優先於晚到的成功。
- 完成時保留原始回應位元組以驗證 receipt/v1。Server 只從 Task metadata 取得回條，以 `/v1/.well-known/jwks.json` 的 Ed25519 公鑰核驗 JWS、taskId 與唯一 JSON data 物件的原始位元組 SHA-256。通過後僅保存已核驗的節點、attempt 和摘要，候選內容仍依角色格式與工作區權限檢查。

部署與疑難排解見[操作手冊](../guides/corgi-operations-runbook.md)。

## 取消後的派工保護

Whippet 是 B 類消費端。workspace-setup、qa-author 透過 Server 派工。內建 Worker、MCP 接單和第三方 Harness 都不負責 Corgi Outbound 領件，也不傳 execution.stop。Corgi 撰稿只收候選內容，不授予工具或正式發佈權限。

- 未送出且可證明未受理時，可直接取消。可能送達後，Run 鎖、原操作鍵和租約版本阻擋舊結果。取消、逾時、撤權、遠端取消終態均保留原派工，延遲成功不套用。原來源版本或子案不符時不切換到新端點。
- dispatch_attempts.progress.corgi 沿用既有 JSONB。cancelIntent 記錄要求，cancelLookup 表示下一次先查件，cancelAccepted 記錄取消回覆，a2aState 保存上游狀態。送取消前先持久化查回意圖。SSE 只喚醒查詢。無 taskId 時沿用 recovery/v1 與原 messageId，期限到仍不明則轉人工處理。
- binding 來自管理員核對的獨立領件紀錄，與已驗簽的 executor 分開。一般取消沒有完成回條，無法只靠目前 SDK 自動取得可信執行身分。stop 記錄已核對時間，查核異常看 reason 和 agent_audit。只在狀態或證據變化時記錄，避免輪詢重複寫入。
- 程序退出、槽位釋放及業務對帳分開判斷。完整證據轉入 reconciling 階段，派工仍為 cancelling。corgi_capacity 持續占用同來源子案，角色指派與新路由另查工作區同角色的未結派工，撤權仍可執行。逐筆對帳後才關閉，原 Run 不可重播。新工作仍須通過當前授權及輸入檢查。
