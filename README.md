![Whippet 測試流程，從對話撰稿、瀏覽器驗證、檢視報告到人工發佈](docs/assets/brand/hero.png)

# Whippet

自架的 Playwright 測試平台。QA 用對話描述情境與預期結果，檢查驗證報告後確認發佈。已發佈的腳本可由遠端 Worker 獨立執行，不依賴模型或 Corgi。

## 本機啟動

1. 準備 Docker、Compose v2 以上及 `openssl`，依[本機啟動與停止指令](deploy/README.md#本機啟動)建置並載入範例。
2. 開啟 [Whippet](http://localhost:18080)，以預選的 **QA User** 登入。若已設定 `WHIPPET_ADMIN_TOKEN`，需輸入管理 key。
3. 執行「固定頁面：成功範例」並查看報告。再跑「固定頁面：斷言失敗範例」，預期結果為 `failed`。兩者都使用本機 HTML。
4. 介面語言與主題在登入頁右上角「顯示設定」或側欄「更多功能」切換，選擇會保留在此瀏覽器。

## 部署與使用

- [正式部署與子路徑](deploy/README.md) · [Lab Masa 離線部署](deploy/lab-masa/README.md) · [即時監看與備援](docs/guides/live-view.md)
- 對話撰稿需先為工作區[指派 Agent 來源](docs/architecture/agent-gateway.md)。可用[直連模型](services/server/README.md#直連模型診斷與切換)、[外部 Agent 接單](skills/whippet-worker/references/setup.md)或 [Corgi](docs/guides/corgi-operations-runbook.md)。

## 開發

| 模組 | 開發與測試 |
| --- | --- |
| Web `apps/web` | `npm ci`、`npm run dev`、`npm test` |
| Server `services/server` | `go test ./...`，獨立啟動見[Server 說明](services/server/README.md#執行) |
| Manager `services/manager` | `go test ./...`，見[Manager 說明](services/manager/README.md) |
| Worker `runtimes/worker` | `npm ci`、`npm run build`、`npm test`，見[Worker 說明](runtimes/worker/README.md) |
| 外部 Agent `runtimes/agent-bridge` | 先安裝 Worker 依賴，再 `npm run build`、`npm test`，見[Agent Bridge 說明](runtimes/agent-bridge/README.md) |

需要 Go 1.27.5、Node.js 22.19 以上。瀏覽器檢查須先安裝 Playwright 瀏覽器。準備步驟、整合測試與隔離環境見[驗證原則](.agent-rules/verification.md)。

[產品規格](SPEC.md) · [介面設計](DESIGN.md) · [架構](docs/architecture/design.md) · [平台契約](contracts/whippet-v1.md) · [HTTP 路由](contracts/http-routes.md) · [實作進度](docs/tracking/implementation.md) · [Agent 規範](AGENTS.md) · [CodeGraph](scripts/codegraph/README.md)

Whippet 授權尚未定案。[第三方組件盤點](docs/release/image-components.md)記錄已核對的映像、依賴與待補聲明。
