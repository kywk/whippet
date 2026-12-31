# Corgi v2 工作區驗收

## 工作區驗收

在隔離 Gateway 使用合成資料，按[操作手冊](corgi-operations-runbook.md)設定母案。以下步驟需記錄實際結果。

1. 檢查兩個發布別名與 JWKS。撤下其中一個別名，確認診斷指出缺項，恢復後再驗。
2. 未選用的工作區沒有子案。A 工作區兩個角色共用一個子案，B 使用另一個。模擬建立回應遺失，重啟後核對原 ID 和建立鍵。
3. 只在 A 發布 workspace-setup，確認設定提案可送、qa-author 受阻。發布後再送撰稿。比對 taskId、contextId、回條及候選內容。
4. 查詢與取消同一任務，確認取消後不套用結果。替換任務 ID、修改輸出、移除回條及撤權均須拒絕。
5. 僅對可丟棄子案測試永久封存。核對遠端 revision 衝突、封存後停止派工及不重建。確認另一區仍可使用。

## 歷史驗收紀錄

以下保留舊版結果供追溯。新部署請使用上方流程。

<a name="2026-12-10-單軌實測結果"></a>

## 2026-12-11 單軌收斂後實測結果

當批通過空庫初始化、受管撰稿、跨範圍拒絕、本地 Playwright 與外部接單測試，也驗過 401、403、429 後恢復。原始記錄見本文件的 Git 歷史。當時的雙 Project 測試資料不適用目前母案、子案與角色配給流程。現行測試結果見[工作區驗收矩陣](../requirements/agent-access/acceptance.md)。

### NX-2 本機 Playwright 實機補驗

在 `bed299f` 的獨立測試資料庫上，部署後重測、Inspection、登入驗證與客製報告預覽均有實際結果。斷言失敗也有失敗簽章及可讀報告。這些工作由 Manager 確認、Worker 回收名額，未送往 Corgi。

完整客製報告腳本回報 0 pass、11 fail、1 blocked。R1–R4、R6、R7 先遇到驗證的 `gateway_unavailable`，R5 缺故障注入 fixture，三種受管引擎與兩種 MCP 入口缺 Corgi target。黃金任務定義 14 題通過，離線回放 43 項通過。G01–G14 的 live 評分需要配置 Corgi、對應模型與 QA manifest，且 live 腳本在發出請求前拒絕 NX-2 的連接埠。[黃金任務重跑方式](../../scripts/test/golden/README.zh-TW.md)
