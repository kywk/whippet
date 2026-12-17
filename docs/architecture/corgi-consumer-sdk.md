# Corgi 消費端架構與流程

> 這是舊 CS 草案。開工請改用 [AA 版本](agent-access.md)。

[需求](../requirements/corgi-consumer-sdk/spec.md) · [跨專案契約](../../contracts/corgi-consumer-sdk-v2.md) · [切換](../requirements/corgi-consumer-sdk/operations.md) · [任務卡](../requirements/corgi-consumer-sdk/tickets/README.md)

以下描述預定版本。科基控制發布與遠端任務，Whippet 控制使用者授權、工作執行、證據及最終發佈。相同 Server 內的消費端與節點端使用不同的憑證、請求型別及網路入口。

## 1. 元件與信任邊界

```mermaid
flowchart LR
    U[Web 與 MCP] --> H[Whippet 授權與 Harness]
    H --> D[派工與對帳]
    H --> L[本機正式 Run]
    D <--> DB[(PostgreSQL)]
    D --> S[官方 Go SDK]
    S -->|Project Key| A[科基 A2A 與資源 API]
    A --> Q[科基工作佇列]
    N[Whippet 節點 Session] <-->|節點 Token| Q
    N -->|驗證指派| D
    D --> M[Manager]
    L --> M
    M --> W[受管 Worker]
    D --> E[外部 MCP 接單]
    W --> R[Whippet 成果與回收紀錄]
    E --> R
    R --> D
    D -->|完成回報| N
```

- `internal/corgi` 持有業務排程與授權，經窄介面呼叫官方 SDK。介面僅暴露目錄、名片、送查取消、租約及核銷等實際需求。組裝層注入 SDK 工廠。移除手寫 URL、傳輸、舊 wire DTO 和平行錯誤解析器。
- `internal/agentgateway` 收斂為節點端。Session 的 WebSocket、Long-Poll、續租、資源載入收據與模型通道均保留。節點 Token 不進 SDK，Project Key 不交給 Manager、Worker 或瀏覽器。
- 本機與科基共用實體名額。互動瀏覽器先保留本機容量，再以 session ID 取得資源租約。續租失敗停止新操作，終止瀏覽器並查證遠端已釋放，到期後仍須對帳。不可因連線消失提前釋放。
- 每次工具呼叫先驗本機意圖、Token、網站及預算，再核對節點核發的 grant 與參數摘要，由 SDK 核銷。核銷結果不明時凍結該 call，重查本機紀錄與遠端證據，不重做副作用。

## 2. 管理介面與別名

沿用 Super Admin 的 `GET / PUT /api/admin/workspaces/{id}/agent-gateway`。下例為完整 PUT。首次設定另帶只寫的 `projectKey`。GET 僅回設定、`keyConfigured`、`keyVersion`、效期與健康檢查欄位。

```json
{
  "corgiWorkspaceId": "whippet",
  "corgiProjectId": "whippet-ws-alpha",
  "authorAlias": "alpha-author",
  "externalAlias": null,
  "browserAlias": "alpha-verify"
}
```

| 操作 | 目標行為 |
| --- | --- |
| 完整設定 | 提供兩個範圍欄位與全部三個別名欄位。首次至少一個非空，已設定者可用 null 停用。拒絕重複別名、舊 target、空字串與混用新舊欄位。 |
| 選取 | 新增同權限 GET 子路徑 `/aliases`，用已保存的 Key 依游標分頁，只回別名與下一頁游標。首次或換 Key 可直接填管理員交付值，PUT 用待存 Key 驗證。清單用原生 select，顯示未設定、撤權及不可用狀態。 |
| 查驗 | SDK 列舉所有必要頁，防止重複游標與無限翻頁。查名片時驗同源、部署前綴、A2A 1.0 綁定。目錄僅證明可見性。發布方提供用途及 Schema，隔離試送核對 capability、節點路由及回條。 |
| 輪替 | 僅傳 projectKey 與選用 keyExpiresAt 時保留別名。更換範圍須新 Key。密文 AAD 沿用 Workspace、科基範圍與 Key 版本。輪替使快取失效，舊健康結果不得覆蓋新版本。 |
| 競爭與失敗 | 外部驗證在交易外完成，寫入時鎖定工作區並比較原設定版本與未結算工作。無法證明同譜系時，有在途工作即禁止換 Key。變更別名或範圍也需排空。格式錯誤 400、非管理員 403、別名不可見 404、衝突 409、憑證或服務不可用 503。驗證失敗保留原設定。 |

設定儲存後，新工作才可取用該用途。無有效設定回 `gateway_unavailable`。部署只信任管理端提供的 HTTPS 根網址，保留子路徑，停用轉址。僅隔離測試明確允許 loopback HTTP。

## 3. 持久化與歸屬

