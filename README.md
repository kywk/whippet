# Whippet

Self-hosted Playwright 測試平台，讓 QA 透過對話建立、驗證與發佈測試，並由遠端 Worker 執行。

最近完成事項、下一個可執行任務、環境需求與驗收證據見 [實作計畫](docs/tracking/implementation.md)。

Whippet 可獨立執行 Playwright 測試。若工作區要透過 Corgi 設定測試範圍或撰稿，請依序完成[部署與子路徑設定](deploy/README.md)、[母案診斷與工作區子案設定](docs/guides/corgi-operations-runbook.md)、[工作區驗收](docs/guides/agent-gateway-integration.md)。Server 使用[Corgi Go SDK v0.1.0](https://github.com/kywk/corgi/tree/sdks/go/v0.1.0/sdks/go)。

[Lab Masa 離線部署](deploy/lab-masa/README.md)涵蓋 Lab CA 與封裝驗證。Corgi v2 透過 REST Discovery 探索角色，首次指派時自動建立工作區子案。Server 使用標準 A2A 1.0 派工，驗證 receipt/v1 後才處理候選內容。詳見[消費端架構](docs/architecture/corgi-consumer-sdk.md)。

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

開啟 **http://localhost:18080**，以預選的 **QA User** 登入，選擇「固定頁面：成功範例」並執行。要管理角色、Workspace 或 MCP Token，請在登入前切換身分。Server readiness 為 **http://localhost:18081/readyz**。Web／Server 綁定 `127.0.0.1`，PostgreSQL 留在 Compose 網路。[角色與權限](contracts/whippet-v1.md)

「固定頁面：斷言失敗範例」會刻意產生 `failed`，用於確認失敗狀態與報告。兩份腳本都透過 `page.setContent` 使用本機 HTML。固定開發身分來自 local 種子資料，預設選擇身分即可登入。若設定 `WHIPPET_ADMIN_TOKEN`，登入時需輸入該管理 key。撰稿需指派可用的 Agent 來源。已發佈的 Playwright 測試可直接執行。

停止時保留資料庫、報告與 runner journal。再次啟動可重跑上方兩條 `up` 指令。

```sh
docker compose --env-file deploy/.env -f deploy/compose.runner.yml -f deploy/compose.runner.local.yml stop manager
docker compose --env-file deploy/.env -f deploy/compose.server.yml \
  -f deploy/compose.server.local.yml --profile local stop
```

`deploy/.env` 與 `deploy/.local/` 留在本機。保留原本的資料庫密碼、部署 token、保管庫金鑰、Manager ID 與 journal。需要隔離另一套部署時，可在首次初始化指定 `WHIPPET_PROJECT_NAME`、`WHIPPET_RUNNER_PROJECT_NAME` 與 `WHIPPET_IMAGE_TAG`。兩個專案透過 `<WHIPPET_PROJECT_NAME>-control` 連線。共用同一主機時，每套部署也須使用各自的連接埠。

## 正式 Compose 部署

下列指令適用於根路徑、獨立 Web 的基本部署。對外開放、使用子路徑或設定 Corgi 前，先依[部署指南](deploy/README.md)準備 TLS、機密及建置參數。

```sh
docker compose --env-file deploy/.env -f deploy/compose.server.yml up -d --no-build --wait
```

Flyway 在空資料庫建立 V1，正式環境的 Workspace、測試與開發身分起始為空。切換 profile 不會清除既有資料。要清除本機範例環境的資料庫並重新載入種子，請先停止 Manager，再執行 `sh scripts/db/reset-local.sh`。此指令會清空目前 `deploy/.env` 指向的資料庫。

Manager 若與 Server 共用 Docker daemon，沿用上方本機 runner 啟動指令。部署在其他主機時，設定該主機的 `SERVER_URL`、相同的 `MANAGER_TOKEN` 與可寫入的 `WORK_DIR`，只使用 `compose.runner.yml`。使用私有 CA 時加上 `compose.runner.ca.yml`。 [Manager 部署](services/manager/README.md#建置與啟動) · [Compose HTTPS 設定](services/server/README.md#compose-https)

若由同一個 Server 程序提供 Web，可將前端建置輸出放進應用映像，並以 `WHIPPET_WEB_ROOT` 指定靜態檔案目錄。`WHIPPET_WEB_PORT` 預設為 80；API 仍使用既有的 `PORT` 與 TLS 設定。啟用 Web 後，內建健康檢查會一併檢查首頁與 API readiness。

## 加入外部 AI Worker

使用 Node.js 22.20 以上，在要使用 Agent 的專案目錄執行下列命令。若 CLI 顯示客戶端清單，選擇要使用的 Agent。指令會從 GitHub 安裝 `whippet-worker`，執行環境需有讀取 `kywk/whippet` 的權限。

```sh
npx skills add kywk/whippet --skill whippet-worker
```

可用 `--agent` 指定客戶端，例如 `--agent cursor`。使用 `--agent '*'` 可安裝到所有 `skills` CLI 支援的客戶端。預設只在目前專案安裝，需跨專案使用時可加上 `--global`。 [skills CLI 指令與支援的 Agent](https://github.com/vercel-labs/skills/blob/main/docs/commands.md#skills-add)

若已有本機原始碼，可將 `kywk/whippet` 換成該目錄的路徑，例如 `npx skills add /path/to/whippet --skill whippet-worker`。安裝後執行 `npx skills list` 確認目前專案的安裝結果，再重新開啟 Agent 工作階段。

由管理員提供完整 MCP URL 與目標 Workspace 的 Agent Token，依 [MCP 接入設定](skills/whippet-worker/references/setup.md) 設定客戶端。該 Workspace 開放 MCP 接單後，可請已安裝 Skill 的 Agent 接一筆新任務。Whippet 負責候選驗證與發佈權限。

## 設定與證據

新版 Workspace 設定以對話提出網站範圍、背景與登入角色，經使用者確認後套用；登入帳密由專用欄位保存，模型不取得值。設定變更會建立新的草稿 revision 並要求重新驗證，已發佈版本與已排入任務保留原快照。非空預設 URL 作為 Playwright baseURL；author 僅取得固定資料，不因設定自動導覽。

失敗證據的新版介面提供 ZIP trace／Markdown 下載，入口在平台的執行結果與歷史中。trace 下載後使用已安裝的 Playwright `show-trace <檔案>` 開啟；不提供內嵌 Trace Viewer，影片仍未支援。HTML 報告、PNG 與原本的 sandbox 隔離保留。硬殺前尚未寫出的證據不保證取得。

## 專案文件

- [MVP 範圍](docs/requirements/mvp.md)
- [架構](docs/architecture/design.md)
- [Agent 分工](docs/tracking/delegation.md)
- [M1 共用契約](contracts/whippet-v1.md)
- M2 草稿、驗證與發佈
- OpenCode Go Muse AI Worker 設定
- M3 AI 對話編輯與 Runner 設定
- [即時監看與備援](docs/guides/live-view.md)
- [Workspace 設定契約](contracts/whippet-v1.md)
- [失敗證據附件契約](contracts/whippet-v1.md)
- [對話工作區與多 Workspace 需求](docs/requirements/ai-workspace.md)
- [編輯週期與摘要契約](contracts/whippet-v1.md)
- [Workspace、登入與敏感監看契約](contracts/whippet-v1.md)
- [有界歷史檢索契約](contracts/whippet-v1.md)
- [CodeGraph 索引與 main commit hook](scripts/codegraph/README.md)

Server／Manager 使用 Go，Worker 使用 Node.js／TypeScript 與 Playwright，前端使用 React SPA，資料庫為 PostgreSQL。
Manager token 請放在部署環境，不提交到原始碼。

開源授權仍待定案；目前不宣稱已採用 Apache-2.0。

## 直接依賴與授權盤點

2026-11-11 依專案 manifest、已安裝套件 LICENSE 與 Go module cache 核對。此表是直接依賴盤點，未涵蓋全部傳遞依賴或容器組件，也不取代各套件原始 LICENSE／NOTICE。

| 模組 | 依賴與版本 | 授權 |
| --- | --- | --- |
| Web | react、react-dom 19.2.0 | MIT |
| Web 開發 | @types/node 22.18.6、@types/react／@types/react-dom 19.2.2 | MIT |
| Web 開發 | @vitejs/plugin-react 5.0.4、vite 7.1.9（core） | MIT |
| Web 開發 | typescript 5.9.3 | Apache-2.0 |
| Server | github.com/gorilla/websocket v1.5.3 | BSD-2-Clause |
| Server | github.com/lib/pq v1.10.9 | MIT |
| Manager | golang.org/x/net v0.56.0 | BSD-3-Clause |
| Worker | @playwright/test 1.64.1 | Apache-2.0 |
| Worker 開發 | @types/node 22.10.2 | MIT |
| Worker 開發 | typescript 5.7.3 | Apache-2.0 |

Dockerfile 宣告的 runtime 基底包括 Playwright v1.64.1-noble、distroless static-debian12、Alpine 3.23.2（另含 docker-cli／ca-certificates）、Nginx 1.28.0-alpine 與 PostgreSQL 16.11-bookworm。映像內 OS、瀏覽器、FFmpeg、Node.js／npm 與其他組件各有授權；本輪未完成逐項核實，不能以 Playwright 的 Apache-2.0 概括整張映像。發布映像前仍須補齊適用的第三方聲明。Whippet 本身的 LICENSE 仍待使用者選定。

本機 QA 映像的實物版本、授權檔位置／雜湊與待補缺口見 [映像組件盤點](docs/release/image-components.md)；可用 Python 內建庫的 [離線盤點腳本](scripts/release/inventory-images.py) 重現。盤點通過不等於完整第三方聲明已完成。
