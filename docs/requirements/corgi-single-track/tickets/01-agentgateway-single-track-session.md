# 01: Corgi 單軌消費端與 Outbound Session 傳輸層

**What to build:** 更新 Whippet 的 `agentgateway` 獨立傳輸套件，完整對齊 Corgi 單軌 HTTP v1 消費端介面（`/v1/targets`、具型別 `target`、`{task, dispatch?}` 查詢解碼、移除資源租約 `workspace_id`、解析 `Retry-After` 與治理錯誤碼）、移除 `node_direct` 直連模型實作，並將節點連線從已移除的 `/heartbeat` 遷移至 Corgi Outbound Session（WebSocket `/stream` 與 Long-Poll `/poll` 自動退化、心跳續租、`wake` 與 `session_superseded` 處理）。

**Blocked by:** None (can start immediately)

**Status:** ready-for-agent

- [ ] `Client.Targets` 呼叫 `GET /v1/targets`（無 query param）回傳 `publication_revision` 與 `targets`（`type`、`id`、`strategy`）；移除舊 `Agents` 方法。
- [ ] `Submission` 僅送 `target`（`{type, id}`）、`input`、`idempotency_key`；`Client.Lookup` 解碼包裝物件 `{"task": Task, "dispatch"?: DispatchTrace}`；`Client.Cancel` 維持解碼平鋪 `Task`；新增 `Client.Result`。
- [ ] `Client.AcquireResource` 移除 `workspace_id`，僅送 `node_id`、`idempotency_key`。
- [ ] `APIError` 解析 `429` 的 `Retry-After`（整數秒），提供 `IsCredentialSuspended()`、`IsProjectSuspended()`、`IsRateLimited()`、`IsAuthFailure()` 輔助方法。
- [ ] 刪除 `direct_model.go` 與 `direct_model_test.go`。
- [ ] `Node` 移除 `RegisterDirect` 與 `/heartbeat`，實作 Outbound Session 生命週期（`POST /sessions`、優先 WS `/stream`、遇 400/403/426/502 自動降級 `POST /poll`、定期心跳含 `leases` 與 `draining`、接收 `state`/`wake`/`session_superseded`、`DELETE /sessions/{id}` 優雅關閉）。
- [ ] 以模擬 HTTP + WS/Long-Poll 伺服器完成 `go test -race -count=1 ./internal/agentgateway/...` 驗證通過。
