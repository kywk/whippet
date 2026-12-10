# Whippet 與 Corgi Agent Gateway 整合

以下連結使用 Whippet 與 Corgi 同層的 checkout。Corgi 的[安裝與自治入口](../../../corgi/README.md)、[HTTP 契約](../../../corgi/contracts/http-v1.md)、[管理前台與樣板](../../../corgi/ui/README.md)隨專案目錄發布。Whippet 前台使用版本化套件，Recruitment 後端使用 HTTP v1。兩個產品可各自更新。

## 單軌部署與回切

本節適用 Corgi `7f273b2`。升級前先將啟用 Gateway 的 Workspace 切至 `draining`。等派工與瀏覽器租約都結清後，再套用 migration 060。[單軌介面契約](../../contracts/corgi-single-track-v1.md)

1. 為每個 Whippet Workspace 建立獨立的 Corgi Project，發布對應的 Agent 或 Group，並領取該 Project 的 Key。[Corgi 維運手冊](corgi-operations-runbook.md)
2. 在 Server 設定 `WHIPPET_AGENT_GATEWAY_URL`、受管節點的 ID／Token、Manager ID 與模型 ID 清單。啟用 MCP 外部接單時另設外部節點 ID／Token，以及與已發布 Agent 相符的 `WHIPPET_AGENT_GATEWAY_EXTERNAL_PROVIDER_ID` 和 `WHIPPET_AGENT_GATEWAY_EXTERNAL_MODEL_ID`。受管節點以 `manager/gateway` 報到，外部節點以 `worker/external` 報到並綁定單一 Project。兩者都需宣告 manifest v2 的 `layered_load` 能力，使用資源時回報載入收據。
3. Super Admin 透過 `PUT /api/admin/workspaces/{id}/agent-gateway` 傳入 `mode=gateway`、`corgiWorkspaceId`、`corgiProjectId`、`projectKey` 與各入口的具型別 target。輪替時透過同一路徑更新 Key，再用 GET 核對 `keyVersion` 與健康狀態。[管理 API 欄位及範例](../../contracts/corgi-single-track-v1.md)
4. 回切時先送 `{"mode":"draining"}`。以 GET 確認 `pendingTasks` 與 `pendingBrowserLeases` 均為零，再送 `{"mode":"legacy"}` 並重讀歷史報告。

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
| A6 | 獨立瀏覽器租約存續時改 Project 回 409。排空後切回 legacy，重讀驗證 Run `3324fb3c-404f-46ba-a2a5-da4775ba1386` 的報告 SHA-256 相同。Migration 060 的未排空拒絕由 PostgreSQL 整合測試驗證。 |

## 舊版整合紀錄

以下保留單軌升級前的契約與歷史驗收資料，重跑新版請使用上節指令。

### 公司 Agent 正式契約與切換

本版依同層 Corgi 的公司 Agent HTTP v1 契約整合，對照版本為 `9e28b36`。平台管理者先建立 Project、以 Whippet 的 Workspace UUID 建立 Workspace，再依用途分配受管撰稿、外部撰稿與瀏覽器驗證 Agent。平台維護能力、模型、計價、工具及節點。需要自訂時，由獲授權的專案管理者在該分配上更新領域指示與核准的 Skill 子集。Whippet 消費端使用限定 Workspace 的 Project key 與原使用者身分。[正式 HTTP 契約](../../../corgi/contracts/http-v1.md) · [平台切換指南](../../../corgi/docs/company-agent-cutover.md)

