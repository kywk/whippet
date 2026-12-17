# Whippet 參考 MCP Worker

以 Vercel 或 pi 執行一筆普通 Test 的 test-author 接單任務。透過 Whippet MCP 領單、心跳、讀取打包 skill 資源、呼叫 claim 允許的工具及提交候選。

## 建置與執行

需要 Node 22.12 以上及 monorepo 內的 Worker 依賴。兩種 adapter 共用 Worker lockfile、registry、skills 與 Harness。

```sh
npm ci --prefix runtimes/worker
npm run build --prefix runtimes/agent-bridge
node runtimes/agent-bridge/dist/cli.js --help
```

從受控環境提供模型設定及 provider key。此客戶端預設使用 Vercel。指定 `--engine pi` 可改用 Pi Agent Core。模型、推理強度、provider 和 HTTPS 端點由操作者設定。

選用管理者核准的MCP Server與既有Workspace Agent Token。工作區須已將預期的新任務交給external；本程式不切Workspace模式、不建立Run，也不承接其他Token的任務。先使用隔離測試環境驗證，不將執行此命令視為部署固定基準。

```sh
npm start --prefix runtimes/agent-bridge -- \
  --engine pi \
  --mcp-url https://whippet.example/mcp \
  --token-file /absolute/private/secrets/agent \
  --state-file /absolute/private/client-state/task-001.json
```

`--mcp-url` 使用完整 MCP 端點，可包含反向代理前綴，例如 `/whippet/mcp`。HTTP只接受literal loopback（127.0.0.1／::1）；其他連線須HTTPS，拒絕URL帳密、query、fragment與redirect。Token及journal需本人擁有的regular檔案、0600、單一硬連結，所在目錄0700；拒絕檔案或直接父目錄本身的symlink。新的state檔案由程式建立，父目錄須先備妥。不要重建基準Token、Vault或服務來滿足這項要求。

單次模式最多領一筆，`idle` 也會保存為這次操作的結果。下一筆工作使用新的 state 檔案。stdout只印固定狀態、結果識別與錯誤分類，從不列印任務、草稿、模型回應或憑證。`submitted` 表示平台接受候選。正式驗證與發佈仍須沿平台流程確認。

## 用量、租約與重送

registry12.0任務可提供`read_author_snapshot`。超容量門檻時，初始原稿可顯示為凍結引用；用固定SHA與offset讀8KiB頁面，沿nextOffsetBytes讀取。null明確取全文，全文仍受context保護；這是原baseRevision資料，不是提交候選或驗證證據。讀取使用原工具預算，hash不符或工具結果不明就停止。需與Server／Worker打包的registry及skill pins一致，舊Run不自動換pin。

- 只提供claim實際允許、且與本地打包registry／skill pins一致的工具。主skill及external MCP reference另從MCP讀取並比對SHA；有漂移就停止，不下載新版替代。工作資料、頁面與工具回覆皆為DATA。
- 沿claim的模型／工具／輸出上限與硬期限，30秒心跳，不延長硬期限。MCP送出起點至少間隔1秒，配合Server每秒補1次／burst10的既有限流；429明確回報`rate_limited`，不自動重送。
- MCP Agent Token、目前與未選中provider key均由整份request／response／候選守衛阻擋。SDK無自動model retry、模型／provider fallback或內建工具；不在本機執行生成的spec。
- 每個task tool用新UUID callId，綁固定runId／attemptId／leaseId。`busy`、`unknown_result`、租約失效或結果不明會停止，不換callId重做副作用；本MVP不自動恢復中斷的模型或工具工作。
- submit前先將完整ID與output原子保存並fsync至私有journal。submit回應遺失或回busy時，操作者再次執行**相同命令／state**，只用同一submitId及同一output重送，不重領、不重跑模型或工具。若伺服器拒絕過期／撤銷的請求則停止，不自建新任務。
- 已完成的journal只回保存結果；它不是目前Server狀態或正式驗證證據。state=`claimed`表示工作可能已開始，重啟會回`interrupted_task`，請在UI檢視／取消或等Server租約收斂，不手改phase來重跑。
- 同一journal有exclusive lock。非正常程序退出可能留下`.lock`；確認記錄的PID已停止且沒有其他操作者後，才由操作者移除該鎖。程式不自動刪除不明鎖、不殺其他程序。SIGINT／SIGTERM停止客戶端與心跳；Server仍依UI取消／租約期限負責任務及瀏覽器回收。

