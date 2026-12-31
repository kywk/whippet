# Whippet 文件

[English](README.md) | 繁體中文

指南、規格與契約的英文版在 [docs/en](en)，路徑與中文版相同。README 以 `README.md` 為英文、`README.zh-TW.md` 為中文。需求、決策紀錄與進度追蹤只有中文。

## 使用

| 文件 | 內容 |
| --- | --- |
| [使用指南](guides/usage.md) | 登入、設定工作區，建立、發佈與執行測試 |
| [即時監看](guides/live-view.md) | WebRTC、JPEG 備援與網路需求 |
| [MCP 指南](guides/mcp-agent.md) | 從 AI 工具使用工作區瀏覽器或接撰稿工作 |
| [唯讀檢視](guides/inspection-bridge.md) | 讓外部系統讀取結果與要求重測 |

## 部署與維運

| 文件 | 內容 |
| --- | --- |
| [部署](../deploy/README.zh-TW.md) | 本機啟動、正式 Compose、子路徑、升級與復原 |
| [手動發布](../deploy/release.md) | 從主機執行預檢與發布 |
| [Lab Masa 離線部署](../deploy/lab-masa/README.zh-TW.md) | 打包、傳送與更新離線站台 |
| [外部 AI 入口](../deploy/interactive.md) | 開啟、限制與關閉使用者委派的 MCP |
| [Corgi 維運](guides/corgi-operations-runbook.md) | 來源、子案、故障與對帳 |
| [Server](../services/server/README.zh-TW.md)、[Manager](../services/manager/README.zh-TW.md)、[Worker](../runtimes/worker/README.zh-TW.md) | 各元件的設定、啟動與檢查 |

## 接入 Agent

| 文件 | 內容 |
| --- | --- |
| [Agent 來源與派工](architecture/agent-gateway.md) | 直連模型、外部 Agent 與 Corgi |
| [Worker Skill 設定](../skills/whippet-worker/references/setup.md) | 為外部 Agent 安裝 Skill |
| [Agent Bridge](../runtimes/agent-bridge/README.zh-TW.md) | 接單參考客戶端，附[訊息範例](../contracts/samples/agent-bridge/README.zh-TW.md) |
| [企業 AI 客戶端](../integrations/README.zh-TW.md) | Microsoft 365 Copilot 與其他 MCP 客戶端 |

## 規格與契約

| 文件 | 內容 |
| --- | --- |
| [產品規格](../SPEC.md)、[詞彙表](../GLOSSARY.md) | 行為、狀態與用語 |
| [架構](architecture/design.md) | 元件、模組邊界與交易 |
| [Agent 接入](architecture/agent-access.md)、[客製報告](architecture/custom-report.md)、[外部 AI](architecture/external-ai.md)、[Corgi SDK](architecture/corgi-consumer-sdk.md) | 專題設計 |
| [平台契約](../contracts/whippet-v1.md)、[HTTP 路由](../contracts/http-routes.md) | 欄位、錯誤、訊息與存取條件 |
| [Agent 接入](../contracts/agent-access-v1.md)、[客製報告](../contracts/custom-report-v1.md)、[外部 AI](../contracts/external-ai-v1.md)、[Corgi SDK](../contracts/corgi-consumer-sdk-v2.md) | 專題契約 |

## 參與開發

| 文件 | 內容 |
| --- | --- |
| [開發與驗證](guides/development.md) | 環境、檢查與修改原則 |
| [黃金任務](../scripts/test/golden/README.zh-TW.md)、[QA 流程檢查](../scripts/test/qa-workflow/README.zh-TW.md)、[Agent 接入檢查](../scripts/test/agent-access/README.zh-TW.md)、[外部 AI 檢查](../scripts/test/external-ai/README.zh-TW.md) | 驗收工具 |
| [CodeGraph](../scripts/codegraph/README.zh-TW.md) | 建立程式索引 |
| [介面設計](../DESIGN.md)、[需求](requirements)、[決策紀錄](adr)、[進度](tracking/implementation.md)、[映像組件](release/image-components.md) | 中文文件 |
