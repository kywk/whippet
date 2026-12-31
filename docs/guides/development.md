# 開發與驗證

[English](../en/guides/development.md) | 繁體中文

本文說明如何準備環境、執行檢查與提出修改。產品行為見[產品規格](../../SPEC.md)，元件關係見[架構](../architecture/design.md)。

## 準備

- Go 1.27.5 以上、Node.js 22.19 以上。版本以各模組的 `go.mod` 與 `package.json` 為準。
- 瀏覽器檢查需要 Playwright Chromium，Web 另需 WebKit。

```sh
npm ci --prefix apps/web
npm ci --prefix runtimes/worker
npx --prefix runtimes/worker playwright install chromium webkit
```

瀏覽器放在非預設目錄時，設定 `PLAYWRIGHT_BROWSERS_PATH`。

## 執行檢查

除非另有說明，在模組目錄執行。

| 模組 | 指令 |
| --- | --- |
| Web `apps/web` | `npm run dev` 啟動開發伺服器，`npm test` 建置並跑全部檢查 |
| Server `services/server` | `go vet ./...`、`go test ./...` |
| Manager `services/manager` | `go vet ./...`、`go test ./...` |
| Worker `runtimes/worker` | `npm run build`、`npm test`。沙箱案例只在 Linux 執行 |
| Agent Bridge `runtimes/agent-bridge` | 先安裝並建置 Worker，再 `npm run build`、`npm test` |
| 官網 `apps/site` | 從根目錄執行 `node scripts/site/build.mjs --out _site` |
| 文件 | 從根目錄執行 `node scripts/check-docs.mjs` |

Server 整合測試加上 `-tags integration`，以 `TEST_DATABASE_URL` 指向已套用全部 Flyway 遷移的隔離 PostgreSQL。測試會寫入資料，不要指向使用中的資料庫。各模組的啟動方式見 [Server](../../services/server/README.zh-TW.md#執行)、[Manager](../../services/manager/README.zh-TW.md)、[Worker](../../runtimes/worker/README.zh-TW.md)與 [Agent Bridge](../../runtimes/agent-bridge/README.zh-TW.md)。

## 修改原則

- **相容**：優先新增，保留既有入口與預設行為。
- **資料庫**：已合入的 Flyway 檔案不修改。結構異動新增下一版 `V<N>__<說明>.sql`。
- **測試**：修復測試時保留原斷言與預期值。發佈門檻、重複請求、名額釋放與跨工作區拒絕都要有自動化測試。
- **路由**：新增或移除 HTTP 路由時更新[路由索引](../../contracts/http-routes.md)，Server 測試會比對。
- **介面文字**：放在 `apps/web/src/locales/`，各語言的鍵與參數相同。Server 句子附代碼，譯文放在各語言的 `server.json`。
- **文件**：`README.md` 是英文，旁邊的 `README.zh-TW.md` 是中文。其他英文版放在 `docs/en/`。兩種語言同一次更新。
- **機密**：不提交 `.env`、金鑰、真實帳密或內部服務名稱。

介面設計見 [DESIGN.md](../../DESIGN.md)。

## 提出修改

說明問題、做法與已執行的檢查。無法執行的檢查也請列出。行為改變時，同時更新產品規格與契約。