## 驗證與限制

```sh
npm test --prefix runtimes/agent-bridge
# 先準備全新隔離TEST_DATABASE_URL；services/server內執行
GOTOOLCHAIN=go1.23.12 go test -tags=integration,m12reference ./internal/server/assembly \
  -run '^TestFrozenSnapshotMCPAndSubmitRecovery$' -count=1 -v
```

定向測試以合成模型回應驗證真MCP接單、凍結原稿8KiB頁面、候選套用及回應遺失後的冪等恢復，沒有付費provider呼叫。這不是Docker／LiveView／登入／正式驗證或真模型驗收。本MVP僅支援普通test-author及Whippet目前stateless JSON Streamable HTTP；Module、Planner、Workspace與摘要skill會明確停止，沒有通用SSE／多Server routing或自動重領。M12.Z再做授權範圍內的完整驗收。

## 常駐 Bridge（AA-06）

以主動 HTTPS 連 `B=/api/agent/v1`（Wire 樣本：`contracts/samples/agent-bridge/`），不開入站埠。單任務（capacity 1）。

```sh
# 安裝時：0600 設定檔登記主 Skill→宿主對照與可用宿主（任務資料不能增減）
npm start -- pair --config /private/bridge.json --code-file /private/pair-code   # 一次性碼只從檔案讀取
npm start -- run  --config /private/bridge.json
```

設定檔 `{baseURL, credentialFile, journalFile, routes:{<主Skill>:{host:cli|a2a|mcp,target}}, cli:[{id,executable(絕對),args(樣板，僅 {skill}/{attemptId}),cwd?,inheritEnv?}], a2a:[{id,baseURL,cardSha256,credentialFile?}]}`。

- 憑證：0600 檔（目錄 0700），`wbi1.…` Bearer；每 24h 且閒置時輪替，新世代先落盤再使用；輪替回應遺失需重新配對。尚無 OS Keychain 後端。
- Journal：每次狀態變更先 fsync 再送出（claim requestId、attempt/lease、遠端 task/pid、未送達的 submit 本文）。重啟只做「同內容重送 submit」與 `B/reconcile`，絕不重跑宿主工作；中斷中的 attempt 取消遠端並 release。
- 取消：heartbeat `cancelRequested`、租約失效、硬期限或 SIGTERM → 中止宿主、取消遠端、release，不提交。
- 工具：僅 lease `allowedTools`；上限取 `author.budget.maxToolCalls`（缺則 10）；每次新 callId；`unknown_result` 立即停止不重試。
- 五個主 Skill：workspace-author（role workspace-setup）、usecase-planner / test-author / module-authoring / acceptance-summary（role qa-author）；輔助技能（playwright-authoring、catalog-reuse、usecase-healer…）只隨主 Skill 附帶。claim 的路由欄位含 command/argv/endpoint/url/agentCard/env 等一律拒絕。
- **MCP**：`McpIntake` 沿用上面的單次 `runOnce`（工作區 Agent Token，僅 test-author）；不使用 Bridge 憑證。
- **A2A**：`cardSha256` 釘選核准的 Agent Card，RPC 位址須同源；`message/send`→輪詢 `tasks/get`→終態 artifact（data part=結果、file bytes=附件，拒絕 URL 附件）；`input-required` 取消並拒絕。
- **CLI**：`spawn(executable, argv, {shell:false})`，環境只含 `inheritEnv`；以 stdin/stdout JSON lines 傳結構化工作與工具代理；輸出大小與逾時有限。

