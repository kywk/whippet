# AI 主管與 Worker 團隊

## 設定主管

1. 以 Super Admin 開啟「全站管理 → AI Manager → AI 主管名冊」，建立主管並配置服務的 Workspace。同一 Workspace 可以配置多位主管。
2. 從主管卡片的 Workspace 區塊核發憑證，將 MCP URL 與只顯示一次的 Token 交給該主管。每次 MCP 連線使用一個 Workspace 的專用主管憑證。
3. 請主管安裝 `whippet-manager` Skill 並報到。名冊會顯示各 Workspace 的連線、配置缺項、最近活動與驗證結果。[安裝與連線方式](../../skills/whippet-manager/references/setup.md)

| 模型來源 | 配置與驗證 |
| --- | --- |
| 平台代管 | 在主管卡片選擇與部署 profile 相符的引擎、供應商與模型，再為此主管設定模型金鑰。探測節點可以交由平台選擇。主管報到後，從該 Workspace 按「驗證模型」。 |
| 主管自帶 | 在主管卡片登記實際使用的引擎、供應商與模型。主管用自己的模型完成 MCP 提供的挑戰並回報結果。名冊顯示此 Workspace 的就緒狀態。 |

模型、金鑰或登錄世代異動後，依當前配置重新驗證。報到後依 Server 回傳的間隔更新心跳。若使用私有 CA，可在啟動 Codex 的環境將 `CODEX_CA_CERTIFICATE` 指向 CA 憑證。代理前綴由後台核發的 MCP URL 提供。

## 配置節點與派工

1. 在「AI Manager → 團隊資源」登錄執行節點，配置可服務的 Workspace。以核發的節點 ID 作為 `MANAGER_ID`、專用 Bearer 作為 `MANAGER_TOKEN`，並設定 `WHIPPET_TEAM_NODE=true`。以 Server 的 HTTPS 基底網址設定 `SERVER_URL`，Manager 會以 WSS 回報盤點與實體容量。[Manager 設定](../../services/manager/README.md)
2. 同頁可登錄外部 Worker、核發該 Worker 的憑證並指派給一位主管。外部 Worker 報到並送出首筆心跳後，依平台送出的指派領取工作。Vercel／Pi 參考 Worker 可使用 `--team-worker` 並建立新的 state 檔。[接單端使用方式](../../runtimes/agent-bridge/README.md)
3. 依主管的管理與啟動能力配置配額。主管可啟動受管 Worker，並從已指派的成員中派發符合能力與就緒條件的 Run。每位受管 Worker 從預留到回收確認皆占一席，與舊 Run、瀏覽器租約及探測共用節點的實體容量。
4. 在「Workspace 團隊路由」選擇交由團隊派工的工作類型。設定套用於之後入列的工作。外部撰稿同時需選擇 Workspace 的外部 Agent 模式。主管用 Skill 查詢待派工作，指定 Worker 與目前指派版本。

## 改派、停用與取消

- Super Admin 從「團隊資源 → Worker 名冊」選擇「改派 Worker」。先確認 Workspace、目標主管與目前指派版本。正在執行的 attempt 仍可依原授權完成，執行歷史保存當時的派工主管。
- 若要讓在途工作跑完，選擇「停用接單」。準備恢復後，請先確認 Worker 已連線、就緒及憑證有效。主管工具回覆指派版本衝突時，重新讀取名冊後再確認操作。
- 在「團隊資源」選定 Workspace 後，從該 Worker 的團隊任務核對 Run 與 attempt，選擇「取消指定任務」。執行端離線時顯示「已要求取消，等待確認」。Worker 重連後先依回覆對帳，再領取下一筆工作。
- 受管 Worker 的工作結束後可選擇「停止受管程序」。節點確認回收後會釋放實體名額。
- Super Admin 可用團隊稽核 API 依 Workspace 查詢改派、撤權、取消及回收。使用 Run、attempt 或請求識別核對操作與結果。[v16 稽核欄位](../../contracts/mvp-v16.md#去重錯誤與稽核)

## 從單一 Manager 升級

舊 Manager ID、部署 Bearer、Worker 映像與 journal 可沿原設定重連，當時的 Run、報告與瀏覽器租約維持原識別。若升級時重啟 Server，在途舊 MCP 接單沿 v11 結為中斷，原 Token 仍可領取及提交下一筆工作。新增團隊節點時為其單獨核發憑證。主管及外部 Worker 使用各自的 v16 憑證。[v16 遷移對照](../../contracts/mvp-v16.md#相容與遷移)

## 驗收重現

本機需要 Git、Docker、Go、Node、Python 3.10 以上、OpenSSL、Python Playwright、Chromium 及已登入的 Codex CLI。使用已有的 `postgres:16` 映像。每次執行各自建立 PostgreSQL、TLS Server、WSS Manager 和正式 Web，並依該次資源名稱清理。先啟用已安裝 Python Playwright 的 Python 環境，再於 repo 根目錄執行。

```sh
TEAM_LAB=$(mktemp -d /tmp/whippet-team4.XXXXXX)
python3 scripts/test/wla4-build.py build --commit HEAD --out "$TEAM_LAB/build"
python3 scripts/test/wla4-build.py build --commit b3cf23e --out "$TEAM_LAB/legacy"

python3 scripts/test/wla4-build.py run --build-dir "$TEAM_LAB/build" \
  --out "$TEAM_LAB/team" -- --team final
python3 scripts/test/wla4-build.py run --build-dir "$TEAM_LAB/build" \
  --out "$TEAM_LAB/wla" -- --wla final
python3 -B scripts/test/team4_upgrade.py --baseline-build "$TEAM_LAB/legacy" \
  --build-dir "$TEAM_LAB/build" --out "$TEAM_LAB/upgrade"
```

可用 `--browser-executable` 指定既有的 Chromium 執行檔。`--team w1`、`w2`、`w3` 可定向重跑前幾波。代管模型與內建、Vercel、Pi 的回歸使用合成供應商。主管自帶模型的探測透過 Codex CLI 呼叫 `gpt-6.2-sol`，只傳送合成挑戰並核對原樣輸出。[既有 WLA 回歸方式](../../scripts/test/wla4-acceptance.md)

`build.json` 保存來源 commit、元件摘要與 Worker 映像 ID。團隊驗收寫入 `team/wla/team4-final-result.json`，既有入口回歸寫入 `wla/wla/wla4-acceptance.json`，實際升級寫入 `upgrade/team4-upgrade.json`。`keys-scan.json` 記錄落地輸出與附件中合成機密的掃描結果。團隊輸出的 `issued-access-scan.json` 另核對該次核發的測試憑證。[實作計畫與實測結果](../tracking/implementation.md#ai-主管與-worker-團隊管理)