1. **升級前排空。** 在舊版 Whippet 逐一將使用 Gateway 的 Workspace 設為 `draining`，完成或取消在途撰稿，關閉獨立瀏覽器。確認每個 Workspace 的 `pendingTasks` 與 `pendingBrowserLeases` 都是零，停止舊 Server。備份兩側資料庫、金鑰及配對版本的部署設定。Whippet 遷移 053 會檢查尚未結清的紀錄。原先啟用的 Workspace 在升級後須重新指定獲配 Agent。
2. **確認獲配項目。** 使用該 Workspace 的消費端 key 與 `X-Gateway-User-ID` 查詢 `GET /v1/agents?workspace_id=<UUID>`。Corgi v1 的清單只有 `id` 與 `name`，Whippet 在儲存路由時可確認 ID 是否獲配。請在 Corgi 管理端核對每個 Agent 的能力。內建、Vercel、Pi 的對話撰稿使用 `whippet.author`，MCP 接單使用 `whippet.author.external`，`browserAgentId` 使用 `whippet.browser.verify`。Corgi 依分配排程，Whippet Manager 與 Worker 執行 Playwright 並收集報告。省略 `browserAgentId` 時沿用本機驗證。MCP 獨立瀏覽器的席位仍走資源租約。
3. **啟用路由。** 先部署同版 Whippet Server、Manager 與 Worker，再啟用 `browserAgentId` 或公司撰稿設定。使用 Whippet Agent Bridge 接單時，一併更新 Bridge。舊 Manager 的隔離實測等候 90 秒仍無法完成新版驗證派工。Whippet Super Admin 對 `PUT /api/admin/workspaces/{id}/agent-gateway` 送出下列設定，將範例值替換為該 Workspace 的實際分配。至少提供一個獲配 ID。僅啟用單一路徑時可省略另一個 ID。Whippet MCP bridge 的公司 Agent 對應 `self_managed` 節點，請依該節點註冊的 `model_route=none` 配置，模型額度為零。瀏覽器驗證 Agent 使用與受管節點相容的路由，Corgi 要求配置正模型額度，Playwright 驗證本身不呼叫模型。

   ```json
   {"mode":"gateway","authorAgentId":"whippet-author","externalAgentId":"whippet-external","browserAgentId":"whippet-browser-verify"}
   ```

4. **對帳。** `gateway_routing.go` 保存 Workspace 對應與每筆 Run 的業務輸入。`gateway_dispatch.go` 使用原使用者送件、重試、查詢及取消，`gateway_external.go` 綁定外部 token、attempt 與租約，`gateway_callbacks.go` 查核 Manager 的模型及領域工具請求。送至 `POST /v1/tasks` 的 JSON 僅含 `workspace_id`、`agent_id`、`input: {"run_id":"…"}` 與 `idempotency_key`（同一 Run 沿用同一鍵）。由遠端 task、Whippet Run 與草稿 revision 追至驗證 Run、報告和人工發佈版本。原使用者可核對 `result_ref`。
5. **回切。** 在新版用 `{"mode":"draining"}` 排空，確認上述兩項計數歸零，再送 `{"mode":"legacy"}` 恢復 Whippet 本機派工。以原帳號重讀既有驗證報告。若須回退二進位版本，先保存切換後的任務、報告與計費紀錄並完成對帳，再由兩側管理者使用配對的 Gateway、Whippet、資料庫備份及金鑰復原。舊 Whippet 無法直接讀取新版 Workspace 路由結構。

Whippet 拒絕能力不符的 assignment。當原使用者的可信任務狀態顯示能力錯配，Whippet 會取消該任務並記錄 `gateway_capability_mismatch`。執行中的遠端 attempt 須完成回收後，該 Run 才從 `pendingTasks` 扣除。啟用 `browserAgentId` 後，切換前已派工的本機 author 和已確認的本機 Plan 仍沿原路徑完成自動驗證，沿用既有範圍、版本與 Worker 回收檢查。

### Workspace 路由與任務所有權

公司 Corgi 根網址為 `https://lab-masa.nanshan.com.tw/corgi`。將含 `/corgi` 的完整值放入 Whippet Server 的 `WHIPPET_AGENT_GATEWAY_URL`，SDK 會附加 `/v1`。跨主機連線須信任部署的 TLS CA。驗收請另開獨立 Gateway、Project、Workspace、pool 與 token。

Workspace 的 `mode=gateway` 把撰稿與共用瀏覽器席位交給 Corgi 調度。Workspace 指定獲配的公司 Agent，Corgi 依 Agent 設定解析模型。節點的 `model_route` 則決定每次模型請求由 Gateway 或節點送往 provider。Whippet 的 `builtin`、Vercel、Pi 是撰稿引擎設定，三者都可使用受管模型。