### Claude Code / OpenClaw（2026-12-17 本機）
- Claude Code 2.1.351：可作 CLI 宿主（`claude -p --input-format/--output-format stream-json`，`--mcp-config`、`--allowedTools`）或 MCP 宿主。**未實測**與本 Bridge 的 CLI JSON-lines 協定銜接（需包裝腳本；本批未寫）。
- OpenClaw：本機未安裝（無 `openclaw`、`~/.openclaw`），**未驗**。

## 執行探測（src/probe）

check-in 回傳的 `probes[]` 由 `src/probe` 處理：實啟並關閉 Chromium 回報版本；依安裝設定 `probeRoots`（`rootId → 絕對路徑`，僅存本機、不送 Server）驗證目錄（唯讀不試寫；讀寫只建專用測試檔並刪除；`..`／連結越界以 realpath 判定）；逐站開啟核准頁（空白 context，只放行同 origin，主框架導向他 origin 即中止並回報 `redirectedOut`）。結果只含事實布林與版本，不含目錄清單或頁面文字。環境摘要與挑戰不符或已逾期時不回應。

## Agent 主機安裝（AA-14b）

Bridge 只需主動連出 HTTPS 到 Whippet Server，不開入站埠，不需要 Docker 或 Whippet 原始碼樹。

1. **打包（建置機，乾淨 checkout）**：`sh runtimes/agent-bridge/scripts/pack.sh [輸出目錄]` 會 `npm ci`、建置、跑 Bridge 測試，產出 `whippet-agent-bridge-<rev>.tar.gz` 與 `.sha256`。壓縮檔內含 `runtimes/worker`（dist、skills、僅 production 依賴）與 `runtimes/agent-bridge/dist`，保持 Bridge 相對匯入的目錄結構。傳到 Agent 主機後先核對 SHA-256，再解開。
2. **前置**：Node 22.12+；Chromium（探測與受管登入／證據要用）：`npx --prefix runtimes/worker playwright install chromium`（離線環境預載瀏覽器並設 `PLAYWRIGHT_BROWSERS_PATH`；Linux 另需 `playwright install-deps` 對應的系統套件）。
3. **私有目錄**：建立 0700 目錄（例 `/var/lib/whippet-bridge/`，擁有者為專用服務帳號），其下放設定檔、憑證檔、journal；檔案一律 0600。
4. **受控根目錄**：在設定檔 `probeRoots` 以 `rootId → 絕對路徑` 登記允許 Agent 讀寫的目錄（僅存本機，不送 Server）。唯讀目錄不試寫；越界連結以 realpath 判定拒絕。
5. **宿主設定**：設定檔 `routes` 把主 Skill 對到 `cli`、`a2a` 或 `mcp`。CLI 登記絕對路徑 executable 與參數樣板；A2A 釘選 `cardSha256`；MCP 使用工作區 Agent Token（`--token-file`）。任務資料不能增減宿主（見上一節）。
6. **配對**：管理者在 Web 簽發一次性配對碼；寫入檔案 `umask 077; printf '%s' "$CODE" > /var/lib/whippet-bridge/pair-code`，執行 `node dist/cli.js pair --config /var/lib/whippet-bridge/bridge.json --code-file /var/lib/whippet-bridge/pair-code`，完成後刪除碼檔。成功後憑證檔（`credentialFile`）為 0600 `wbi1.…`；每 24h 閒置時自動輪替。遺失憑證或疑似外洩：Server 端撤銷個體並重新配對。
7. **常駐**：`node dist/cli.js run --config …`，建議以 systemd／launchd 單一實例執行（同一 journal 有互斥鎖），`Restart=on-failure`；SIGTERM 會取消宿主工作並 release。範例 unit 要點：`User=whippet-bridge`、`UMask=0077`、`NoNewPrivileges=yes`、`ProtectSystem=strict`、`ReadWritePaths=` 僅私有目錄與受控根目錄。
8. **驗收**：Web「Agent 來源」顯示個體上線並完成環境探測（瀏覽器版本、目錄、核准站台）；憑證檔權限不是 0600、目錄不是 0700 時程式拒絕啟動。

升版＝重新打包並替換整個 `runtimes/` 目錄；journal 與憑證檔保留。
