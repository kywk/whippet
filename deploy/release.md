# 通用人工發布

[English](../docs/en/deploy/release.md) | 繁體中文

適用獨立 PostgreSQL、根路徑 Web、原生 TLS Server 與透過 HTTPS 連線的 Runner。沿用基本 Compose 與 TLS／CA 覆寫檔。使用 Python 3.9+、Docker CLI 與支援 `up --wait-timeout` 的 Compose v2 以上。若 PATH 有 `docker-compose`，會優先使用，請排除舊版。確認目前 Docker context 指向本機。共享資料庫、子路徑、受管撰稿及額外設定請另依[部署指南](README.zh-TW.md)設計。

## 備妥發行物與設定

從乾淨版控匯出建置，排除機密和工作資料。依[建置指令](README.zh-TW.md#本機啟動)只做 build 與 pull，指定同一個唯一版本標籤，保留提交、映像 ID、設定版本和 migration 校驗值。將 Server、Web、PostgreSQL、Flyway 映像放在服務主機，Manager、Worker 放在執行主機。兩端使用同版原始碼。此入口不建置、不拉取、不載入開發種子。

兩端各用一份版控外的 UTF-8 一般檔，權限 0600。每行一個 `KEY=value`，不加引號、不展開變數，只接受下表欄位，全部必填。可用行首 # 註解。勿直接使用開發用 .env。

| 位置 | 欄位與規則 |
| --- | --- |
| 兩端 | `WHIPPET_IMAGE_TAG` 同版且不可為 local 或 latest。共用 `MANAGER_TOKEN`。各自指定 `WHIPPET_SERVER_CA_PATH` 公開 CA 檔 |
| Server | `WHIPPET_PROJECT_NAME` 固定且獨立，影響資料卷識別。資料庫與使用者沿用 whippet。分別設定 `POSTGRES_PASSWORD`、`WHIPPET_ADMIN_TOKEN`、`WHIPPET_SECRET_MASTER_KEY` |
| Server | `WEB_PORT`、`SERVER_PORT` 各用不同的 1–65535 埠。`WHIPPET_PUBLIC_ORIGIN` 填公開 Web HTTPS origin。`WHIPPET_SERVER_TLS_DIR` 放 server.crt、server.key，讓容器 UID 65532 可讀，SAN 涵蓋 server 與實際上游名稱 |
| Runner | `WHIPPET_RUNNER_PROJECT_NAME` 與 Server 專案名分開。`SERVER_URL` 填可達 Server 的 HTTPS origin。`MANAGER_ID` 穩定且唯一，`MAX_WORKERS` 為 1–64。`WORK_DIR` 是預建、可寫、專用且持久的目錄，主機與 daemon 路徑一致。`DOCKER_SOCKET_PATH` 指向本機 Unix socket |

專案名用小寫英數開頭，可含底線及連字號。路徑用絕對路徑，限英數、斜線、點、底線及連字號。origin 使用 DNS 名稱與選用埠，不含路徑或尾斜線。兩個 token 與資料庫密碼各自用 `openssl rand -hex 32` 產生，主金鑰用 `openssl rand -base64 32`，直接寫入受保護的機密儲存。保留原金鑰，限制 Docker 管理權，容器環境含機密。

## 預檢與人工切換

從專案根目錄執行。以下 shell 變數分別指向該主機的設定檔。預檢只讀設定、檢查格式與路徑並執行 Compose config，不連 daemon，不驗證憑證鏈、映像內容、資料卷或網路。

```sh
python3 -B deploy/release.py server "$SERVER_SETTINGS"
python3 -B deploy/release.py runner "$RUNNER_SETTINGS"
```

1. 核對目標主機、專案名、既有卷、映像 ID 與憑證效期。兩埠只綁回環，另備對外 HTTPS 代理到 Web，並為 Runner 提供受限的 Server HTTPS/WSS 入口，保留 Upgrade。空庫先規劃經授權的身分與工作區初始化，未驗證登入前保持入口隔離。
2. 停收與停派，排空任務，停止舊 Manager 及寫入端。備份同一時間點的 PostgreSQL、server_data、Runner journal、設定、金鑰及舊映像，確認可還原。先確認 migration 相容，不可直接覆寫已套用的 V1。
3. 新裝先執行下方 Server 指令，待 Flyway 成功、Server 與 Web 健康再執行 Runner 指令。涉及技能同步的升級依[Manager 順序](../services/manager/README.zh-TW.md#建置與啟動)先更新執行節點，再切換 Server。維持單一接單端。

```sh
python3 -B deploy/release.py server "$SERVER_SETTINGS" --apply
python3 -B deploy/release.py runner "$RUNNER_SETTINGS" --apply
```

## 驗收與回復

- config 失敗查欄位與掛載，inspect 失敗查本機版本。up 失敗可能已有部分服務變動，停止切流。用 `docker ps -a --filter "label=com.docker.compose.project=$PROJECT"` 查看對應專案，確認 migrate 結束碼 0，在受控終端檢查失敗服務日誌，不外傳原文。
- 以 `docker exec "$SERVER_CONTAINER" /app/whippet-server healthcheck` 驗 DB readiness，`curl -fsS "$WEB_ORIGIN/" -o /dev/null` 驗公開入口。另驗登入、越權拒絕、Manager 心跳與容量、合成腳本成功及斷言失敗、報告與即時畫面。Manager 啟動只代表程序運行。確認舊任務沒有重送才放流。
- 異常先封鎖入口與派工，保留故障快照，停止新 Manager 和 Server，逐筆對帳。若 schema 與資料相容，用舊版程式、設定與已核對映像重跑預檢及人工切換。若不相容，先在隔離環境還原同批資料庫、附件、journal 和原金鑰，核對版本、解密與報告後再切回。不要清卷、強修 checksum 或同時開兩套排程。

## 本機 CI

在隔離副本指定可寫的 TMPDIR，執行 `python3 -B deploy/test_release.py -v`。使用合成資料實跑 Compose config，模擬 socket 判定、映像查詢及啟動，不會發布。完整回復另見[演練](README.zh-TW.md#演練)。

## 正式上線前的改善待辦

目前建議只做隔離驗收，暫緩對外開放。P0 任一項未通過就維持隔離。P1 在常態發布前補齊。P2 依部署模式選用，採用時須在切流前通過。

**驗證界線**　本次部署工具檢查只實跑兩端 Compose 設定解析、映像清單列舉與錯誤輸入拒絕。正常 socket 判定、映像查詢及啟動採模擬。未建置或拉取映像、啟動容器、驗證真實憑證與代理握手、執行 Flyway 或還原資料，也未跑完整 Go、Worker、Web 回歸、跨機或付費呼叫。以下條件均待目標環境驗收。

### P0　身分、隔離與回復

| 改善項目與風險 | 驗收條件 |
| --- | --- |
| [首次登入](../services/server/README.zh-TW.md)沿用開發身分或管理 token，正式空庫可能無人能登入，或無法追溯操作者。 | 記錄正式身分來源與首位管理員建立、撤權程序。在無開發種子的空庫完成登入，確認冒名、跨工作區存取及撤權後沿用舊工作階段都遭拒絕。 |
| [資料庫設定](compose.server.yml)共用初始化、遷移與應用帳密，應用遭入侵可能改寫結構。現行連線未啟用 TLS。 | 分離初始化、遷移、備份及應用角色。驗證應用可正常讀寫業務資料，但不能執行 DDL 或越權讀取。通用入口僅支援獨立內部資料庫，若另設跨機連線，須驗證加密並拒絕錯誤憑證。 |
| [Runner](compose.runner.yml)掛載 Docker socket 與可寫目錄，若權限傳給 Worker，可能影響主機與其他任務。 | 在專用主機核對 [Manager 與 Worker 邊界](../services/manager/README.zh-TW.md)。用兩筆合成任務驗證 Worker 無法存取 socket、部署憑證、主機機密或彼此檔案，非允許的網路出口遭拒，資源上限生效，取消後容器與暫存均回收。 |
| 資料庫、附件、金鑰與 journal 版本錯配，可能導致解密失敗、報告遺失或重複派工。 | 依[切換與復原](README.zh-TW.md#切換與復原)以同一時間點的備份和配對設定、原金鑰做隔離還原。確認機密可解密、舊報告與附件可讀、僅一個排程端接單、待對帳任務未重跑。事先訂出容許資料損失與復原時限，記錄實測值並比對。 |

### P1　發布與維運

- **發行物可追溯**　[發布工具](release.py)只確認本機有映像，同名標籤可能指向不同內容。核准清單須綁定提交、各映像摘要與 SQL 校驗值。逐項替換為不符版本，確認兩端在啟動前中止。
- **故障告警**　Web 與 API 健康時，執行節點仍可能停擺。為 Manager 心跳、佇列等待時間、附件剩餘容量、失敗率與備份時效設定告警門檻。逐項模擬異常與恢復，確認事故負責人收到通知並能依文件處置。
- **合併與交接**　只靠人工預檢容易漏掉回歸。將[本機 CI](#本機-ci)及隔離資料庫、瀏覽器回歸列為合併檢查，驗證失敗會阻擋合併，通過後仍由人工發布。由接手者依文件演練首次建置、金鑰輪替及失敗回復，確認既有資料可解密。

### P2　依使用情境補驗

- **遠端與高負載**　斷線或重啟可能造成任務遺失或重送。依 [Manager 設定](../services/manager/README.zh-TW.md#設定)在預定並行上限下中斷連線、重啟主機再對帳，確認每筆任務只有一份最終結果，執行數不超過上限。
- **代理與即時監看**　[子路徑部署](README.zh-TW.md#部署在子路徑)或代理重載可能中斷串流。長時間監看期間重載代理，驗證路由、WebRTC 重連與備援，確認敏感畫面暫停時不傳影像，越權下載報告遭拒。
- **受管能力**　來源指派錯誤或模型中斷可能導致越權與額外費用。啟用前依[共用 Harness](../docs/requirements/usecase-agent-platform.md#agent-harness)驗證 MCP 與外部 Agent 只可使用獲授權的來源，模擬中斷與預算耗盡，確認可追查失敗且不再發出超額請求。

產品端沿用[實作計畫](../docs/tracking/implementation.md)的 W2-06、W3-02 至 W3-05 與 AA-14／15，進度與證據統一記在該處。依 [主要流程](../SPEC.md#5-主要流程)走查時，確認草稿可恢復、修改後舊證據失效、同批模組全數提交或全數回退。部署預檢通過不能取代這些驗收。
