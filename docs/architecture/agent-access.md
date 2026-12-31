# Agent 接入與委派執行架構

[English](../en/architecture/agent-access.md) | 繁體中文

[需求](../requirements/agent-access/spec.md) · [介面與錯誤](../../contracts/agent-access-v1.md) · [Corgi 核對](../requirements/agent-access/corgi.md) · [任務](../requirements/agent-access/tickets/README.md)

本頁為目標設計。保留 Go 模組化 Server、PostgreSQL 佇列、Go Manager、Node Worker、TypeScript Bridge 與 React。新邊界先實作在 Server 內，不引入額外排程服務。下列命名、期限及資料表為開工預設，若實測需修改，由共同契約 owner 同步修訂。

## 1. 控制與執行邊界

```mermaid
flowchart LR
    subgraph platform[Whippet 平台]
      U[Web 與 MCP 互動] -->|使用者或工作區 Token| S[Server 授權與調度]
      S -->|快照與收據| P[(PostgreSQL)]
      S -->|報告與附件| F[(附件儲存)]
    end
    subgraph runtime[執行環境]
      M[Manager 與 Worker] -->|主動 WSS 連線| S
      B[外部 Bridge] -->|主動 HTTPS 領件及回報| S
    end
    S -->|核准的模型請求| L[OpenAI 相容服務]
    S -->|官方 SDK| C[Corgi 子案]
    B -->|本機呼叫| A[A2A 或 CLI 宿主]
```

箭頭表示誰發起連線。Server 只回覆已驗證的 Bridge 請求。Corgi 消費端、Corgi 執行節點和 Whippet 的執行個體分別授權。純模型結果不能宣告自己是可信節點。瀏覽器在獲選的執行環境內連受測網站。

| 邊界 | 原始碼落點與責任 |
| --- | --- |
| 管理與路由 | 建議新增 internal/agentaccess，管理來源、預設、指派、授權、探測及路由。httpapi 做身分與格式檢查，server/assembly 組裝 |
| 任務 | author/service.go、message_requests.go、workspace_interviews.go、plan、testcase 先綁操作與角色，經共用入口受理。run 負責容量、狀態、回收及結果。消除 corgi/gateway_routing.go 以缺值猜引擎的行為 |
| 受管 | run/assignment_store.go 只按明確執行路徑領件。browser/service.go、leases.go 管理本地席位。Manager 主動連線，Worker 共用既有意圖、範圍、工具與輸出解析 |
| 直連 | Worker 的 author/main.ts 改依核准傳輸快照選用模型通道。沿用 gateway-transport.ts 的轉換邏輯，Manager 轉送綁 attempt 的請求，Server 注入供應商驗證、執行額度與回應檢查 |
| 外部 | mcp/task.go、author/external_claim_store.go 以本地租約核對，移除必須存在 gateway_author_dispatches 的 SQL 條件。一般 MCP Token、配對憑證與單次租約不能互換 |
| Corgi | internal/corgi 封裝官方 Go SDK。節點身分和資源載入回報維持獨立。禁止將本地 actor 當成遠端 principal |
| 證據 | run 收件、附件儲存與報告讀權共用。testcase、plan、author 依 evidence ID 核對發佈資格，外部接單不直接寫版本 |

## 2. 來源與執行位置分開決定

```mermaid
flowchart TD
    In[受理操作] --> Role{操作需要 Agent 嗎}
    Role -->|是| Route[固定角色與來源版本]
    Role -->|否| Stage[查本階段執行政策]
    Route --> Stage
    Stage -->|純文字或規劃| Text[只准核准的模型與工具]
    Stage -->|受管| Local[取得 Manager 席位]
    Stage -->|委派| Gate{個體、站台、目錄與授權均有效}
    Gate -->|是| Remote[取得指定執行個體租約]
    Gate -->|否| Stop[說明原因並停止]
```

