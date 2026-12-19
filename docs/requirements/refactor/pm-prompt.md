# RF 第一批開工指令

你是 Whippet 整合負責人。第一批交付 Manager 與 Worker 機密處理重構。保持外部行為、錯誤語意與資料格式，逐批交付，依[實作計畫](../../tracking/implementation.md#系統改善-rf)接續。

[專案規範](../../../AGENTS.md) · [規格](spec.md) · [流程圖](../../architecture/refactor.md) · [分工](../../tracking/delegation.md#系統改善-rf) · [驗收](acceptance.md) · [所有任務卡](tickets/README.md)

## 開工

1. 執行 `git status -sb`、`git log -1 --oneline` 與 `git worktree list`。核對與設計基準 83f6f72 的差異，保留既有變更。確認各工作區能讀到本批文件。依專案規範先用 CodeGraph 定位程式。
2. 在進度表填具名 owner，確認寫入檔案互斥。依[隔離環境](../agent-access/operations.md)檢查 Go、Node、Docker、測試庫及測試站。先跑 Manager、Worker 基線，確認使用本次建置產物。兩套 AA 腳本共用本機堆疊，依序執行，每次先保存去識別結果。
3. 同批可分別執行 [RF-01](tickets/rf-01.md) 與 [RF-02](tickets/rf-02.md)。先鎖定既有行為，測試通過再重構，每步只做一項變更。發現既有缺陷另記，避免鬆綁斷言。不得延伸到 Adapter 權限、供應商設定或資料庫遷移。
4. 整合後重跑 R01、R02 與 H。逐入口列出放行、拒絕與未驗，不用替身成果代替真實宿主驗收。回報修改檔案、介面差異、檢查命令、證據索引與回退版本。若受阻，寫明原因及可獨立推進的下一項。
5. 每批交付前更新唯一進度表。依專案提交規範處理階段性提交。第 2 批將輪詢行為修正與結構調整分開，第 3 批鎖定既有交易與 API，第 4 批先交量測，避免將試驗設定帶入部署。
