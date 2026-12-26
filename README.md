# Whippet

自架的 Playwright 測試平台。QA 用對話描述情境與預期結果，檢查驗證報告後確認發佈。已發佈的腳本可由遠端 Worker 獨立執行，不依賴模型或 Corgi。

## 本機啟動

1. 準備 Docker、Compose v2 以上及 `openssl`，依[本機啟動與停止指令](deploy/README.md#本機啟動)建置並載入範例。
2. 開啟 [Whippet](http://localhost:18080)，以預選的 **QA User** 登入。若已設定 `WHIPPET_ADMIN_TOKEN`，需輸入管理 key。
3. 執行「固定頁面：成功範例」並查看報告。再跑「固定頁面：斷言失敗範例」，預期結果為 `failed`。兩者都使用本機 HTML。

## 部署與使用

- [正式部署與子路徑](deploy/README.md) · [Lab Masa 離線部署](deploy/lab-masa/README.md) · [即時監看與備援](docs/guides/live-view.md)
- 對話撰稿需先為工作區[指派 Agent 來源](docs/architecture/agent-gateway.md)。可用[直連模型](services/server/README.md#直連模型診斷與切換)、[外部 Agent 接單](skills/whippet-worker/references/setup.md)或 [Corgi](docs/guides/corgi-operations-runbook.md)。

## 開發

[產品規格與驗收](docs/requirements/mvp.md) · [架構](docs/architecture/design.md) · [Agent 工作規範](AGENTS.md) · [實作進度](docs/tracking/implementation.md) · [CodeGraph](scripts/codegraph/README.md)

Whippet 授權尚未定案。[第三方組件盤點](docs/release/image-components.md)記錄已核對的映像、依賴與待補聲明。