一般 Run 固定已發佈 bundle。受管 Run 不取模型配給，委派 Run 綁定該工作區 QA 執行個體。設定訪談及登入驗證採設定角色，其餘撰稿、修復、Module、Use Case、正式驗證與 Run 採 QA 的執行政策。純撰稿、遠端撰稿加受管瀏覽器、遠端撰稿加當地瀏覽器分別核算。遠端使用 Whippet 瀏覽器時另外租用受管席位，不把 Bridge 的連線數當作 Manager 容量。

受理交易鎖定工作區及相關 revision，重驗本人或 Token、來源、角色、Skill、網站、帳號、預算和目標版本。寫入 Run、路由快照與待送事件後提交。未完成新建工作區的站台確認前只可文字訪談。交易外由唯一領件者送件。每次工具、秘密、提交與發佈沿用固定上限並重驗當前權限，政策放寬不擴大執行中的工作。改預設只影響新工作區，改指派只影響新任務，撤權使原工作停止。

## 3. 持久化與一致性

沿用既有 workspaces、runs、attempt、external_author_claims、附件、使用者及成員資料。下表為邏輯資料模型，能以既有欄位承載的部分不得建立第二份事實來源。所有工作區外鍵以 workspace_id 限定，關聯欄位建立索引。敏感值只存加密參照，所有時間用資料庫 UTC 時鐘。

| 關係 | 關鍵資料與不變條件 |
| --- | --- |
| agent_sources / source_versions | scope、owner_workspace、kind、enabled、revision、endpoint、protocol、model、credential_ref、policy。共用來源 owner 為空。版本不可覆寫，密鑰輪替分開記錄 |
| source_grants / role_defaults / role_assignments | 授權綁來源、工作區及角色。全站每角色一項預設，每工作區每角色至多一項當前指派。以 expectedRevision 防覆蓋 |
| agent_instances / pairing_codes | 來源、instance、公開驗證材料、憑證世代、能力摘要、容量、last_seen、撤銷時間。配對碼只存摘要，交易鎖定一次兌換 |
| execution_policies / probes | workspace、instance、環境摘要、目錄配置、站台範圍版、階段、帳號授權版、登入模式、複驗要求。探測另含 challenge、結果與到期時間，禁止跨環境沿用 |
| corgi_links | 每工作區一列，來源 Client、母案、externalProjectId、原始建立資料與冪等鍵、正式子案、狀態及 revision。母案與外部 ID 唯一，正式子案不可綁兩工作區 |
| dispatches / attempts | run 唯一路由快照、請求摘要、傳輸狀態、子案別名與遠端 ID。每 Run 最多一個有效 attempt，租約世代遞增。以部分唯一索引與行鎖防搶單 |
| delivery_receipts / audit | 依已驗證主體、工作區、動作、冪等鍵唯一，保存請求摘要、結果參照與錯誤。記錄配對、權限、檢查、帳密交付、工具、取消、採認與發佈，不記秘密 |
| execution_evidence | 每次正式 attempt 一個終態證據清單，保存腳本、bundle、角色與環境摘要、附件雜湊、驗證結論及失效原因。保留不通過紀錄 |

V1 直接建立上述最終形狀。移除對 dev-workspace-admin 與 dev-qa 的無條件外鍵寫入，測試身分由隔離 fixture 提供。後續結構由新版遷移追加。Server 啟動與健康檢查逐版核對成功紀錄及建置 checksum。禁止自動 repair 或 clean。

## 4. Bridge 配對、探測與接單

```mermaid
sequenceDiagram
    actor Admin as 管理員
    participant S as Whippet
    participant B as 外部 Bridge
    participant E as 執行宿主
    Admin->>S: 選來源、工作區與角色，簽發配對碼
    B->>S: 兌換一次性碼並綁定個體
    S-->>B: 專屬憑證與可用範圍
    B->>S: 報到、版本、技能與容量
    S-->>B: 發送探測挑戰與核准範圍
    B->>E: 啟動瀏覽器、檢查目錄與站台
    B->>S: 回傳挑戰結果及環境摘要
    B->>S: 領取指派工作
    alt 符合授權且有容量
        S-->>B: 限時租約及固定任務
        B->>E: 執行本機 CLI 或呼叫 A2A
        B->>S: 心跳、提交結果與回收確認
    else 無可領任務
        S-->>B: 等待或拒絕原因
    end
```

