# QA 測試流程開工交接

## 給下一位總指揮的任務

你負責 Whippet QA 流程與執行可靠性改善。先讀 [AGENTS.md](../../../AGENTS.md)、[進度](../../tracking/implementation.md#qa-測試流程與執行可靠性)、[分工](../../tracking/delegation.md#qa-測試流程與執行可靠性)與[需求](spec.md)。只載入本輪[任務卡](tickets/README.md)及引用段落。沿用 [Agent Harness](../usecase-agent-platform.md#agent-harness)。完成必要檢查後交付一個可驗證批次，再進下一批。

### 首批操作

1. 核對 git status、HEAD、worktree、現有測試與環境。保留無關的未追蹤檔。檢查 CodeGraph 索引，先追查 createAuthor、workspaceMessage、CheckAuthorIntent、ProgressPlan、SettleDispatch 和前端 sendMessage。先在隔離庫重現，不能重置現有 Lab。
2. 啟動 W1-01、W1-04、W1-05、W1-06 的第一步，W2-01 可同步畫原型。人力不足先做受理契約、現況基準與 Corgi 診斷。分派時只給任務編號、工作目錄、寫入範圍、相關段落和回報格式。
3. 總指揮先鎖定收據欄位、權限、錯誤分類、快照與證據格式。核對相似案例、意圖拒絕、既有 MCP 呼叫端、黃金題與客製報告工具的實際契約。把範例與異常回覆納入 W1-01 的測試。W1-03 可獨立開發，與 W1-01 同步消費端。
4. W1-01 合併後實作 W1-02。W1-06 先記現況，再核對新行為。首批展示一筆延遲 15 秒的意圖判定、重整接續、回應遺失同鍵重送及一次安全重驗。E10 故意失敗仍要有可讀報告。
5. 每批以 [R1–R8 與波次門檻](spec.md)和[矩陣](acceptance.md)核對。遇到 Corgi 版本、模型、憑證或環境限制，分開記錄受阻項及能推進的工作。每批交回變更、測試、實際結果、未驗項、部署與回退方式。除非另有授權，不推送、不修改共用環境或清庫。

### 首批環境檢查

```sh
git status -sb
git log -1 --oneline
git worktree list
docker version
docker compose version
go -C services/server build ./...
go -C services/server vet -tags=integration ./...
npm --prefix apps/web run build
```

先依各元件鎖檔準備依賴，先建 Worker 再跑 Manager 測試。Server 整合測試使用專屬 TEST_DATABASE_URL 與 `go -C services/server test -tags=integration -race -count=1 -p 1 ./...`，確認未跳過 PostgreSQL。變動 Harness 時逐入口實測放行與拒絕。W1-05 的工具尚待建立，不能把上述檢查當成 Lab 部署完成。

### 交付摘要格式

批次與版本／本輪任務／測試環境與所用入口／預期及實際結果／Run、task 與報告位置／復原與回退結果／受阻原因與下一件可獨立執行的工作。狀態只填實作計畫，任務卡保留可重用的執行條件。
