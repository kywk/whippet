# 設定 Corgi v2 母案與工作區子案

未選用 Corgi 的站台可直接使用直連模型或外部 Agent。升級前先結清舊派工，保留工作區映射與資料庫備份，並同步更新 Server 與 Web。

## 連線準備

Gateway URL 保留部署前綴，省略 SDK 自動加入的 `/v1`。從 Server 容器確認 DNS、連線與憑證主機名稱。私有 CA 依[部署指南](../../deploy/README.md#gateway-使用-lab-ca)掛載，或使用 [Lab Masa 設定](../../deploy/lab-masa/README.md)。TLS 信任根用於驗證 Gateway，JWKS 用於驗證任務回條。

## 站台管理員

1. 請 Corgi 管理員在既有母案發布 `workspace-setup` 和 `qa-author`，開放 Agent 探索、子案建立與查詢、A2A 送查取消及 JWKS。永久封存另需遠端授權。
2. 在站台 Agent 來源新增 Corgi，輸入 HTTPS Gateway（如 `https://gateway.example.com/gw`）、母案 ID 或代稱與 Workspace API Key。Access Client 識別碼僅供記錄。限制可使用的工作區和角色。
3. 儲存後按「檢查連線」。ListAgents 失敗先查前綴、TLS 和金鑰權限。缺少別名時核對母案發布狀態。JWKS 失敗時確認 Gateway 可提供 Ed25519 驗簽公鑰。診斷不修改遠端資源。呼叫 `POST /api/admin/agent-sources/{sourceId}/diagnose` 時，即使 HTTP 200 也須確認 `ok=true` 及 REST Discovery、兩個別名與 JWKS 均通過。

## 工作區管理員

首次將角色指派給 Corgi 後，等待背景建立子案。兩個角色共用同一子案。記下外部代號與正式 ID，請 Corgi 管理員在該子案發布所需別名，再按「重新核對」。

| 畫面狀態 | 處理方式 |
| --- | --- |
| 建立中 | 若上次回應遺失，系統會先查詢外部代號。保留原請求與金鑰設定。 |
| 待配置、部分可用 | 查看兩個 A2A 別名各自的可用性。母案診斷成功不保證子案可派工。 |
| 不可用、暫停、無存取權 | 查子案狀態、發布及來源授權。恢復後重新核對，勿另建子案。 |
| 已封存 | 停止新派工，保留原映射供對帳。 |

解除指派或封存 Whippet 工作區都不會自動封存遠端子案。確定已結清任務且不再使用該子案時，按「永久封存子案」，核對 ID 並輸入原因。此操作無法復原。若版本衝突，重新核對後再決定是否封存。

## 派工驗收

用 `GET /api/workspaces/{id}/corgi-link` 核對來源、正式子案 ID 與別名。重新核對使用同一路徑加 `/reconcile`，以 POST 送出含唯一 `requestId` 的 JSON。結果不明時保留原請求識別碼。

分別送出設定與撰稿任務，記錄 A2A 的 taskId 和 contextId。遇到 `receipt_invalid` 時核對 Gateway JWKS、簽署金鑰識別碼、任務 ID 和原始輸出摘要。缺少或無法驗證 receipt/v1 時停止套用，勿手動重送結果不明的派工。

參閱[驗收步驟](agent-gateway-integration.md)與[管理 API](../../contracts/corgi-consumer-sdk-v2.md)。

## 取消與人工對帳

先升級 Gateway 至 87243496 或已包含兩項修正的版本，再升級受管 Outbound Worker，最後整批切換 Whippet Server 與 Web。避免舊 Server 同時取件。無資料庫 migration。升級前盤點舊版已關閉的取消派工，確認無殘留程序和副作用才開放新派工。舊紀錄不會自動重開。

1. 從 Run 狀態和 agent_audit 的 corgi.cancel_requested、corgi.stop_check、corgi.reconciliation_required 追查。取消成功只代表 API 回覆。已知 taskId 的缺證、拒權、斷線或時間異常會定期查回，通常間隔 30 秒，遵守更長的 Retry-After。重新整理只讀取 Whippet 狀態。確認 Gateway 信任根、原授權、時間同步和監督程序回報。識別不符時查原執行紀錄，勿從待驗資料複製識別碼。
2. 經授權的資料庫操作員使用下列唯讀查詢。不要匯出完整 progress、金鑰或任務輸入。以工單保存核對依據，逐筆處理所有相關工作。

```sql
SELECT d.workspace_id, a.run_id, d.source_id, d.source_version,
       a.progress #>> '{corgi,projectId}' AS project_id,
       a.corgi_operation_key AS message_id, a.remote_task_id AS task_id,
       a.progress #>> '{corgi,reason}' AS reason, a.progress #> '{corgi,stop}' AS stop
FROM dispatch_attempts a JOIN agent_dispatches d USING (run_id)
WHERE a.corgi_operation_key IS NOT NULL AND a.state <> 'closed';
```

3. 只有受信本地 Outbound 且可獨立核實唯一領件時，才從監督程序領件紀錄取得 attemptId、nodeId。供資料庫操作員使用的工具在 services/server 下以 `go build -o ~/workspace/corgi-reconcile ./cmd/corgi-reconcile` 建置。透過既有安全方式提供專用 DATABASE_URL，以標準輸入傳一筆 JSON 給工具。下列為欄位示意，請用實際查核值取代。ticket 只填工單代號。

```json
{
  "action": "bind", "ticket": "OPS-123", "workspaceId": "<workspace UUID>",
  "runId": "<run UUID>", "sourceId": "<source UUID>", "sourceVersion": 1,
  "projectId": "<child>", "messageId": "<original message>", "taskId": "<original task>",
  "attemptId": "<supervisor attempt>", "nodeId": "<managed node>"
}
```

4. bind 只接受已取消的遠端任務，綁定後排入查回，不可覆寫。看到 corgi_release_pending 時等候槽位回報。只有 corgi_stop_confirmed 才能進入結案。先逐一核對子任務、外部操作、已產出成果與業務冪等性。全部釐清後，沿用原識別，改用 action 為 settle，另加 `"childrenSettled": true, "effectsSettled": true, "resultsReviewed": true`。工具按資料庫帳號與工單留下 corgi.stop_bind、corgi.stop_settle。結案釋放本地名額，佇列後續工作可繼續，但不會重送原任務。另開新操作前重新核對授權與輸入版本。
5. Direct、遠端、多次嘗試、舊版缺證、未支援回報、來源已變更、無可信識別或晚到成果衝突，均不得推定安全。缺證時向原 Gateway 與節點管理員追查，衝突或誤綁時保持封鎖並升級處理。工具無強制解鎖功能，禁止改寫資料庫假造證據。回退前停止派工、保存未結清單，未完成對帳時勿讓舊版排程器取得這些工作。
