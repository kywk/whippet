# Corgi Go SDK（固定版本拷貝）

- 來源：Corgi 倉庫 `sdks/go`，提交 d120f17aff3916794017d53540158c48af059ab9。
- 只含非測試 .go、go.mod、go.sum、README 與 manifest schema；未修改任何檔案。
- services/server/go.mod 以 `replace github.com/whippet/corgi/sdks/go => ../../third_party/corgi-sdk-go` 引用（相對路徑，不含個人路徑）。Dockerfile 在 `go mod download` 前先 COPY 此目錄。
- 升版：重新自 Corgi 指定 SHA 拷貝並更新此檔 SHA，重跑 `scripts/test/corgi-sp6`。
