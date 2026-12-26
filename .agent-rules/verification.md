# MVP 驗證原則

[主規範](../AGENTS.md)

- 依改動執行受影響模組的編譯／型別檢查與最小相關測試；通過後繼續開發。
- UI 文案、樣式與文件等低風險改動，以直接檢視確認，不新增鏡像實作的測試。
- 自動化測試優先覆蓋：草稿版本發佈門檻、重複任務不重跑、Worker 回收後才釋放名額。
- 整合時使用一條主要操作流程 smoke test；避免每個小步驟重跑全套 E2E。
- Mac Docker、跨主機連線與影像傳輸，在功能整合時各做代表情境；環境不可用就註明未驗證，其他工作照常進行。
- 隔離測試環境、測資、報告與暫存一律建在 `~/workspace/tests/whippet/<任務>/`，不得寫入專案目錄（repo 內 `.local`、根目錄 `test-results/`、`deploy/.local` 的測試子目錄皆然），即使有忽略規則亦然；舊腳本預設寫回 repo 時，執行前先以環境變數改指（agent-access：`WHIPPET_AA_LOCAL`、qa-workflow：`WHIPPET_QA_LOCAL`）。Lab 部署狀態（`deploy/.local/lab-masa`）非測試隔離環境，維持其工具約定。
- 自動修復不能刪除或弱化原本測試意圖來換取通過。報告以實際執行結果為準。
- 平台的開發驗證保持精簡；產品要求的「每個發佈 revision 必須通過 E2E」仍須實作。
- 整合階段先建置相關模組，再執行成功／斷言失敗各一條端到端流程；單純測試派給指定 Muse 模型。
- Harness 規則變更或新增 Agent／adapter 時，從內建、各第三方 adapter 及受影響的 MCP 互動／接單正常入口各驗放行與拒絕，逐項回報結果與缺口。
- [Lab Masa](../deploy/lab-masa/README.md)工具從根目錄以 `python3 -B deploy/lab-masa/test_tools.py -v` 驗證。
