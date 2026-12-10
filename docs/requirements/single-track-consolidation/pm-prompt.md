# 單軌收斂與架構重構 開工交接

2026-12-11 建立。規格與 Q1–Q13 決策見 [spec.md](spec.md)，進度見[實作計畫](../../tracking/implementation.md#單軌收斂與架構重構)，派工方式見[分工計畫](../../tracking/delegation.md#單軌收斂與架構重構)。

## 開工前提

- 基準：`develop @ b832b01`（Corgi 單軌 CST-0–5 已結案）。Corgi 基準 `../corgi @ 7f273b2`。
- 不需要任何向下相容、資料遷移或回切。既有環境一律清庫重建。
- 依使用者授權可以 commit，不 push，不改寫歷史。

## 開工步驟

1. 建立 worktree：`git worktree add ~/workspace/worktree/whippet/refactor-single-track -b refactor/single-track develop`。
2. 記錄基準：在 worktree 跑一次 Server 整合測試（`-race`）、Manager、Worker 測試與 Web 建置，把耗時與結果寫入實作計畫 STC-0，作為行為不變的參照。已知基準失敗須先列出。
3. 依實作計畫的波次派工：
   - 第 1 波：Ticket 01。
   - 第 2 波：Ticket 02。
   - 第 3 波：Ticket 03→04→05→06 依序執行，由同一位 Server 收斂 Agent 負責 03–05；Ticket 07 在 02 合併後與 03 並行。
   - 第 4 波：Ticket 08 草案，**停下來等使用者確認**後再派 09。
   - 第 5 波：Ticket 10。
4. 每張任務卡完成時：更新卡片勾選與 Status，在實作計畫填成果與實際驗證，再提交（提交格式依 `.agent-rules/commit-message.md`；刪除功能的提交在標題加 `!`）。

## 注意事項

- `V1__schema.sql` 在本次重構合併前直接修改，不新增 V2；每次修改後都要從空資料庫重跑 Flyway 與整合測試。
- 03–05 共用 `postgres.go`、`http.go`、`gateway_*.go`，因此依序由同一位 owner 執行，不並行。
- 刪除時以「無正式入口、無現行規格」為準。不確定的項目先記在任務卡，交總指揮判定，不擅自保留或刪除。
- Workspace 封存的「停止接單、等候在途」不屬於 Gateway 排空，予以保留。
