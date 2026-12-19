# RF 任務索引

[開工指令](../pm-prompt.md) · [規格](../spec.md) · [驗收](../acceptance.md) · [進度](../../../tracking/implementation.md#系統改善-rf)

RF-00 為本次設計交付。每批兩條工作可在檔案互斥下並行，批次之間依整合結果交接。任務編號對應原檢視項次。

| 批次 | 任務 | 專責 | 前置 | 案例 |
| --- | --- | --- | --- | --- |
| 1 | [RF-01 Manager 機密遮罩](rf-01.md) | 受管執行 | RF-00 | R01、H |
| 1 | [RF-02 Worker 敏感輸出判斷](rf-02.md) | Worker Harness | RF-00 | R02、H |
| 2 | [RF-03 對話 Run 索引](rf-03.md) | Web 歷程 | 第 1 批整合 | R03、H |
| 2 | [RF-05 子案輪詢與切區](rf-05.md) | Web 子案 | 第 1 批整合 | R05、H |
| 3 | [RF-04 Corgi 派工分檔](rf-04.md) | Server 派工 | 第 2 批整合 | R04、H |
| 3 | [RF-06 Web API 領域拆分](rf-06.md) | Web 介面 | 第 2 批整合 | R06、H |
| 4 | [RF-07 慢速派工與控制延遲](rf-07.md) | Server 效能 | RF-04 與第 3 批整合 | R07、H |
| 4 | [RF-08 完整歷史查詢成本](rf-08.md) | 資料效能 | RF-06 與第 3 批整合 | R08、H |
