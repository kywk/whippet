# 03: Server 多租戶路由、調度、外部接單、瀏覽器租約與韌性整合

**What to build:** 將 `services/server` 全面接入 Ticket 01 的單軌 `agentgateway` 與 Ticket 02 的 `workspace_gateway_configs`：更新 Super Admin 管理 API（支援 `corgiWorkspaceId`/`corgiProjectId`、`agent`/`group` target、`/v1/targets` 預檢、免停機 Key 熱輪替與在途範圍鎖定）、移除 `node_direct` 與全域 Project 環境變數、將調度／外部接單／瀏覽器租約／工具回呼全面改為逐 Workspace 消費端 Client 與 Outbound Session，並實作 `401 credential_suspended`、`403 project_suspended`、`429 rate_limited` 退避與排隊原因寫回。

**Blocked by:** 01, 02

**Status:** ready-for-agent

- [ ] 移除 `cmd/server` 與 `gateway_routing.go` 的全域 `PROJECT_ID`、`PROJECT_KEY`、`MODEL_ROUTE`、`DIRECT_MODELS`；刪除 `gateway_direct_lease.go`、`gateway_direct_lease_test.go`、`gateway_direct_config_test.go`。
- [ ] 更新 `GET/PUT /api/admin/workspaces/{id}/agent-gateway` 對齊 `contracts/corgi-single-track-v1.md`（支援熱輪替、`/v1/targets` 預檢、在途改範圍回 409、絕不回傳明文 Key）。
- [ ] `gateway_dispatch.go`、`gateway_external.go`、`gateway_browser.go`、`gateway_callbacks.go`、`gateway_author_snapshot.go` 全面改用逐 Workspace Client，範圍比對改用 `corgi_workspace_id`/`corgi_project_id`。
- [ ] 支援 `group` 目標派工、實際成員 `assigned_agent_id` 對帳與 `not_sent` 備援重綁。
- [ ] 內嵌受管與外部節點改由 Outbound Session 維持心跳、響應 `wake` 與續租（含外部接單 `renewExternalGateway`）。
- [ ] 實作 `401 credential_suspended`、`401 unauthenticated`、`403 project_suspended`、`429 Retry-After` 退避與健康錯誤狀態寫回，`queued` 狀態寫回 `last_reason_code`。
- [ ] 更新並通過 `gateway_*_postgres_test.go` 與 `go build ./...`、`go vet ./...`。
