# 自治內嵌範例

範例宿主從 Go 程式呼叫 `gateway.Open`，用 `Config.Identity` 提供本機管理者和任務使用者。節點用自己的 token 跑 Gateway 的正常節點流程。自訂工具 `notes.read` 使用宿主的 Project key 消費 grant，只允許讀取本機 `welcome` 筆記。

從 `agent-gateway/` 在 Linux 或 macOS 執行。指定一個本機 PostgreSQL 資料庫及一個專用狀態目錄。Gateway 啟動時套用 migration。狀態目錄保存加密金鑰、宿主憑證與任務輸出，資料庫保存任務、租約與配額。

```sh
export GATEWAY_DATABASE_URL='postgres://postgres@127.0.0.1:54330/postgres?sslmode=disable'
demo_state=$(mktemp -d)
go run ./examples/embedded -state "$demo_state" -demo run first-note
```

`-demo` 啟動只監聽 loopback 的 Chat Completions fixture。它檢查模型 Bearer，請求 `read_note` 並用工具回傳的資料產生結果。輸出 JSON 包含 `task_id`、`status`、`result_ref` 與 `output`。程式結束後可用同一個資料庫及狀態目錄查詢原任務。

```sh
go run ./examples/embedded -state "$demo_state" status TASK_ID
go run ./examples/embedded -state "$demo_state" -demo run first-note
```

第二次使用 `first-note` 會回傳同一筆任務。改用新的冪等鍵可提交下一筆任務。

使用自己的 Chat Completions 端點時，設定 `GATEWAY_MODEL_ENDPOINT`、`GATEWAY_MODEL_NAME` 與 `GATEWAY_MODEL_API_KEY`，並省略 `-demo`。宿主會設定指定的模型與憑證，`-input` 可替換任務內容。
