# Whippet 部署

[English](README.md) | 繁體中文

[通用人工發布與預檢](release.md) · [本機啟動](#本機啟動) · [Server TLS](../services/server/README.zh-TW.md#compose-https) · [Manager](../services/manager/README.zh-TW.md) · [Corgi 設定](../docs/guides/corgi-operations-runbook.md) · [外部 AI 唯讀入口](interactive.md)

## 準備與啟動

1. 預設從專案根目錄建置同一版 Server、Web、Manager 與 Worker。若只更新 Web，先確認 Server API、共用契約及設定相容，分別記錄兩個實際映像與提交，再驗登入、深連結及即時連線。Server 建置時需能下載[Corgi Go SDK v0.1.0](https://github.com/kywk/corgi/tree/sdks/go/v0.1.0/sdks/go)，建置內容須含 `runtimes/worker/skills`。離線部署先備妥這四個映像、PostgreSQL、Flyway 及相符的 migration 檔。
2. 新環境使用獨立資料庫、資料卷及工作目錄。以 `sh deploy/init-local.sh` 初始化本機設定。正式部署另備管理憑證、Manager Token 和保管庫主金鑰，保護設定檔。主金鑰用 `WHIPPET_SECRET_MASTER_KEY` 或掛載唯讀檔並指定容器內的 `WHIPPET_SECRET_MASTER_KEY_FILE`，還原時須能取得原金鑰。
3. 使用 `compose.server.yml`，確認 PostgreSQL 健康、Flyway 成功、Server 就緒及 Web 可用。正式環境略過 local 種子覆寫檔。對外使用 HTTPS，`WHIPPET_PUBLIC_ORIGIN` 只填協定、主機及必要連接埠。管理機密需受保護的連線，反向代理終止 TLS 時也要確認 Server 端傳輸。
4. 使用 `compose.runner.yml` 啟動 Manager。Worker 是建置目標，由 Manager 按任務建立。核對 Manager 上線、可寫入工作目錄及一般測試報告。使用受管撰稿或瀏覽器時依需求開啟 `WHIPPET_MANAGED_AUTHOR`、`WHIPPET_MANAGED_BROWSER` 並使用 HTTPS `SERVER_URL`。
5. 選用 Corgi 時，另確認 Server 信任 Gateway 憑證，再按[新工作區流程](../docs/guides/corgi-operations-runbook.md)建立來源並檢查兩個 A2A 別名與 JWKS。Gateway、母案和 Key 由站台管理。未選用的工作區不用建立子案。

Web 到 Server 使用 TLS 時，設定 `WHIPPET_SERVER_TLS_DIR` 和 `WHIPPET_SERVER_CA_PATH`，在基本 Compose 檔後疊加 `compose.server.tls.yml`。憑證須涵蓋 Web 使用的上游名稱。Manager 使用私有 CA 時加上 `compose.runner.ca.yml`。外層入口另配公開 HTTPS。

## 本機啟動

需求：Docker Engine／Docker Desktop／OrbStack、Docker Compose v2 以上及 `openssl`。從 repo 根目錄執行：

```sh
# 產生部署 token、資料庫密碼、保管庫金鑰與持久工作目錄，保留既有 .env。
sh deploy/init-local.sh

# 建置正式服務映像。程式更新後請重跑建置。
docker compose --env-file deploy/.env -f deploy/compose.server.yml build server web
docker compose --env-file deploy/.env -f deploy/compose.runner.yml build manager worker
docker compose --env-file deploy/.env -f deploy/compose.server.yml pull postgres migrate

# 啟動本機範例環境。用 local 覆寫檔讓 Server 等到種子資料載入成功。
docker compose --env-file deploy/.env -f deploy/compose.server.yml \
  -f deploy/compose.server.local.yml --profile local up -d --no-build --wait
docker compose --env-file deploy/.env -f deploy/compose.runner.yml -f deploy/compose.runner.local.yml up -d --no-build manager
```

首次建置需要 Docker 基底映像與鎖定依賴。啟動順序為 PostgreSQL 就緒 → Flyway `migrate` 成功 → local `seed-local` 成功 → Server 就緒 → Web。Server 啟動時核對 Flyway schema 版本，Manager 依任務啟動 Worker。

開啟 **http://localhost:18080**，以預選的 **QA User** 登入，選擇「固定頁面：成功範例」並執行。要管理角色、Workspace 或 MCP Token，請在登入前切換身分。Server readiness 為 **http://localhost:18081/readyz**。Web／Server 綁定 `127.0.0.1`，PostgreSQL 留在 Compose 網路。[角色與權限](../contracts/whippet-v1.md)

「固定頁面：斷言失敗範例」會刻意產生 `failed`，用於確認失敗狀態與報告。兩份腳本都透過 `page.setContent` 使用本機 HTML。固定開發身分來自 local 種子資料，預設選擇身分即可登入。若設定 `WHIPPET_ADMIN_TOKEN`，登入時需輸入該管理 key。撰稿需指派可用的 Agent 來源。已發佈的 Playwright 測試可直接執行。

停止時保留資料庫、報告與 runner journal。再次啟動可重跑上方兩條 `up` 指令。

```sh
docker compose --env-file deploy/.env -f deploy/compose.runner.yml -f deploy/compose.runner.local.yml stop manager
docker compose --env-file deploy/.env -f deploy/compose.server.yml \
  -f deploy/compose.server.local.yml --profile local stop
```

`deploy/.env` 與 `deploy/.local/` 留在本機。保留原本的資料庫密碼、部署 token、保管庫金鑰、Manager ID 與 journal。需要隔離另一套部署時，可在首次初始化指定 `WHIPPET_PROJECT_NAME`、`WHIPPET_RUNNER_PROJECT_NAME` 與 `WHIPPET_IMAGE_TAG`。兩個專案透過 `<WHIPPET_PROJECT_NAME>-control` 連線。共用同一主機時，每套部署也須使用各自的連接埠。

## 正式 Compose 部署

下列指令適用於根路徑、獨立 Web 的基本部署。對外開放、使用子路徑或設定 Corgi 前，先依[部署指南](#準備與啟動)準備 TLS、機密及建置參數。

```sh
docker compose --env-file deploy/.env -f deploy/compose.server.yml up -d --no-build --wait
```

Flyway 在空庫依序套用 V1 至 V4，已有相符舊版的資料庫只套用後續版本。正式環境的 Workspace、測試與開發身分起始為空。切換 profile 不會清除既有資料。要清除本機範例環境的資料庫並重新載入種子，請先停止 Manager，再執行 `sh scripts/db/reset-local.sh`。此指令會清空目前 `deploy/.env` 指向的資料庫。

Manager 若與 Server 共用 Docker daemon，沿用上方本機 runner 啟動指令。部署在其他主機時，設定該主機的 `SERVER_URL`、相同的 `MANAGER_TOKEN` 與可寫入的 `WORK_DIR`，只使用 `compose.runner.yml`。使用私有 CA 時加上 `compose.runner.ca.yml`。 [Manager 部署](../services/manager/README.zh-TW.md#建置與啟動) · [Compose HTTPS 設定](../services/server/README.zh-TW.md#compose-https)

若由同一個 Server 程序提供 Web，可將前端建置輸出放進應用映像，並以 `WHIPPET_WEB_ROOT` 指定靜態檔案目錄。`WHIPPET_WEB_PORT` 預設為 80；API 仍使用既有的 `PORT` 與 TLS 設定。啟用 Web 後，內建健康檢查會一併檢查首頁與 API readiness。

## Gateway 使用 Lab CA

[Lab Masa 離線部署](lab-masa/README.zh-TW.md)已將公開 CA 憑證包唯讀掛入 Server。一般 Compose 的 `compose.server.tls.yml` 只替 Web 配置信任上游的 CA。若 Gateway 採私有 CA，另在 Server 掛載包含所需信任根的公開 PEM，設定容器內的 `SSL_CERT_FILE` 指向該檔案。重新建立 Server 後，驗證母案 REST Discovery、JWKS、首次指派自動建立子案及[標準 A2A 與回條驗收](../docs/guides/agent-gateway-integration.md#工作區驗收)。

## 部署在子路徑

以下以同源的 `/qa/` 為例。預設 Web 映像使用根路徑，Compose 的建置參數固定為 `/api`。子路徑需同時改 Vite 靜態資源基底與 API 基底。在 `apps/web` 使用已安裝的專案依賴建置：

```sh
npm run typecheck
VITE_API_BASE_URL=/qa/api npm exec --offline -- vite build --base=/qa/
```

將這份 `dist/` 部署到 Web 靜態根目錄，或包入應用映像並指定 `WHIPPET_WEB_ROOT`。確認啟動時使用這份產物，避免預設 Dockerfile 重新建置為根路徑。只改執行期環境變數無法改寫已建置的 JS。

| 外部入口 | 反向代理與驗收 |
| --- | --- |
| `/qa/` | 將 `/qa` 導向帶尾斜線的首頁。送往上游時只移除一次前綴。確認重新整理、JS、CSS 均成功，缺失資源不能回傳首頁 |
| `/qa/api/…` | 轉送到 `/api/…`，保留方法、查詢、Host、Origin、授權與串流。支援 WebSocket Upgrade，關閉串流緩衝。API 錯誤不可落入 SPA |
| 回應標頭 | 將管理 Cookie 的 Path 從 `/api` 改為 `/qa/api`，登出清除時也要改。將上游指回本站的 `/api/…` Location 補回前綴，避免重複加上。不要記錄含短效授權的報表網址 |
| `/qa/mcp`（選用） | 精確轉送到 `/mcp`，保留 Authorization 與 Origin。客戶端使用完整公開 URL |

用新瀏覽器工作階段驗登入、重載、送件回 202、Location 查回及登出失效。另備有報告的 Run 與有效瀏覽器租約，分別查報表重新導向及即時連線。缺少測資時分項列為未驗。Gateway 有自己的前綴，不能套用 Whippet 的 API 改寫。

## 切換與復原

先停止舊入口收件與排程，核對未結案任務和費用，備份資料庫、應用資料、設定及原映像版本。切換後確認只有一組服務接單，先查原工作再送合成新件。

這版 Server 需要資料庫 V4。先停止舊 Server 並備份，再以同版的 `services/server/db/migration/` 執行 Flyway migrate 與 validate，最後啟動新 Server。Compose 部署由 `migrate` 服務完成這一步。Server 只接受與自身內嵌檔案相符的版本，舊版 Server 無法使用已升級的資料庫。退版時還原升級前的備份，再啟動舊版 Server。

若需復原，先隔離新流量並對帳已接受的工作，再恢復相符的服務、資料和路由，避免新舊排程同時執行。

## 演練

`IMAGE_TAG="$TAG" sh scripts/test/deploy/drill.sh`：空庫 migrate/validate、錯庫與錯 checksum／舊版本拒啟、停派→快照→新庫還原→不雙開。只動隔離容器 `whippet-aa-testdb` 內自建的隨機庫。
