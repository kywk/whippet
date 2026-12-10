# 01: Corgi 單軌消費端與 Outbound Session 傳輸層

**What to build:** 更新 Whippet 的 `agentgateway` 獨立傳輸套件，完整對齊 Corgi 單軌 HTTP v1 消費端介面（`/v1/targets`、具型別 `target`、`{task, dispatch?}` 查詢解碼、移除資源租約 `workspace_id`、解析 `Retry-After` 與治理錯誤碼）、移除 `node_direct` 直連模型實作，並將節點連線從已移除的 `/heartbeat` 遷移至 Corgi Outbound Session（WebSocket `/stream` 與 Long-Poll `/poll` 自動退化、心跳續租、`wake` 與 `session_superseded` 處理）。

**Blocked by:** None (can start immediately)

**Status:** done

- [x] `Client.Targets` 呼叫 `GET /v1/targets`（無 query param）回傳 `publication_revision` 與 `targets`（`type`、`id`、`strategy`）；移除舊 `Agents` 方法。
- [x] `Submission` 僅送 `target`（`{type, id}`）、`input`、`idempotency_key`；`Client.Lookup` 解碼包裝物件 `{"task": Task, "dispatch"?: DispatchTrace}`；`Client.Cancel` 維持解碼平鋪 `Task`；新增 `Client.Result`。
- [x] `Client.AcquireResource` 移除 `workspace_id`，僅送 `node_id`、`idempotency_key`。
- [x] `APIError` 解析 `429` 的 `Retry-After`（整數秒），提供 `IsCredentialSuspended()`、`IsProjectSuspended()`、`IsRateLimited()`、`IsAuthFailure()` 輔助方法。
- [x] 刪除 `direct_model.go` 與 `direct_model_test.go`。
- [x] `Node` 移除 `RegisterDirect` 與 `/heartbeat`，實作 Outbound Session 生命週期（`POST /sessions`、優先 WS `/stream`、遇 400/403/426/502 自動降級 `POST /poll`、定期心跳含 `leases` 與 `draining`、接收 `state`/`wake`/`session_superseded`、`DELETE /sessions/{id}` 優雅關閉）。
- [x] 以模擬 HTTP + WS/Long-Poll 伺服器完成 `go test -race -count=1 ./internal/agentgateway/...` 驗證通過。

## Ticket 03 交接

- `Client.Targets(ctx, user)` 回傳 `TargetsResponse`，送件使用 `Target{Type, ID}`，查詢回傳 `TaskLookup`。以 `Client.Result(ctx, user, id)` 取得驗證結果，以 `Client.AcquireResource(ctx, user, node, key)` 取得資源租約。以 `APIError.RetryAfter` 的 `time.Duration` 套用退避。
- `Node.StartSession(ctx, SessionOptions)` 啟動報到及連線，`UpdateHeartbeat(leases, draining)` 更新心跳。控制器透過 `Events()` 對帳 `State` 及處理 `Wake` 提示，再依自身容量和授權呼叫 `Claim` 或 `ClaimTask`。`Wait()` 回報終止原因，`Close()` 完成關閉。
- Corgi `7f273b2` 的 `POST /sessions` 僅接受協定欄位，節點能力、就緒模型與排空狀態由 `/register` 宣告。依 Corgi 節點契約，`session_superseded` 結束舊 Session 並回報終止原因，`session_expired` 重開 Session 並帶入目前管理的租約。
- `go -C services/server test -race -count=1 ./internal/agentgateway/...` 通過，含單軌 HTTP、四種 WebSocket 降級狀態碼、租約更新、被取代、過期重連與關閉。Server 控制器接線由 Ticket 03 驗證。
