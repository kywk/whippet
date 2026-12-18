# 為 Whippet 設定 Corgi 母案與工作區配給

先完成 [Whippet 部署](../../deploy/README.md)。只執行既有 Playwright 測試，或使用直連、外部 Agent 的工作區，可以略過本頁。新增工作區時若已有可用母案，直接從第三節開始。

## 1. Corgi 管理員準備母案

1. 在獨立的 Corgi Workspace 建立 Whippet 專用母 Project 和 Access Client，核發該身分的 Workspace API Key。限定可見母案與資源，開放子案建立權，確認子案上限。其他消費端使用各自的身分與預算。
2. 允許使用 `whippet` 命名空間、申請需求、註冊技能、探索、呼叫、讀回及取消。確認 Gateway HTTPS 信任鏈、節點連線、模型授權與容量。核對成功費價格、預算及執行限制。
3. 準備兩個角色能使用的 Agent 發布，核對輸入與成果格式。驗收時讓發布別名與需求名稱不同，以便發現把兩者混用的錯誤。

## 2. Whippet 站台管理員註冊來源

在站台 Agent 來源新增並啟用 Corgi，開放 `workspace-setup` 和 `qa-author`。Gateway 位址填 HTTPS 根網址，保留 Gateway 自己的部署前綴，不加 `/v1`、查詢字串或帳密。母案填 Project ID 或 slug，指定對應的 Access Client ID。Workspace API Key 只填入機密欄位，由 Server 加密保存。

| 來源面板操作 | 檢查結果 |
| --- | --- |
| 驗證 Manifest | 離線核對 Manifest 1.0、兩項需求、八份技能及 references 摘要。失敗先檢查 Server 的 `WHIPPET_SKILLS_PATH` 與映像版本 |
| 握手與預覽 | 核對母案、身分及缺少的資源，確認無誤才送件 |
| 補送申請 | 只送缺項。由 Corgi 管理員逐項核准命名空間、技能與需求，再預覽確認 |

自動化使用 `POST /api/admin/agent-sources` 建立來源，再對 `POST /api/admin/agent-sources/{sourceId}/register` 分別帶入 `requestId` 與 `action`（`validate`、`plan`、`register`）。每個新操作使用新的請求識別碼。HTTP 200 仍須檢查逐項結果。

## 3. 新工作區選用來源

1. 站台管理員在 Agent 政策授權目標工作區及所需角色。使用 `/api/admin/agent-policy` 時先讀取現況，保留其他工作區授權與預設值。驗收零子案時，先確認沒有預設 Corgi 指派。
2. 工作區管理員在角色指派選取已授權來源。API 先 GET `/api/workspaces/{id}/agent-assignments`，再 PUT `requestId`、`expectedRevision` 與 `assignments`。首次建立回 202 和 `linkId`，由 Server 在背景建案。
3. 在「Corgi 子案」或 GET `/api/workspaces/{id}/corgi-link` 查看進度。未建連結時 `link` 為 null。以 `externalProjectId` 和正式 `projectId` 交叉核對。兩角色共用一案，解除再選沿用原案。不可手建替代案或借母案執行。

## 4. Corgi 管理員配置子案

在正式子案預覽繼承的需求及技能，確認當地資源摘要一致。逐項選擇 Agent 發布、檢查價格與預算，採 `require-online`，套用並啟用配給。子案不另送 Manifest。重新載入管理畫面並比對 Whippet 的 `configured`、`available`、`total` 及 `requirements`。

| 工作區狀態 | 處理 |
| --- | --- |
| 建立中 | 結果不明先精查原案，沿用原鍵和原文。429 等到重試時間，衝突或超限交管理員處理 |
| 待配置、部分可用 | 逐項檢查核准與配給，僅放行可用需求 |
| 不可用 | 分別查配給版本、節點心跳、模型容量與預算。保留既有配給，恢復後再驗新件 |
| 暫停、已封存、無存取權 | 停止送件，核對原案及權限。工作區封存不會自動封存遠端子案 |

有管理設定權限者可 POST `/api/workspaces/{id}/corgi-link/reconcile` 並帶 `requestId`，再讀回連結。一般 QA 只查狀態。換 Key 前先清點未結案工作，來源版本改變會阻擋原任務續用新憑證。已有映射時不可直接更換 Gateway、母案或 Access Client。

最後依[工作區驗收指南](agent-gateway-integration.md)送出實際工作，核對成果、取消與結算。