| 正常入口 | 節點與模型 | 租約、結果與核准 |
| --- | --- | --- |
| 對話撰稿 | Server 的受管節點以 `whippet.author` 領件，交給指定 Whippet Manager 啟動 Worker。Worker 的引擎透過 Manager 呼叫 Server 的 model 與 tool-grant callback。原有 `model_route=gateway` 由 Corgi 呼叫 provider。 | Server 維護 Corgi attempt、node ID 與 lease version，另綁定 Whippet Run 和 Manager attempt。Worker 送回 `author.json`，Manager 回報回收，Server 核對原任務與 attempt，登錄 `whippet:<run>:<host-attempt>`、建立候選稿。驗證與人工發佈由 Whippet 處理。 |
| 執行或驗證 Playwright 測試 | Whippet Manager 與測試 Worker 執行腳本，執行腳本本身不需模型。MCP 獨立瀏覽器若選中共用 Manager，Server 先用 Project key 向 Corgi 取得該 node 的資源席位，再通知 Manager 開啟瀏覽器。 | Whippet 保存測試 Run、產物與歷史報告。獨立工作階段由 Server 保存、續約與釋放 resource lease，已綁外部撰稿任務的瀏覽器沿用該 attempt 的席位。 |
| Whippet MCP 領件、互動撰稿 | 外部 Agent 持 Workspace Agent Token 呼叫 Whippet；Server 的獨立 self_managed 節點用 `whippet.author.external` 定向領件，Corgi 依該 Agent 的配置使用零模型配額。模型由外部 Agent 自行提供。 | Server 保存 Gateway attempt，外部 Agent 持 Whippet 領件租約並按時心跳。工具與 `task_submit` 核對 token、Workspace、attempt 及租約。Server 對帳後套用候選稿，取消、過期或不同 token 的提交無法發佈。 |

設定入口在 `services/server/internal/server/gateway_routing.go` 的 `ConfigureAgentGateway` 和 `RunAgentGateway`。後者啟動受管、選配的外部領件控制器與瀏覽器對帳。撰稿租約與結果對帳位於 `gateway_dispatch.go`，外部定向領件位於 `gateway_external.go`，瀏覽器席位位於 `gateway_browser.go`，Manager 身分、工具授權與模型請求檢查位於 `gateway_callbacks.go`。

### 外部接單與主管

Whippet 的 `task_claim`、`task_submit` 服務 Whippet Workspace 內的候選稿流程。接單回 `task: null` 時用原 `requestId` 重試。團隊執行器透過 `team_worker_register`、`team_worker_heartbeat` 向 Whippet 登記，依主管指派與容量領件。這些操作沿用 Whippet MCP 與既有 token。

Corgi 官方 Worker Skill 與 stdio bridge 供使用者直接領取 Corgi 任務時部署。該模式需另核發 `worker/self_managed/external` 身分、限定 `project_ids` 與 `workspace_ids`、配置自己的結果端點與獨占的狀態目錄。每組 node ID/token 只交給一個註冊程序。Whippet 的現有接單流程使用上述 Whippet MCP；受管撰稿的模型支出繼續計入原受管 attempt。[Corgi 外部 Worker 契約](../../../corgi/contracts/worker-mcp-v1.md)

### 公司 Agent 契約隔離驗收結果

使用本版 Whippet Server、Manager、Corgi `9e28b36` 與合成模型，分別執行上列兩條 smoke，再以 `--gateway-binary` 加上 `--external-only` 驗證重啟與舊租約。三組均輸出 `phase=complete`。每次初始化使用獨立 Project、Workspace、憑證與資料庫。

| 驗收項目 | 實際結果 |
| --- | --- |
| 獲配與未獲配 | 已分配 Workspace 可探索三個 Agent；另一個 Workspace 清單為空，同一 Agent ID 送件回 404。消費端嘗試覆寫模型回 400。 |
| 換模與重試 | 切換受管 Agent 模型後重送資料庫保存的原始四欄請求，回同一 task ID；新任務在相同 Agent ID 下使用替換模型。 |
| 撰稿與正式驗證 | 兩條受管路由各以 builtin、Vercel、Pi 產生候選稿並人工發佈；六筆瀏覽器驗證各自對應 Corgi task、Whippet Run 及報告，模型呼叫均為零，另一位使用者查結果皆回 404。 |
| MCP 與回切 | 互動瀏覽器及外部接單完成，跨 token 拒絕，重啟後重領原租約，逾期提交拒絕。取消、回收和回切後重讀舊報告，兩條路由的 SHA-256 均與切換前相同。 |

