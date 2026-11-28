# Agent Gateway 雙產品整合

以下連結使用 Whippet 與 Gateway 同層的 checkout。Gateway 的[安裝與自治入口](../../../agent-gateway/README.md)、[HTTP 契約](../../../agent-gateway/contracts/http-v1.md)、[管理前台與樣板](../../../agent-gateway/ui/README.md)隨專案目錄發布。Whippet 前台使用版本化套件，Recruitment 後端使用 HTTP v1。兩個產品可各自更新。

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
