# Agent Gateway Runtime

`runtime.Manager` 使用節點憑證註冊能力與模型 ID，依 Gateway 回傳的間隔發送心跳。Manager 可執行管理端建立的 `manager` 或 `worker` 節點。每組節點憑證由單一程序使用，`capacity` 對應本機可同時執行的 Worker 數量。Gateway 另外核對實體與 Project 席位。[HTTP v1 節點契約](../contracts/http-v1.md#節點與租約)

註冊時回收前一個程序遺留的 attempt。執行中的租約由心跳續期，租約逾時或 Gateway 要求取消時會取消 Worker context。Worker 回傳後才送出回收確認。Manager 使用原 `request_id` 重送結果未知的 claim，並重送未確認的 finish。既有 attempt 的模型或工具執行各由原 Worker 完成。

`runtime.NewChatWorker` 使用 Gateway 的受管 Chat Completions 路徑。管理者透過 Gateway 設定模型端點、供應商名稱與 API key。Gateway 注入憑證並計量模型請求，runtime 設定只需要 `ready_model_ids`。Worker 只向模型宣告任務快照所列且本機已註冊的工具，逐次通過 Gateway grant 後交給部署時指定的領域 adapter。[HTTP v1 模型設定](../contracts/http-v1.md#管理登入與設定) · [Chat Completions](https://developers.openai.com/api/reference/resources/chat/subresources/completions/methods/create)

## 獨立節點

管理者先在 Gateway 建立 `managed` 節點及 Project 模型，將節點 token 注入 `GATEWAY_NODE_TOKEN`。以下 `node.json` 中的工具與結果端點由部署者針對各 Project 設定。

```json
{
  "gateway_url": "https://gateway.example.internal",
  "node_id": "notes-node",
  "capacity": 1,
  "capabilities": ["notes.summarize"],
  "ready_model_ids": ["assistant"],
  "tools": [
    {
      "id": "notes.read",
      "name": "read_note",
      "description": "Read one note by ID",
      "parameters": {
        "type": "object",
        "properties": {"note_id": {"type": "string"}},
        "required": ["note_id"],
        "additionalProperties": false
      }
    }
  ],
  "projects": {
    "notes-project": {
      "result_url": "https://notes.example.internal/results",
      "tool_urls": {"notes.read": "https://notes.example.internal/tools/read"},
      "token_env": "NOTES_CALLBACK_TOKEN"
    }
  }
}
```

在 `agent-gateway/` 執行 `go run ./runtime/cmd/node -config /path/to/node.json`。`token_env` 是領域 callback 的選用 Bearer 環境變數名稱。

- 工具 callback 接收 `POST` JSON `{"grant":{...},"arguments":{...}}`。領域後端以自己的 Project key 和已驗證的使用者身分消費 grant，核對工具及當前領域權限後才執行，並回傳 JSON 結果。
- 結果 callback 接收 `POST` JSON，包含 `project_id`、`workspace_id`、`user_id`、`task_id`、`attempt_id` 與 `output`。宿主保存輸出並回 `{"result_ref":"…"}`，依 Gateway 任務與原使用者授權提供結果。以 attempt ID 作為領域結果寫入的冪等依據。
- Context 取消會停止本機 HTTP 呼叫。領域後端另負責其外部程序和資源租約的回收確認。

自治宿主可直接注入 `ToolExecutor`、`ResultStore`，或提供自訂 `Worker` 處理其他能力及 `waiting_input`。Worker 必須等待本機資源回收才回傳。[自治宿主範例](../examples/embedded/README.md)
