# 第一批開工指令

> 2026-12-17 更新。以下為先前草案，子案建立與 SDK 已於 Corgi SP6 實作。請依[三種 Agent 接入方式與 SP6 盤點](../agent-access.md)重新核對範圍。

> 舊版工作指令已停用。請讀 [AA 首批開工說明](../agent-access/pm-prompt.md)。

可直接交給 Codex 或 Claude Code。第一批交付可供 Whippet 依賴的科基 Go SDK、發布樣本及乾淨建置證據。

## 開工前

1. 讀取兩個專案各自的 AGENTS.md、[需求](spec.md)、[架構](../../architecture/corgi-consumer-sdk.md)、[目標契約](../../../contracts/corgi-consumer-sdk-v2.md)與[分工](../../tracking/delegation.md#corgi-消費端-sdk-遷移)。在[實作計畫](../../tracking/implementation.md#corgi-消費端-sdk-遷移)填入具名 owner，僅將開始的任務改為進行中。
2. 從 Whippet 根目錄確認兩側版本及未提交變更。若與設計基準有差異，先比對介面及 SDK 能力，保留使用者現有工作。不得為了重現基準而重設工作目錄。

```sh
git status --short
git rev-parse HEAD
git -C ../corgi status --short
git -C ../corgi rev-parse HEAD
(cd ../corgi/sdks/go && go list -m && go test ./...)
(cd services/server && go env GOWORK && go test ./internal/agentgateway ./internal/corgi)
```

3. 核對科基的 `docs/guides/consumer-integration.md`、`docs/adr/0007-web-consumer-sdks.md`、`contracts/a2a.md`、`contracts/http-v1.md`、`sdks/go`。先標出已具備、需擴充、待實測三類。Java SDK 僅供比對語意。

## 執行順序

- 先做 [CS-01](tickets/cs-01.md)。若缺少可信身分查詢，先在科基確立契約及拒絕案例。以真實 Gateway 核對 SDK 與租約、核銷的請求及回應，完成套件測試。
- 再做 [CS-02](tickets/cs-02.md)。確認模組解析來源、固定版本及校驗值，避免把相鄰目錄或個人快取當作 CI 依賴。以隔離樣本驗證授權目錄與發布。首批以匯入 SDK 的整合測試證明依賴可用，正式 Server 呼叫路徑由 CS-04、05 接手。
- 若模組尚未發布，先驗證本機聯合開發、契約測試與樣本。將乾淨建置標成受阻，列出缺少的來源或權限。不可複製 SDK 原始碼到 Whippet、自行實作 HTTP 替代或擅自推送版本。

## 收尾

按[驗收矩陣](acceptance.md)回報已覆蓋的子項及尚未跑過的入口。記錄版本、命令、去識別證據位置及下一批可用的介面。跨批次交接依追蹤規範建立有日期的快照。僅在 SDK 可還原且關鍵能力已驗證後放行第二批。第一批不切換正式流量、不修改線上資料。
