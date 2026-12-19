# Corgi Go SDK

Go 1.23+，只用標準函式庫。執行 `go test -race ./...`。

```go
import "github.com/whippet/corgi/sdks/go"

// ctx 是 context.Context，token 由呼叫端提供。
client := corgi.NewClient("https://gateway.example.invalid/gw", token)
page, err := client.ListAgents(ctx, "demo", "")
if err != nil { return err }
agent, err := client.GetAgent(ctx, "demo", "summary")
if err != nil { return err }
result, err := client.SendMessage(ctx, agent, corgi.Object{
    "message": corgi.Object{"messageId": "m1", "role": "ROLE_USER",
        "parts": []corgi.Object{{"text": "整理筆記"}}},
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
- 透過 `FetchJWKS(ctx)` 從可信 Gateway 取得公鑰。以 `corgi.ReceiptURI` 為鍵從 Task 或 Artifact 的 metadata 取出回條，呼叫 `corgi.VerifyReceipt(receipt, jwks, taskId, output)`。output 是簽署時的原始輸出位元組，重新序列化可能改變摘要。只有回傳 true 才代表 Ed25519 簽章、回條欄位、任務與 SHA-256 皆相符。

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

- `ListSubprojects(ctx, p, filters)` 使用 url.Values 指定 externalProjectId、status、limit（預設 50，上限 100）與 cursor。
- `CreateSubproject(ctx, p, externalProjectId, name, key)` 的 key 是必填 Idempotency-Key，重送同一請求時沿用。
- `GetSubproject(ctx, p, id)` 讀取現況。用 `UpdateSubproject(ctx, p, id, name, revision)` 更名，或用 `ArchiveSubproject(ctx, p, id, reason, revision)` 永久封存。若收到 409，先重讀狀態與版號。

管理端另用 `corgi.RevokeAllClientKeys(ctx, base, session, workspace, client, reason)`。session 是具名管理員的 gateway_admin_session 值，client 是 Access Client ID。這會撤銷該工作區內此 Client 所有譜系的 API Key，成功回 204，沒有回應內容。子案封存不會呼叫這項操作。
