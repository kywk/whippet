# Corgi 單軌整合

1. 為每個 Whippet Workspace 建立獨立的 Corgi Project，發布對應的 Agent 或 Group，並領取該 Project 的 Key。[Corgi 維運手冊](corgi-operations-runbook.md)
2. 在 Server 設定 `WHIPPET_AGENT_GATEWAY_URL`、受管節點的 ID／Token、Manager ID 與模型 ID 清單。啟用 MCP 外部接單時另設外部節點 ID／Token，以及與已發布 Agent 相符的 `WHIPPET_AGENT_GATEWAY_EXTERNAL_PROVIDER_ID` 和 `WHIPPET_AGENT_GATEWAY_EXTERNAL_MODEL_ID`。受管節點以 `manager/gateway` 報到，外部節點以 `worker/external` 報到並綁定單一 Project。兩者都需宣告 manifest v2 的 `layered_load` 能力，使用資源時回報載入收據。
3. Super Admin 透過 `PUT /api/admin/workspaces/{id}/agent-gateway` 傳入 `corgiWorkspaceId`、`corgiProjectId`、`projectKey` 與各入口的具型別 target。輪替時透過同一路徑更新 Key，再用 GET 核對 `keyVersion` 與健康狀態。[管理 API 欄位及範例](../../contracts/corgi-single-track-v1.md)

## 重跑單軌驗收

在 Whippet checkout 執行，使用同層的 Corgi checkout、Docker 及測試專用的本機環境。

```sh
GW_BUILD="$(mktemp -d)"
go -C services/server build -o "$GW_BUILD/whippet-server" ./cmd/server
go -C services/manager build -o "$GW_BUILD/whippet-manager" ./cmd/manager
go -C ../corgi build -o "$GW_BUILD/corgi" ./cmd/gateway
docker build -t whippet-worker:corgi-smoke -f runtimes/worker/Dockerfile .
python3 scripts/test/gateway-whippet-smoke.py \
  --server-binary "$GW_BUILD/whippet-server" --manager-binary "$GW_BUILD/whippet-manager" \
  --worker-image whippet-worker:corgi-smoke --gateway-binary "$GW_BUILD/corgi" \
  --corgi-root ../corgi --company-snapshot
```

### 2026-12-10 單軌實測結果

在 Whippet Server `085e6c5`、Corgi `7f273b2`、真實 Manager 與 Docker Worker 上，以 `--company-snapshot` 完整執行，輸出 `phase=complete`。測試使用合成模型與兩個獨立 Project，fixture ID 為 `5aa92d293b11`。

| 案例 | 實測結果 |
| --- | --- |
| A1 | 兩個 Project 的撰稿與瀏覽器驗證均完成，跨 Project 與跨使用者讀取回 404，MCP 拒絕異 Token 操作。 |
| A2 | 在同一 builtin profile 下重排 ordered Group，後續任務改用 `synthetic-next`，保留舊派工快照。 |
| A3 | 在途輪替至 Key 版本 2，401 與 403 恢復後以原冪等鍵續送。429 遵守 10 秒退避，另一 Project 仍可送件。 |
| A4 | 兩節點取得 WS 101，分別遇到 426、502 後以 Long-Poll 續租。Corgi 重啟後核對原 MCP attempt 與租約版本 1，完成後資源池占用歸零。 |
| A5 | builtin、Vercel、Pi 與 Playwright 都產生驗證結果，MCP 完成互動瀏覽器及外部領交任務。 |