| 資料 | 目標變更與不變條件 |
| --- | --- |
| workspace_gateway_configs | 以 author_alias、external_alias、browser_alias 取代目標型別與 ID。新增設定修訂號供並行寫入與快取失效。遷移後三欄皆空，Key 版本及密文不變。 |
| gateway_author_dispatches | 每 Run 一筆。保存範圍、本機 actor 或 token 二擇一、用途、別名、設定與 Key 版本、message_id、送件原文位元組、摘要、context_id、task_id。先提交再送網路請求。JSONB 可用於查詢，不能取代需原樣重送的位元組。 |
| 指派與回條 | 以 Run、科基 attempt、租約版本與本機 host attempt 建立對應。保存 node、實際 Agent、服務主體、回收時間、結果與成果清單摘要。舊 attempt 僅存證，不得覆寫新租約。 |
| gateway_browser_reservations、gateway_tool_calls | 原有 session、call 去重鍵加上範圍及主體綁定，保留租約版號、核銷狀態和退避時間。核銷與工具執行分別記錄。 |

歷史資料保留原有可追溯資訊，將淘汰欄位轉入唯讀稽核快照。已結算的歷史列可無新版別名，不得被新排程撈取。新任務對非空的科基範圍、別名、task ID 組合建立唯一約束，拒絕跨 Run 重綁。

使用者操作依登入狀態重驗 Workspace、成員或 Token、操作權、對話與 Run。只用本機紀錄取回別名和 task ID。背景對帳依固定快照進行，權限撤銷後仍可停止與回收，禁止新增工具及交付資料。服務主體不等於本機 actor 或 Key ID。設定時先以 SDK 驗證並保存預期服務主體與譜系。每次以節點指派或租約回覆核對此綁定與已受理工作的關聯，後續要求主體一致。未取得可信資料前禁止以輸入中的 run_id 單獨認領。

## 4. 送件、重啟與回收

```mermaid
sequenceDiagram
    participant H as Whippet
    participant D as PostgreSQL
    participant S as SDK 與科基
    participant N as 節點與 Worker
    H->>D: 鎖定 Run 並保存別名、messageId 和原文
    H->>S: SendMessage 要求立即回傳
    opt 回覆遺失且無 task ID
        H->>D: 記錄結果未知與下次查核時間
        H->>S: 同主體、同別名、同 ID、同原文重送
    end
    S-->>H: 取得或找回 Task 與狀態
    H->>D: 唯一綁定 task ID，重啟後只查原任務
    N->>H: 節點提供 Assignment
    H->>D: 核對主體、用途、租約與本機授權
    H->>N: 有效時啟動一次
    N-->>H: 成果清單與回收證據
    H->>D: 固定成果摘要與回條
    H->>N: 以相同租約和回條完成回報
    N->>S: 節點 finish
    H->>S: GetTask 核對終態及 Artifact
    H->>D: 比對證據並原子結算
```

指派可能先於送件回覆到達。此時保留待對帳狀態，先找回原 task ID，核對後再交付。群組改派時透過節點指派確認新 attempt，先回收舊工作，重驗能力、Skill、模型與快照，不依 A2A Task 推測成員。

採背景輪詢。單次呼叫關閉 SDK 自動重試，沿用 Server 持久化退避，避免兩層重送。用條件更新取得本次送件資格，工作程序重啟後按到期時間分批接續。429 尊重 Retry-After，網路錯誤與暫時性 5xx 採有上限的指數退避及抖動。超出現行重試預算且無法確認結果時轉人工對帳，不賦予新 ID。憑證失效暫停該版本並顯示健康錯誤。日誌限關聯 ID、狀態、錯誤碼、耗時與重試次數。

## 5. 終態判定

```mermaid
flowchart TD
    A[讀取原任務] --> B{科基狀態}
    B -->|排隊或執行中| C{有停止要求嗎}
    C -->|有| D[取消並等待終態]
    C -->|無| E[退避後再查]
    D --> E
    E --> A
    B -->|需補件或授權| F[停止新操作並要求取消]
    F --> D
    B -->|失敗、拒絕或取消| G[保存原因與終態]
    B -->|已完成| H{回條與本機證據一致嗎}
    H -->|否| I[隔離異常並對帳]
    H -->|是| J[記錄成功候選]
    G --> K{已確認回收與必要證據嗎}
    J --> K
    K -->|否| I
    K -->|是| L[結算一次並釋放名額]
```

- 送件前取消可直接終止未送出的預約。已開始送件但結果不明，先找回任務再取消。取消回覆遺失先查狀態，避免無限重送。遠端取消即使已有成功產物仍記取消。完成與本機取消競爭時保存兩方時間與結果，停止後續自動步驟並對帳。
- 已完成須比對唯一成果回條、Run、host attempt、證據摘要及 Worker 成功紀錄。首次送件就得到終態也走同一判定。缺少本機執行證據不可直接採信。未啟動 Worker 的拒絕，以確定未啟動及無租約作回收證據。
- 分開監測未綁定 task、最老未結算時間、待回收數、租約續期失敗及回條不符。以同一 Run 追查對帳，不能手動改成功或跳過發佈驗證。
