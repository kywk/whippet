# Whippet

Self-hosted Playwright 測試平台，讓 QA 透過對話建立、驗證與發佈測試，並由遠端 Worker 執行。

最近完成事項、下一個可執行任務、環境需求與驗收證據見 [實作計畫](docs/tracking/implementation.md#整合驗收與部署證據)。

公司共用的 Agent Gateway「Corgi」可獨立部署，Whippet 可依 Workspace 切換受管撰稿與 MCP 接單。部署設定見 [Server 串接說明](services/server/README.md#agent-gateway-撰稿)，跨產品驗收見 [Gateway 整合指南](docs/guides/agent-gateway-integration.md)。

## 本機啟動

需求：Docker Engine／Docker Desktop／OrbStack、Docker Compose v2 以上及 `openssl`。從 repo 根目錄執行：

```sh
# 產生隨機部署 token、DB 密碼、持久工作目錄；既有 .env 不覆寫。
sh deploy/init-local.sh

# 首次建置服務映像；程式更新後也需重建，不能只依映像名稱判斷版本。
docker compose --env-file deploy/.env -f deploy/compose.server.yml build server web
docker compose --env-file deploy/.env -f deploy/compose.runner.yml build manager

# 首次或 Worker 程式更新後建置；Worker 不作為常駐服務啟動。
docker compose --env-file deploy/.env -f deploy/compose.runner.yml build worker

# 先啟動 DB／Server／Web，再啟動同一 Docker daemon 上的 Manager。
docker compose --env-file deploy/.env -f deploy/compose.server.yml up -d --no-build --wait
docker compose --env-file deploy/.env -f deploy/compose.runner.yml -f deploy/compose.runner.local.yml up -d --no-build manager
```

首次建置需要取得 Docker 基底映像與鎖定依賴。

開啟 **http://localhost:18080**，以預選的 **QA User** 登入，選擇「固定頁面：成功範例」並執行。要管理角色、Workspace 或 MCP Token，請在登入前切換身分。Server readiness 為 **http://localhost:18081/readyz**。Web／Server 綁定 `127.0.0.1`，PostgreSQL 留在 Compose 網路。[角色與權限](contracts/mvp-v13.md)

「固定頁面：斷言失敗範例」會刻意產生 `failed`，用於確認失敗狀態與報告；兩份腳本都使用本地 `page.setContent`，不依賴外網。完整檢查、持久化、停止與獨立 runner 設定見 [本機 M1 操作指南](docs/guides/local-m1.md)。

`deploy/.env` 與 `deploy/.local/` 留在本機，請保留部署 token、穩定的 Manager ID 與 journal；重新啟動不需要重新初始化。

## lab-masa 部署

lab-masa 是內部測試環境。部署套件位於部署工作站的 `deploy/.local/lab-masa/`。該套件的 Compose 固定將 `WHIPPET_ADMIN_TOKEN` 設為空值，即使既有 `.env` 或 shell 中仍有同名設定。登入時直接選擇開發身分，建立 Workspace 請選 **Admin**。此入口允許連線者自行選擇開發身分，限受信任的測試網路使用。[lab-masa Whippet](https://lab-masa.nanshan.com.tw/whippet/)

lab-masa 無法連外。Whippet 的 Web 與 Server、Corgi 的 API 與管理台部署在 lab，兩個服務分別使用共用 PostgreSQL 的 `app_whippet` 與 `app_corgi`。現有 Whippet Manager、AI Worker 與外部模型金鑰位於可連外的部署工作站。[Corgi 管理台](https://lab-masa.nanshan.com.tw/corgi/) · [Corgi 離線部署指南](../corgi/deploy/lab-masa/README.md)

以下指令都在該工作站的 repo 根目錄執行，Runner 使用該機的 Docker 與 `deploy/.env.ai`。

```sh
bash deploy/.local/lab-masa/deploy.sh deploy
bash deploy/.local/lab-masa/start-runner.sh start
bash deploy/.local/lab-masa/smoke.sh
```

已有符合目前 Git HEAD 的本機部署映像時，可用 `deploy.sh publish` 套用設定。Runner 啟動時會取得部署憑證，`smoke.sh` 用它驗證 HTTPS，並檢查 Admin 和 QA 免 key 登入、Workspace 清單與 Playwright 執行。MCP 與 Agent Token 管理停用。Workspace 訪談由 Server 在派工前透過已連線的本機 Manager 判定意圖，取得允許結果後才建立撰稿任務。

## 加入外部 AI Worker

使用 Node.js 22.20 以上，在要使用 Agent 的專案目錄執行下列命令。若 CLI 顯示客戶端清單，選擇要使用的 Agent。指令會從 GitHub 安裝 `whippet-worker`，執行環境需有讀取 `kywk/whippet` 的權限。

```sh
npx skills add kywk/whippet --skill whippet-worker
```

可用 `--agent` 指定客戶端，例如 `--agent cursor`。使用 `--agent '*'` 可安裝到所有 `skills` CLI 支援的客戶端。預設只在目前專案安裝，需跨專案使用時可加上 `--global`。 [skills CLI 指令與支援的 Agent](https://github.com/vercel-labs/skills/blob/main/docs/commands.md#skills-add)

若已有本機原始碼，可將 `kywk/whippet` 換成該目錄的路徑，例如 `npx skills add /path/to/whippet --skill whippet-worker`。安裝後執行 `npx skills list` 確認目前專案的安裝結果，再重新開啟 Agent 工作階段。

由管理員提供完整 MCP URL 與目標 Workspace 的 Agent Token，依 [MCP 接入設定](skills/whippet-worker/references/setup.md) 設定客戶端。Workspace 的「AI 撰寫引擎」設為「外部 Agent」後，可請已安裝 Skill 的 Agent 接一筆新任務。Whippet 負責候選驗證與發佈權限。

## 管理 AI 主管與團隊

Super Admin 可在「全站管理 → AI Manager」設定多位主管與模型、登錄執行節點、指派 Worker，並管理接單與取消。主管用專用 MCP 憑證及 `whippet-manager` Skill 上線與派工。[團隊設定、升級與驗收指南](docs/guides/agent-team.md)

## 設定與證據

新版 Workspace 設定以對話提出網站範圍、背景與登入角色，經使用者確認後套用；登入帳密由專用欄位保存，模型不取得值，模型金鑰仍由部署環境注入。設定變更會建立新的草稿 revision 並要求重新驗證，已發佈版本與已排入任務保留原快照。非空預設 URL 作為 Playwright baseURL；author 僅取得固定資料，不因設定自動導覽。

失敗證據的新版介面提供 ZIP trace／Markdown 下載，入口在平台的執行結果與歷史中。trace 下載後使用已安裝的 Playwright `show-trace <檔案>` 開啟；不提供內嵌 Trace Viewer，影片仍未支援。HTML 報告、PNG 與原本的 sandbox 隔離保留。硬殺前尚未寫出的證據不保證取得。

## 專案文件

- [MVP 範圍](docs/requirements/mvp.md)
- [架構](docs/architecture/design.md)
- [Agent 分工](docs/tracking/delegation.md)
- [M1 共用契約](contracts/mvp-v1.md)
- [M2 草稿、驗證與發佈](docs/guides/m2-drafts.md)
- [OpenCode Go Muse AI Worker 設定](docs/guides/opencode-go.md)
- [M3 AI 對話編輯與 Runner 設定](docs/guides/m3-authoring.md)
- [即時監看與備援](docs/guides/live-view.md)
- [Workspace 設定契約](contracts/mvp-v5.md)
- [失敗證據附件契約](contracts/mvp-v6.md)
- [對話工作區與多 Workspace 需求](docs/requirements/ai-workspace.md)
- [編輯週期與摘要契約](contracts/mvp-v7.md)
- [Workspace、登入與敏感監看契約](contracts/mvp-v8.md)
- [有界歷史檢索契約](contracts/mvp-v9.md)
- [CodeGraph 索引與 main commit hook](scripts/codegraph/README.md)

Server／Manager 使用 Go，Worker 使用 Node.js／TypeScript 與 Playwright，前端使用 React SPA，資料庫為 PostgreSQL。
模型 key 與 Manager token 請放在部署環境，不提交到原始碼。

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
