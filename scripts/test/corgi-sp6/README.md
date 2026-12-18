# Corgi Manifest 隔離測試

使用獨立 Go module，需 Go 1.25 以上。先將 `CORGI_SRC` 指向符合[內附 SDK 固定版本](../../../third_party/corgi-sdk-go/VENDORED.md)的 Corgi 原始碼，備妥模組快取。從 Whippet 根目錄執行：

```sh
GO="$(command -v go)" scripts/test/corgi-sp6/run.sh
```

- manifest.go：由 runtimes/worker/skills 產生 whippet 命名空間的兩個需求與八份技能（references 內嵌並核對 sha256）。
- sp6_test.go：離線 Validate 與反例。子案查詢及取消由 services/server/internal/corgi 整合測試以實際 SDK 呼叫驗證。
- upstream-probes/：複製到 Corgi 原始碼拷貝（非原 checkout）執行的真實 Gateway 探針，見 docs/requirements/agent-access/corgi-sp6-findings.md。