### 2026-11-30 前版直連模型隔離環境實測

此次直連撰稿由 Whippet 對話建立 Run `fa69f258…9873`，對應 Corgi task `task-2RkXPs…Ytb8`、attempt `attempt-MCqqLc…_6rY`。從 Gateway 的網路命名空間連 fixture provider 遭拒，節點實際送出 2 次，稽核可對應 2 個不同的 request ID，各一筆 reserve、各一筆成功 settle。原使用者取得 `result_ref`，另一位使用者讀取同一 task 回 404。候選稿通過 Playwright 驗證 Run `fa6cd1aa…f55b` 後，人工確認發佈版本 `f499f6eb…cb42`。識別碼只列前後綴。

內建、Vercel 與 Pi 的直連撰稿每筆均有 2 次 provider 呼叫、2 筆放行與 2 筆成功結算，其他使用者均收到 404。取消 Run `7ac5b84f…d34c` 後回切成功，歷史報告 `b35f2736…d727` 雜湊一致。過期 attempt `d1c39b90…1cab` 的提交遭拒。既有 `gateway` 模型出口的代表任務為 `task-obWK6E…lKbc`、`attempt-7QAWUy…td3g`。兩種模式都通過 MCP 瀏覽器互動、領件、跨 token 拒絕與席位回收。變更前另以原版 Whippet Server 和新版 Corgi 執行 `--external-only`，確認重啟後沿用原租約。

以下命令記錄前版驗收使用的執行檔與映像。重跑公司 Agent 契約請依上節從本版原始碼重新建置。

```sh
qa=/private/tmp/whippet-corgi-direct-qa
python3 scripts/test/gateway-whippet-smoke.py \
  --server-binary "$qa/server" --manager-binary "$qa/manager" \
  --worker-image whippet-worker:lab-302b818 --node-direct-image corgi:lab-f7ab2459801a
python3 scripts/test/gateway-whippet-smoke.py \
  --server-binary "$qa/server" --manager-binary "$qa/manager" \
  --worker-image whippet-worker:lab-302b818 --gateway-binary "$qa/gateway"
```

### 公司入口實機驗證條件

在公司網路或 VPN 中，需有受信任的 lab-masa CA、Corgi 管理者核發的專用 Project key 與 node token、可調整該 Workspace 路由的 Whippet Super Admin，以及實際可達 provider 的節點與供應商憑證。先在隔離 Workspace 檢查節點心跳，再以測試使用者走上述撰稿、讀取結果與回切流程；以第二位使用者確認拒絕。同時檢查公司 Gateway 至該 provider 的實際網路政策及拒連證據。本機 smoke 證據僅涵蓋其隔離環境。

## 重跑公司共用資源池驗收

使用隔離的 Gateway、PostgreSQL 與合成資料。以下指令在同一組本機環境變數下執行，三個終端分別維持 Recruitment、Whippet 與驗收協調程序。準備 Gateway 管理 token 檔、實際 Runtime node 執行檔、此次建置的 Whippet Server、Manager 與 Worker 映像。Recruitment 需 Java 25、Maven 與其專案依賴；Whippet 需 Docker、OpenSSL、Python 3 與本機測試資料庫映像。為每次測試產生新的 Project、pool 及工作目錄。

```sh
export GW_ORIGIN=http://127.0.0.1:19474
export GW_RUN_DIR="$(mktemp -d)"
export GW_POOL="joint-$(basename "$GW_RUN_DIR")"
# 依執行環境指定 GW_ADMIN_FILE、GW_NODE、WHIPPET_SERVER、WHIPPET_MANAGER、WHIPPET_WORKER_IMAGE
```

