# Lab Masa 離線部署

追蹤本目錄工具、Compose、範本、隔離測試及四個元件原有的 Dockerfile。工作站用 Python 3.11+、Git、Docker、Compose 2.30+。建置端須可取得基底映像及依賴，預載目標平台 flyway/flyway:13.13.0。Lab 預備專屬 PostgreSQL 16、既有外部網路、HTTPS 反向代理及可存放還原庫的記憶體。工作站須保持連線。

## 私有設定

在 deploy/.local/ 或主機受限目錄建立每套環境唯一的 0700 目錄。以 umask 077 複製 env.example 為 lab.env，只填各指令需要的欄位。不要將設定、Token、金鑰、dump、報告或含個資的原始紀錄放進 Git 或 QA 證據。

- HOST 取自 socket.gethostname()，ENGINE 取自 `docker info --format '{{.ID}}'`。CA 為絕對路徑，CA_SHA256 由獨立可信管道核對。ORIGIN、CORGI 只接受 HTTPS origin。ADMIN_TOKEN 使用 Whippet 管理憑證，CORGI_TOKEN 使用授權管理者 Bearer。
- POSTGRES 填容器名稱，DB_PROJECT 與 PG_MOUNT 對照 Compose 專案標籤及 /var/lib/postgresql/data 的 Source。服務標籤須為 postgres，容器本機須能以 OWNER 執行 psql、pg_dump。DB 以 whippet_ 開頭，PASSWORD 至少 12 碼英數、底線或連字號。REPORTS 指向 UID 65532 可寫入的專屬 artifacts 絕對目錄。既有代理導向 PROJECT-web-1 的 80 埠並保留 WebSocket。
- 同目錄 server.env 使用原始 KEY=value，提供 MANAGER_TOKEN、WHIPPET_ADMIN_TOKEN、WHIPPET_SECRET_MASTER_KEY（Corgi 為選用，以管理 API 設定母案，不再有 WHIPPET_AGENT_GATEWAY_* 環境變數；provision 僅適用混合部署）。tls/server.crt 的 SAN 包含 PROJECT-server-1，tls/server.key 僅給 Server 讀取，CA 須涵蓋內外部信任鏈。key-recovery.md 記錄獨立保管的原金鑰版本與復原程序。備份包含私有設定，須使用加密受限儲存區。
- Super Admin 從「受管 Manager」查看系統健康狀態。Server 以內嵌 V1 計算 checksum。私有 server.env 設定 `WHIPPET_HEALTH_WORKSPACE_ID`、`WHIPPET_HEALTH_PROVIDER_TOKEN`（僅需 provider.read）和 `WHIPPET_HEALTH_PROVIDER_ID`，Manager 沿用 Gateway 的設定。缺少檢查證據或超過 90 秒顯示未知。站點連線只採計同 Workspace、同 Manager、目前授權版本確實觀測到目標的巡檢紀錄。

## 指令順序

以下在 deploy/lab-masa 執行，C 指向私有 lab.env，B 為新封裝目錄，H 為可信來源交付的 manifest.json SHA-256。Lab 只需 lab.tar、sql 和清單，工作站只需 runner.tar、sql 和清單。

```sh
scripts/build.sh --platform linux/arm64 --bundle "$B"
scripts/backup.sh --config "$C"
scripts/deploy.sh --config "$C" --bundle "$B" --manifest-sha256 "$H" --empty
scripts/provision.sh --config "$C"
scripts/provision.sh --config "$C" --apply
scripts/start-runner.sh --config "$C" --bundle "$B" --manifest-sha256 "$H"
scripts/doctor.sh --config "$C" --json
scripts/smoke.sh --config "$C" --workspace "$TEST_WS" --site "$FIXED_SITE" --operator "$OPERATOR" --confirm-write
```

build 預設固定 HEAD，可選 --commit 或 --worktree。快照只納入元件建置來源與工具註冊表，勿在來源樹存放私密資料。清單記錄 Docker image ID。新環境 --empty 無歷史，要求空庫、空報告及新專案。一般更新省略 --empty，先排空寫入，保留前一版封裝與私有設定。部署自動備份並以無網路暫存容器還原驗讀。V1 不符時維持舊環境，禁止 repair。先驗收隔離新庫，再授權切換。失敗先停止新寫入、保留產物並對帳，恢復原設定與金鑰，用原封裝對原庫重新部署，核對健康與舊報告。需要資料復原時先將 database.dump 用 pg_restore 還原至另一空庫並解開 reports.tar，核對 verified.json 後才切換。

provision 須有專屬 Workspace、Project、節點與 Manager。host-approvals.json 取自 Corgi 現行 agent_resource_policy_host_approvals 陣列，精確核對 node_id、workspace_id、project_id、gateway 和 layered_load。desired.json 範例如下，請依環境填入實際 limits、policy、已覆核的 publication revision。缺主機核准或發布時在 Corgi 由授權人完成後續跑。issued-node.json 和 issued-key.json 一次寫入，若中斷先對帳，勿直接刪除重發。新節點 Token 須由維運注入 server.env。已綁定的 Key 輪替另走管理台。

```json
{
  "workspace":{"name":"QA"},
  "pool":{"capacity":1},
  "project":{"name":"Demo","limits":{},"policy":{}},
  "node":{"name":"QA","capacity":1},
  "author":{"allow_project_customization":false},
  "browser":{"allow_project_customization":false},
  "publication":{"revision":1},
  "projectKey":{"name":"demo","environment":"non_prod","owner_actor_id":"qa","owning_team":"QA"}
}
```

runner.env 僅放 MANAGER_TOKEN 及 WHIPPET_AUTHOR_INTENT_BASE_URL、WHIPPET_AUTHOR_INTENT_API_KEY、WHIPPET_AUTHOR_INTENT_MODEL。JOURNAL 是 0700 持久工作目錄，SOCKET 指向本機 Docker socket，WORKER_DIGEST 比對清單。先確認專屬 Manager 已註冊、離線並完成指派。重啟沿用 JOURNAL。

doctor 只讀 GET /api/admin/health，退出碼 0 正常、1 警告、2 阻塞或未知。smoke 需另備工作站 0700 smoke-driver，以 SMOKE_SHA256 釘選。透過 stdin 接收 scripts/checks.py 的 JSON 請求，使用獨立測試身分走 E01 與 E10，stdout 回傳同 nonce、workspace、source、origin、contentMatch、reclaimed、expected、actual、published、status、reports。每份報告含 runId 與 readable，受管驗證另帶 taskId。正式 Run 使用本地佇列。工具回查兩份報告的案例、Run 種類及正式版本。轉送只允許固定晴日小舖路徑，驗證 TLS、移除 Cookie、不得接受動態目的地。正式發佈仍需人工授權。留存私有 smoke.jsonl。

reset 獨立使用 `scripts/reset.sh --config "$C" --environment "$PROJECT" --database "$DB" --confirm "ERASE-$DB"`。只刪指定庫，保留報告、備份及映像。先停服務並隔離寫入，DEDICATED=yes 且 PostgreSQL 標籤 whippet.dedicated 必須等於 DB。共用實例禁用。

## 隔離檢查

`python3 -B test_tools.py -v` 使用 API 替身。專用 Docker 上執行 `python3 -B isolated.py "$B"` 另需 OpenSSL、nginx:alpine 與 postgres:16.11-bookworm。使用隨機網路與暫存資料，依序演練空庫、更新、管理 Token 輪替與回復、錯誤基線和錯庫拒絕。
