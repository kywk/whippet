# Corgi v2 消費端架構

Server 的 [internal/corgi](../../services/server/internal/corgi/) 負責[SDK 契約](../../contracts/corgi-consumer-sdk-v2.md)。assembly 注入資料庫、來源金鑰解封及既有撰稿結果套用流程。Web 只呼叫 Whippet 管理 API。

## REST Discovery 與自動 Subproject

[內附 SDK](../../third_party/corgi-sdk-go/README.md) 在 Gateway 前綴後加入 `/v1`。以 `/projects/{project}/agents` 分頁探索，按別名取得路由。子案由母案的 `/projects/{parent}/subprojects` 建立，外部代號固定為 `whippet-<工作區 UUID>`。

- 母案診斷每次讀取最新來源設定，依序探索別名及取得 JWKS。沒有常駐母案連線。
- corgi_links 以工作區為單位保存建立意圖、原始名稱、母案、外部代號和建立鍵。背景程序取得短租約後才建立子案。已知正式 ID 後只核對既有案，封存後停止週期查詢。
- 子案狀態先依 GetSubproject 判斷封存或暫停，其餘由 ListAgents 的兩個角色別名決定可用性。新工作再以 GetAgent 取得實際路由。

## 標準 A2A 1.0 HTTP+JSON 與 receipt/v1

在正式子案的 `/projects/{id}/agents/{alias}/http/v1/` 下使用 `POST message:send`、`GET tasks/{taskId}` 和 `POST tasks/{taskId}:cancel`。要求 `A2A-Version: 1.0` 與 `A2A-Extensions: https://corgi.internal/ext/receipt/v1`。

- dispatch_attempts 固定來源版本、映射、別名、messageId、輸入與期限。送件前重驗權限，送件後保存 taskId 和 contextId。重啟後查回原任務。取消優先於晚到的成功。
- 完成時保留原始回應位元組以驗證 receipt/v1。Server 從 Task 或 Artifact metadata 取得回條，以 `/v1/.well-known/jwks.json` 的 Ed25519 公鑰核驗 JWS、taskId 與原始內容 SHA-256。通過後僅保存已核驗的節點、attempt 和摘要，候選內容仍依角色格式與工作區權限檢查。

部署與疑難排解見[操作手冊](../guides/corgi-operations-runbook.md)。
