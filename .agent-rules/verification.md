# 驗證原則

## 準備

- Go 與 Node 版本以 `go.mod` 與 `package.json` 的 `engines` 為準。shell 若設有 `GOROOT`，先取消，避免用到舊工具鏈。
- 瀏覽器檢查需要鎖檔版本的 Playwright Chromium，Web 另需 WebKit：`npx --prefix runtimes/worker playwright install chromium webkit`。放在非預設目錄時設 `PLAYWRIGHT_BROWSERS_PATH`，Server 與 Worker 串接測試同樣讀取。缺少瀏覽器造成的失敗不算產品缺陷。

## 指令

| 模組 | 指令（在模組目錄執行） |
| --- | --- |
| `apps/web` | `npm test`：建置後跑全部瀏覽器、無障礙與單元檢查。單項用 `node scripts/run-checks.mjs <名稱>`，輸出以 `WHIPPET_TEST_OUT` 指定 |
| `services/server` | `go vet ./...`、`go test ./...`。整合測試加 `-tags integration`，以 `TEST_DATABASE_URL` 指向已套用全部 Flyway 遷移的隔離 PostgreSQL |
| Server 與 Worker 串接 | 先建置 Worker 與 agent-bridge，以 `go test -tags workerbridge -c ./internal/manager` 編出 Manager 測試檔。Server 整合測試 tag 改為 `integration,workerbridge`，並以 `WHIPPET_MANAGER_BRIDGE_TEST` 指向該檔 |
| `services/manager` | `go vet ./...`、`go test ./...` |
| `runtimes/worker`、`runtimes/agent-bridge` | `npm run build`，再 `npm test`。Worker 的沙箱案例只在 Linux 執行 |
| 文件與授權副本 | 從根目錄執行 `node scripts/check-docs.mjs` |
| `deploy/lab-masa` | 從根目錄執行 `python3 -B deploy/lab-masa/test_tools.py -v` |

## 範圍

- 先跑受影響模組的型別檢查與最小相關測試，整合時再跑一條成功、一條斷言失敗的端到端流程。
- 必須有自動化測試的行為：發佈門檻、重複請求不重跑、Worker 回收後才釋放名額、跨 Workspace 拒絕。
- 文案、樣式與文件直接檢視，不寫鏡像實作的測試。
- Harness 規則或 adapter 變更，從內建、各 adapter、MCP 互動與接單的正常入口，各驗一次放行與拒絕。
- 替身、合成資料與真實環境的結果分開回報。環境不可用時標為未驗證，其他工作照常進行。

- 三處共用的工具參數驗證（Server、Manager、Worker）以 `contracts/testdata/tool-schema.json` 為同一份案例，修改任一處先補案例。
- 新增或移除 HTTP 路由時更新 `contracts/http-routes.md`，由 Server 單元測試比對。

## 隔離

舊腳本預設寫回 repo，執行前改指 `~/workspace/tests/whippet/<任務>/`：agent-access 用 `WHIPPET_AA_LOCAL`，qa-workflow 用 `WHIPPET_QA_LOCAL`。`deploy/.local/lab-masa` 是 Lab 部署狀態，不是測試環境，依其工具約定保留。
