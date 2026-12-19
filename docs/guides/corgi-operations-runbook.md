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
