# WP 任務卡

[規格](../spec.md) · [架構](../../../architecture/ai-performance.md) · [驗收矩陣](../acceptance.md) · [分工](../../../tracking/delegation.md#ai-執行效能-wp) · [進度](../../../tracking/implementation.md#ai-執行效能-wp)

| 波次 | 任務 | 角色 | 前置 | 驗收 |
| --- | --- | --- | --- | --- |
| W0 | [WP-01 基準與時間線](wp-01.md) | 效能 QA | 設計文件 | P01 |
| W1 | [WP-02 共享租約與接手](wp-02.md) | Server 資料層 | WP-01 | P02 |
| W2 | [WP-03 Corgi 長任務契約](wp-03.md) | SDK 整合 | WP-02、上游 W2 能力 | P03 |
| W3 | [WP-04 事件派工與控制](wp-04.md) | Server 排程 | WP-03 | P04 |
| W3 | [WP-05 關頁續跑與摘要](wp-05.md) | Server 工作流 | WP-04 | P05 |
| W3 | [WP-06 前臺事件更新](wp-06.md) | Web | WP-05 | P06 |
| W4 | [WP-07 預熱與隔離](wp-07.md) | Manager | WP-06 | P07、H |
| W4 | [WP-08 分類與完整輸入預算](wp-08.md) | Harness | WP-07 | P08、H |
| W5 | [WP-09 分類修復與斷言保護](wp-09.md) | 驗證引擎 | WP-08 | P09、H |
| W5 | [WP-10 品質評估](wp-10.md) | 品質 QA | WP-09 | P10、H |
| W6 | [WP-11 雙副本真實驗收](wp-11.md) | 整合 QA | WP-10、全案 W1–W5 整合 | P11、H |
