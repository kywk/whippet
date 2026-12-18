# Whippet Server 使用的 Corgi Go SDK

固定來源為 Corgi 提交 `b5e589206adc78173f2f227b5edf787e0675e167` 的 `sdks/go`。保留非測試 Go 原始碼（含子套件）、go.mod、go.sum、README.md 及 consumer-manifest.schema.json。這些檔案逐一對應上游原文。[SDK README](README.md) 的跨目錄連結與範例以該版 Corgi 原始碼為準。Whippet 部署請從[新工作區設定](../../docs/guides/corgi-operations-runbook.md)開始。

[Server go.mod](../../services/server/go.mod) 以相對路徑 replace 引用本目錄，版本由上述提交決定。[Dockerfile](../../services/server/Dockerfile) 在下載依賴前複製 SDK。建置 Server 不需另行簽出 Corgi。

若只更新 Gateway，須先比對 SDK、契約、結構及 Worker 相依性，核對串接測試後分別記錄提交。SP8 的 Gateway `6a31149` 修正模型離線時的配置判斷，內附 SDK 仍使用上述來源。

## 升版查核

1. 選定與 Gateway 相符的完整提交，從乾淨快照同步上述檔案，移除上游已刪除的來源。核對檔案清單與內容，更新本頁及 [Gateway 測試版本](../../services/server/internal/corgi/sp6_fixture_integration_test.go) 的 `upstreamSHA`。
2. 在上游執行 SDK 測試。回到 Whippet 驗證 Server 建置及[Manifest 測試](../../scripts/test/corgi-sp6/README.md)。目錄名保留 SP6，測試使用指定快照。
3. 準備可建立測試資料庫的隔離 PostgreSQL、Flyway CLI 或 Docker。以受保護設定提供 `TEST_DATABASE_URL`，將 `CORGI_SRC` 指向同版乾淨簽出目錄，`CORGI_GO` 指向符合上游 go.mod 的 Go 執行檔。在 Whippet 根目錄執行下列指令，逐項確認有執行且未略過。

```sh
go -C services/server test -tags=integration -count=1 -v ./internal/corgi
```

最後以[實際工作區](../../docs/guides/agent-gateway-integration.md)核對部分配給、依原需求名查回、取消、重啟及越權拒絕。
