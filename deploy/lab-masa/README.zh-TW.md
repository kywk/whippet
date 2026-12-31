# Lab Masa 離線部署（Whippet 53f3d01 · Corgi v2）

[English](README.md) | 繁體中文

追蹤本目錄工具、Compose、範本、隔離測試及四個元件原有的 Dockerfile。工作站用 Python 3.11+、Git、Docker、Compose 2.30+。建置端須可取得基底映像及依賴，預載目標平台 flyway/flyway:13.15.0。Lab 預備專屬 PostgreSQL 16、既有外部網路、HTTPS 反向代理及可存放還原庫的記憶體。工作站須保持連線。

## 私有設定

在 deploy/.local/ 或主機受限目錄建立每套環境唯一的 0700 目錄。以 umask 077 複製 env.example 為 lab.env，只填各指令需要的欄位。不要將設定、Token、金鑰、dump、報告或含個資的原始紀錄放進 Git 或 QA 證據。

- HOST 取自 socket.gethostname()，ENGINE 取自 `docker info --format '{{.ID}}'`。CA 為絕對路徑，CA_SHA256 由獨立可信管道核對。ORIGIN 填 Whippet HTTPS origin，僅支援根路徑。ADMIN_TOKEN 對應 WHIPPET_ADMIN_TOKEN。
- POSTGRES 填容器名稱，DB_PROJECT 與 PG_MOUNT 對照 Compose 專案標籤及 /var/lib/postgresql/data 的 Source。服務標籤須為 postgres，容器本機須能以 OWNER 執行 psql、pg_dump。DB 以 whippet_ 開頭，PASSWORD 至少 12 碼英數、底線或連字號。REPORTS 指向 UID 65532 可寫入的專屬 artifacts 絕對目錄。既有代理導向 PROJECT-web-1 的 80 埠並保留 WebSocket。
- 同目錄 server.env 使用原始 KEY=value，提供 MANAGER_TOKEN、WHIPPET_ADMIN_TOKEN、WHIPPET_SECRET_MASTER_KEY。tls/server.crt 的 SAN 包含 PROJECT-server-1，tls/server.key 僅給 Server 讀取，CA 須涵蓋內外部信任鏈。key-recovery.md 記錄獨立保管的原金鑰版本與復原程序。備份包含私有設定，須使用加密受限儲存區。
- Super Admin 從「受管 Manager」查看系統健康狀態。部署工具逐版核對 Flyway checksum。私有 server.env 設定 `WHIPPET_HEALTH_WORKSPACE_ID` 和 `WHIPPET_HEALTH_MANAGER_ID`（不含 `manager:`）。健康狀態涵蓋 Server、DB、Flyway、儲存、保管庫、Manager、容量、Worker 與站點。超過 90 秒或缺少證據時顯示未知。
- CA 使用公開 PEM 憑證包，包含入口、Server、Gateway 及意圖分類服務所需的信任根，勿混入私鑰。Compose 將同一檔案唯讀掛入 Server 的 `/run/lab-ca.pem`（`SSL_CERT_FILE`）和 Web 的 `/ca.pem`。Runner 以 `SERVER_CA_FILE` 和 `WHIPPET_AUTHOR_INTENT_CA_FILE` 讀取。確保容器使用者可讀。換發時重核 CA_SHA256，重建相關容器並重新診斷。

## 指令順序

以下在 deploy/lab-masa 執行，C 指向私有 lab.env，B 為新封裝目錄，H 為可信來源交付的 manifest.json SHA-256。Lab 只需 lab.tar、sql 和清單，工作站只需 runner.tar、sql 和清單。

```sh
scripts/build.sh --commit 53f3d01 --platform linux/arm64 --bundle "$B"
# 交付封裝並核對 H 後在 Lab 部署。既有環境先備份並移除下一行的 --empty。
scripts/deploy.sh --config "$C" --bundle "$B" --manifest-sha256 "$H" --empty
# 完成下方工作區設定並登錄 Manager 後，在工作站執行
scripts/provision.sh --config "$C"
scripts/provision.sh --config "$C" --apply
scripts/start-runner.sh --config "$C" --bundle "$B" --manifest-sha256 "$H"
scripts/doctor.sh --config "$C" --json
scripts/smoke.sh --config "$C" --workspace "$TEST_WS" --site "$FIXED_SITE" --operator "$OPERATOR" --confirm-write
```

build 預設固定 HEAD，可選 --commit 或 --worktree。快照只納入元件建置來源、內附 Corgi SDK 與工具註冊表，勿在來源樹存放私密資料。清單記錄 Docker image ID。僅含 V1 的舊版快照沿用 `sql` 單一 SHA-256。新版 `sql` 以檔名對應 SHA-256，包含 `V1__schema.sql`、`V2__interactive_mcp.sql`、`V3__interactive_execution.sql` 與 `V4__message_notices.sql`。Lab 與工作站都要帶完整 sql 目錄，缺檔、多檔或雜湊不符即停止。