Bridge 保存私有 journal，先持久化 requestId、attempt、遠端 task/context 與未送達的提交，再發請求。重啟只恢復對帳及同內容提交。A2A 以宿主端核准的 Agent Card、路徑及憑證建立連線，將任務、取消、終態與附件映射回原租約。CLI 只允許安裝時登記的執行檔與固定參數模板，以 stdin 傳結構化工作，禁止將模型輸出組成 shell。MCP 互動沿用原有工作區 Token 路徑。

## 5. 子案初始化

```mermaid
sequenceDiagram
    participant W as Whippet
    participant G as Corgi SDK 與 Gateway
    actor A as Corgi 管理員
    W->>G: ListAgents 母案與 FetchJWKS
    A->>G: 發布角色別名並授予子案建立權
    W->>W: 首次指派寫入工作區建立意圖
    W->>G: CreateSubproject 原始冪等鍵
    alt 回應遺失
        W->>G: 依母案與 externalProjectId 精查
    end
    G-->>W: 正式子案 ID 和待配置狀態
    A->>G: 預覽、配置當地 Agent 並啟用
    W->>G: GetSubproject 與 ListAgents
    G-->>W: 子案狀態與別名可用性
    W->>G: Rudy Resolve 後 Send 固定 messageId
    G-->>W: taskId 與狀態
    W->>G: 回應遺失時以原 messageId Recover
    W->>G: 依 taskId Get 或 Cancel
    W->>W: 完成時驗證 receipt/v1
```

## 6. 中斷與回收

```mermaid
stateDiagram-v2
    [*] --> Queued
    Queued --> Leased: 原子領件
    Queued --> Cancelled: 未派送取消或逾期
    Leased --> Running: 確認開始
    Leased --> Reconciling: 回應未知
    Running --> Collecting: 收到終態
    Running --> Cancelling: 撤權或取消
    Running --> Reconciling: 斷線或心跳逾期
    Cancelling --> Collecting: 已停止
    Cancelling --> Reconciling: 狀態未知
    Reconciling --> Running: 原租約仍有效且無取消
    Reconciling --> Collecting: 已核對原終態或終止
    Collecting --> Closed: 證據結算與回收
    Closed --> [*]
    Cancelled --> [*]
```

上圖是派工狀態，沿用 Run 對外狀態並另存 phase。Closed 分 succeeded、failed、cancelled、timed_out。取消先寫意圖，之後到達的成功不能推翻取消。未送出可取消；已送出但無回應進入對帳，禁止當成未送出。失聯隔離個體與未確認席位，停止新授權。無法證明終止時顯示人工處理，管理員核實舊程序停止或環境銷毀後記錄證據再釋放。回收收據僅能結算一次。

## 7. 正式證據採認

```mermaid
flowchart TD
    E[收取結果] --> K{本次正式驗證租約}
    K -->|否| D[一般試跑或候選稿]
    K -->|是| V{身分、版本、斷言與附件均相符}
    V -->|否| F[拒收並記錄原因]
    V -->|是| R{驗證成功}
    R -->|否| Fail[保存失敗報告]
    R -->|是| P{須受管複驗}
    P -->|是| M[以同一版本受管複驗]
    M -->|失敗| Fail
    M -->|無法執行| Hold[等待複驗，禁止發佈]
    M -->|通過| A[核對現行版本與摘要後人工發佈]
    P -->|否| A
```

正式執行前先封存候選稿及引用，核發與其摘要綁定的獨立驗證工作。不得把早先撰稿時的試跑事後升格。由執行端收集器產生報告，Whippet 解析報告並比對測試集合、實際斷言與可信執行身分。雜湊可驗內容一致，無法證實外部主機沒有偽造結果。委派採認代表管理員信任該執行個體。需獨立驗證時強制受管複驗。正式 Run 結果不能取代草稿發佈驗證。