1. 從 Recruitment checkout 啟動正常 Spring 入口。測試程序自行準備合成資料與模型等待點，並把私有測試憑證留在臨時目錄。

   ```sh
   python3 scripts/validation/gw4-applicant-smoke.py --serve --hold-model \
     --gateway "$GW_ORIGIN" --admin-file "$GW_ADMIN_FILE" --pool "$GW_POOL" \
     > "$GW_RUN_DIR/recruitment.json"
   ```

2. 從 Whippet checkout 啟動 Server、Manager 及 Docker Worker。程序先建立既有驗證報告並等候第一筆撰稿的送件訊號。

   ```sh
   python3 scripts/test/gateway-whippet-smoke.py \
     --server-binary "$WHIPPET_SERVER" --manager-binary "$WHIPPET_MANAGER" \
     --worker-image "$WHIPPET_WORKER_IMAGE" --gateway-origin "$GW_ORIGIN" \
     --gateway-admin-token-file "$GW_ADMIN_FILE" --pool-id "$GW_POOL" \
     --before-author-ready-file "$GW_RUN_DIR/ready" --start-author-file "$GW_RUN_DIR/start"
   ```

3. Recruitment 輸出就緒資訊後，從 Whippet checkout 執行協調程序。它將測試池設為一席，從 Recruitment API 送出唯讀任務，等它取得席位後讓 Whippet 使用者從對話入口送出撰稿要求，再依排隊與回收狀態完成兩端驗收。

   ```sh
   python3 scripts/test/gateway-joint-products.py --gateway "$GW_ORIGIN" \
     --admin-file "$GW_ADMIN_FILE" --node "$GW_NODE" \
     --recruitment-info "$GW_RUN_DIR/recruitment.json" \
     --before-author-ready-file "$GW_RUN_DIR/ready" --start-author-file "$GW_RUN_DIR/start"
   ```

協調程序成功會印出兩個 task ID 與排隊原因。Whippet 程序會繼續驗證三種引擎的發佈流程、MCP 互動與接單、取消回切與歷史報告，最後輸出 `"phase":"complete"`。兩個程序都完成後可停止 Recruitment fixture。測試資料庫內保留稽核識別供對帳。

## 2026-11-29 驗收紀錄

兩個產品各用自己的 Project key、節點憑證與執行能力，共用容量為 1 的池。模型回應使用合成供應商。Recruitment 透過正常入口取得指定合成應徵資料的 `stage=S3`，日誌與稽核的敏感標記命中 0。Whippet 經真實 Manager、Worker 及 Playwright 驗證，完成下列流程。

| 入口 | 實際證據 |
| --- | --- |
| 雙產品競爭 | Recruitment `task-C4azGIIfDMbitqDel8Orr_EEpDZrXMjPqwNZcb6VhTQ` 占席，Whippet `task-oqKEdcEXYb0_o61f8SaXBvDy8kZvNVVBTFMBDxi45pI` 回報 `capacity_exhausted`。回收後兩筆皆成功。兩側持自己的 key 查另一個 task 都回 404。 |
| 內建、Vercel、Pi | 正常撰稿、工具授權、錯使用者 404、Playwright 驗證及人工發佈均通過。內建 Run `bb4192af-c26e-4f3e-880f-04d4e5305065`；Vercel 驗證 Run `ad47d0d6-4efa-42d4-b006-7ca12465c78e`；Pi 驗證 Run `68dbe68f-9f8f-48e9-8957-a915a8a97ff4`。 |
| MCP 互動 | session `b7232aee-07e8-4775-9579-6b88db97f2e6` 成功占用並回收席位，跨 Token 拒絕。 |
| 自管 MCP 無瀏覽器 | 最後整合任務 `task-bUUrVvlKuPkuSobi_MMw3G-E78FPb4jO411y2QOMM48` 經 Gateway 定向 claim。定向隔離驗證另確認零席拒領、重啟後沿用原租約及 Team 路由無法繞過配額。 |
| MCP 接單 | attempt `b133fd09-71e1-4565-8f95-266269006efa` 領取、工具操作與正式驗證成功，跨 Token 拒絕，瀏覽器已回收。 |
| 回切 | 從 Whippet 取消在途任務，在途數歸零後切回，歷史驗證報告 `58183cac-f935-4bf4-ac9c-26973fe96758` 雜湊一致。 |