- 新環境使用 `--empty`，要求空庫、空報告及新專案。Flyway 依序套用封裝內全部版本。
- 既有庫省略 `--empty`，先排空寫入，保留前一版封裝與私有設定。原始 V1、V2 與 V3 可直接用新版封裝執行 migrate，已達 V4 可重跑。部署前按安裝順序逐筆核對版號、SQL 類型、檔名、成功狀態與 checksum。未知、失敗、重複、跳版或 checksum 不符即停止，禁止 repair。部署自動備份並以無網路暫存容器還原驗讀。migrate 後須完整符合封裝才啟動 Server 與 Web。
- 可用 `scripts/backup.sh --config "$C"` 單獨備份。失敗時停止新寫入、保留產物並對帳。舊封裝不可直接套用到比封裝更新的庫。若須回退，先核對 verified.json，將升級前的 database.dump 用 pg_restore 還原至另一空庫並解開 reports.tar，恢復原設定與金鑰，以相符封裝驗收健康與舊報告後再授權切換。

## 工作區與 Corgi v2

1. 在 Whippet 建立工作區，將 UUID 填入 WORKSPACE。Lab 與工作站各使用自己的 C、HOST、ENGINE 和掛載路徑。先透過[Manager 正常入口](../../services/manager/README.zh-TW.md#建置與啟動)登錄專屬 Manager，再停止該實例。RESOURCE 為 `manager:<MANAGER_ID>`。若原指派為全部工作區，確認可縮限至此工作區才設 `DEDICATED_MANAGER=yes`。
2. 僅跑本地測試時留空 CORGI_SOURCE_ID 和 CORGI_PARENT。選用 Corgi 時依[操作手冊](../../docs/guides/corgi-operations-runbook.md)在站台建立來源，將來源 UUID 與相同的母案 ID 或代稱填入這兩欄。Workspace API Key 只交給 Whippet 站台來源。Lab 工具只連 Whippet。
3. 指派角色後等候 Whippet 自動建立 Subproject，在子案發布 `workspace-setup`、`qa-author` 並重新核對。provision 預設以 POST diagnose 做唯讀 REST Discovery 與 JWKS 診斷，再 GET corgi-link。未建立、來源不符、封存或缺少任一別名時停止。此 Lab 驗收要求兩者都可用。
4. `--apply` 先重新核對既有映射，再按 revision 指派 Manager。重跑會再次核對，已指派時略過寫入。站台權限、發布及金鑰輪替由管理員處理。
5. 依[工作區驗收](../../docs/guides/agent-gateway-integration.md#工作區驗收)另送合成提案與撰稿，核對標準 A2A 1.0 送查取消、receipt/v1 驗簽及竄改拒絕。provision、doctor 和下方 Run 報告均無法單獨證明回條有效。

## 工作站與維護

runner.env 只需 MANAGER_TOKEN。使用 Manager 意圖分類時另須同時提供  WHIPPET_AUTHOR_INTENT_BASE_URL、WHIPPET_AUTHOR_INTENT_API_KEY、WHIPPET_AUTHOR_INTENT_MODEL。JOURNAL 是 0700 持久工作目錄，SOCKET 指向本機 Docker socket，WORKER_DIGEST 比對清單。先確認專屬 Manager 已註冊、離線並完成指派。重啟沿用 JOURNAL。

doctor 只讀 GET /api/admin/health，退出碼 0 正常、1 警告、2 阻塞或未知。smoke 需另備工作站 0700 smoke-driver，以 SMOKE_SHA256 釘選。透過 stdin 接收 scripts/checks.py 的 JSON 請求，使用獨立測試身分走 E01 與 E10，stdout 回傳同 nonce、workspace、source、origin、contentMatch、reclaimed、expected、actual、published、status、reports。每份報告含 runId 與 readable，受管驗證另帶 taskId。正式 Run 使用本地佇列。工具回查 E01 的驗證與正式報告及 E10 的失敗驗證報告的案例、Run 種類及正式版本。轉送只允許固定晴日小舖路徑，驗證 TLS、移除 Cookie、不得接受動態目的地。正式發佈仍需人工授權。留存私有 smoke.jsonl。

reset 獨立使用 `scripts/reset.sh --config "$C" --environment "$PROJECT" --database "$DB" --confirm "ERASE-$DB"`。只刪指定庫，保留報告、備份及映像。先停服務並隔離寫入，DEDICATED=yes 且 PostgreSQL 標籤 whippet.dedicated 必須等於 DB。共用實例禁用。

## 隔離檢查

`python3 -B test_tools.py -v` 使用 API 替身。專用 Docker 上執行 `python3 -B isolated.py "$B"` 另需 OpenSSL、nginx:alpine 與 postgres:16.16-bookworm。使用隨機網路與暫存資料，依序演練空庫、Server CA 唯讀掛載、更新、管理 Token 輪替與回復、錯誤基線和錯庫拒絕。
