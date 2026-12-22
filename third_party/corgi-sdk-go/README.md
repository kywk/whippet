# Corgi Go SDK

Go 1.23+，只用標準函式庫。執行 `go test -race ./...`。

範例的 messageID 由呼叫端為每個新操作產生並先保存。已知 task.id 時直接查件。只有已確認支援冪等的本地首次派工，才可在任務保留期間沿用原鍵與相同內容重送。異內容衝突應停止重試。詳見[首次送件與重送](../../docs/guides/consumer-integration.md#首次送件與重送)。

本地重播仍檢查授權與速率，取回原任務不占第二個併發名額。遇到 429 請依 `Retry-After` 等待並查原鍵。呼叫方式與預設值不變。

```go
import "github.com/whippet/corgi/sdks/go"

// ctx 是 context.Context，token 由呼叫端提供。
client := corgi.NewClient("https://gateway.example.invalid/gw", token)
page, err := client.ListAgents(ctx, "demo", "")
if err != nil { return err }
agent, err := client.GetAgent(ctx, "demo", "summary")
if err != nil { return err }
result, err := client.SendMessage(ctx, agent, corgi.Object{
    "message": corgi.Object{"messageId": messageID, "role": "ROLE_USER",
        "parts": []corgi.Object{{"data": corgi.Object{"text": "整理筆記"}}}},
})
if err != nil { return err }
// 以 page.ETag 快取，從 result["task"] 取得任務。
```

探索以外的業務回應使用 `corgi.Object`。用 `errors.As` 取得 `*corgi.ProblemDetail`。

## 探索與 A2A 1.0

Gateway URL 保留部署前綴，省略 /v1。預設請求逾時 30 秒，不跟隨重新導向、不自動重試。呼叫端管理 Bearer 權杖。HTTP 錯誤保留 RFC 9457 的 type、title、status、detail、instance 與原始 JSON，type 預設為 about:blank，status 取自 HTTP 回應。

- `ListAgents(ctx, projectIdOrSlug, etag[, cursor])` 回傳 Data、ETag、NotModified。首次省略條件值（Go 傳空字串，Java 傳 null）。304 沒有資料，沿用同一身分、專案與分頁的快取。下一頁使用 nextCursor。
- `GetAgent(ctx, projectIdOrSlug, alias)` 取得 alias 與 cardUrl。呼叫端負責驗證 Agent Card 簽章與支援的 HTTP+JSON 介面。輔助方法依 Gateway 固定名片路徑檢查來源、部署前綴及別名，保留正式專案 ID。
- `SendMessage(ctx, agent, body)` 接受完整 A2A 請求。取得 task.id 後呼叫 `GetTask(ctx, agent, id)` 或 `CancelTask(ctx, agent, id)`。預設要求 receipt/v1，不自動輪詢。
- 透過 `FetchJWKS(ctx)` 從可信 Gateway 取得公鑰。以 `corgi.ReceiptURI` 為鍵從 Task 的 metadata 取出回條，呼叫 `corgi.VerifyReceipt(receipt, jwks, taskId, output)`。JSON 成果的 output 取 HTTP 回應中 `artifacts[].parts[].data` 值本身的原始 UTF-8 位元組。Gateway 已排序物件鍵並移除多餘空白，重新序列化可能改變摘要。只有回傳 true 才代表 Ed25519 簽章、回條欄位、任務與 SHA-256 皆相符。

## A2A SSE 串流

`body` 使用上方傳送訊息的完整請求格式。SDK 以 `POST /v1/message:stream` 呼叫 Agent 的 HTTP 端點，自動帶入 Bearer 權杖、A2A 1.0 與 receipt/v1。每個事件的多行 `data` 以換行合併後解析為 JSON，略過心跳與 `event` 欄位。

在第一次請求前設定 `HTTPClient` 和 `Timeout`。SDK 複製 HTTP 用戶端設定，固定禁止重新導向，並以 `Timeout` 覆蓋原逾時。計時涵蓋整段串流，設為 0 可改由 context 控制。非 2xx 回傳 `*corgi.ProblemDetail`。讀完或提早退出都要呼叫 `Close()`。

```go
client := corgi.NewClient(base, token)
client.HTTPClient = &http.Client{Transport: http.DefaultTransport}
client.Timeout = 5 * time.Minute
stream, err := client.StreamMessage(ctx, agent, body)
if err != nil { return err }
defer stream.Close()
for {
    event, err := stream.Next()
    if err == io.EOF { break }
    if err != nil { return err }
    fmt.Println(event)
}
```

## 子專案與授權

使用 Workspace API Key。p 為母案 ID 或 Slug，id 為子案正式 ID。

建立子案後，建立時使用的 API Key 可立即用回傳的子案 ID 探索及呼叫母案已核准、啟用的目標。受管任務沿用發布來源的節點資格，任務與回條仍歸子案。其他 Key 不會自動取得子案權限。子案不能再建立子案。

- `ListSubprojects(ctx, p, filters)` 使用 url.Values 指定 externalProjectId、status、limit（預設 50，上限 100）與 cursor。
- `CreateSubproject(ctx, p, externalProjectId, name, key)` 的 key 是必填 Idempotency-Key，重送同一請求時沿用。
- `GetSubproject(ctx, p, id)` 讀取現況。用 `UpdateSubproject(ctx, p, id, name, revision)` 更名，或用 `ArchiveSubproject(ctx, p, id, reason, revision)` 永久封存。若收到 409，先重讀狀態與版號。

管理端另用 `corgi.RevokeAllClientKeys(ctx, base, session, workspace, client, reason)`。session 是具名管理員的 gateway_admin_session 值，client 是 Access Client ID。這會撤銷該工作區內此 Client 所有譜系的 API Key，成功回 204，沒有回應內容。子案封存不會呼叫這項操作。

## A2A recovery v1

- `client.SupportsRecovery(ctx, agent)` 讀取 Gateway 同來源的 Agent Card，檢查 `capabilities.extensions[]` 是否宣告 `https://corgi.internal/ext/recovery/v1`，且 params 的 `lookupByMessageId` 為 true、`retention` 為 `taskLifetime`。只有可證實為本地 outbound 的 Agent 才應宣告。SDK 檢查宣告，名片驗簽仍由呼叫端負責。
- `client.GetTaskByMessageID(ctx, agent, messageID)` 每次先查名片，未支援即報錯。傳入原始 messageId，SDK 以 UTF-8 無填充 base64url 寫入 `Corgi-Message-Id`，帶上擴充 URI 呼叫 `GET /v1/tasks?pageSize=1`。回應須在 `A2A-Extensions` 回顯 URI，且 `Corgi-Lookup` 為 found 搭配一筆 Task，或 unknown 搭配空陣列。前者回傳 Task，後者回傳 `nil, nil`。缺欄或不一致會報錯。查無、已刪除或結果未知都無法證明未受理，請勿自動重送。
- 已知 Task ID 時，直接用 `client.SubscribeToTask(ctx, agent, id)` 送出 `POST /v1/tasks/{id}:subscribe` 與空物件 `{}`，不查名片能力。串流格式與傳送訊息的 SSE 相同。沿用 Client.Timeout 和 ctx，結束時呼叫 stream.Close()。

### 取消後查證

以 `corgi.ConfirmedStop(task, taskId, attemptId, nodeId)` 核對可信 Gateway 查回的 Task 和預期執行識別碼。僅取消成功或缺任一觀測時回傳 false，保留待確認。詳見 [stop/v1](../../contracts/a2a.md#outbound-停止查證-stopv1)。
