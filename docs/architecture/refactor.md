# 系統改善架構與流程

[規格](../requirements/refactor/spec.md) · [現行架構](design.md) · [Corgi 消費端](corgi-consumer-sdk.md) · [驗收](../requirements/refactor/acceptance.md)

沿用 Go Server、Manager、PostgreSQL、Node Worker 與 React。圖中 RF-01 至 06 為預計調整位置，RF-07、08 的正式環境先維持現有行為。

## 1. 機密判斷與輸出保護

```mermaid
flowchart TD
    A[內建、Vercel、Pi] --> B[Worker 共用敏感輸出判斷]
    B -->|命中| C[原呼叫端拒絕並記錄既有診斷]
    B -->|通過| D[受管工作結果]
    D --> E[Manager 日誌與產物處理]
    F[單次 Attempt 的編碼替換規則] --> E
    E -->|通過既有檢查| G[Server 授權與結果檢查]
    E -->|無法認證| X[拒絕相關產物]
    M[MCP 互動與接單] --> G
    G -->|符合各入口規則| H[既有驗證與人工發佈流程]
```

- **Manager** 的 secretReplacer 保留原排序，呼叫 secretPairs 產生原文、JSON、Query、Path 替換配對。附件改名配對仍排在機密配對之前。保持圖像由瀏覽器端遮罩，保留 Module 原始格式驗證及報告統計。沒有跨 Attempt 的替換器。
- **Worker** 只抽出回傳布林的判斷，未提供 secrets 時不呼叫 clean。維持先清理再序列化比較，禁止把原文加入錯誤。tool_failed、sensitive_output、invalid_response 和 checkpoint 診斷由原分支處理。
- **Server** 獨立檢查外部結果。MCP 互動和接單分開測試，不假設會經過本機 Worker。圖中省略一般授權拒絕及未提交候選稿的分支。

## 2. 歷史查詢與畫面索引

```mermaid
flowchart LR
    A[測試歷程請求] --> B{Server 解析查詢}
    B -->|摘要| C[游標分頁或指定 ID]
    B -->|無摘要參數| D[相容的完整 Run 清單]
    C --> E[useRunHistory 合併新舊狀態]
    E --> F[可見 Run 依 ID 建索引]
    F --> G[對話訊息及續接驗證]
    D --> H[既有完整查詢呼叫端]
```

保留 testId、編輯範圍、權限與狀態防倒退判斷。若歷程內部 Map 包含不可見項目，就從 ConversationPanel 收到的 runs 建唯讀索引，依陣列順序只放入首次出現的 ID。資料更替才重建。保留原始排序供最新狀態及時間線使用。M 則訊息、N 筆 Run 的預期查找成本從 O(M×N) 降為 O(M+N)，額外空間最多 O(N)。

RF-06 保留 api.ts 作組裝入口。領域模組依賴共用傳輸與解析工具，由組裝入口注入現有 request。工具不得反向匯入組裝入口。先移出歷程，再逐一處理工作區與 Agent 操作，保留原型別來源。RF-08 在隔離呼叫端記錄耗時、筆數和大小，避免在正式回應另做一次序列化。

## 3. 子案狀態讀取與失效

```mermaid
sequenceDiagram
    participant U as 工作區畫面
    participant P as 子案讀取控制
    participant S as Whippet Server
    U->>P: 啟用工作區 A
    P->>S: GET A，綁定讀取代號
    U->>P: 切換至 B
    P->>P: 取消 A，清除舊資料並更新代號
    P->>S: GET B
    S-->>P: A 的延遲回應
    P->>P: 丟棄過期結果與錯誤
    S-->>P: B 的狀態
    P-->>U: 僅套用 B 的結果
    opt 建立中且頁面可見
        P->>P: 完成後等待 5 秒
        P->>S: 再讀 B
    end
```

代號包含工作區及遞增世代，能分辨 A → B → A。啟用、refreshKey 改變或重新可見時重讀一次。中止舊 GET 並清除計時器，成功、失敗與 finally 均核對代號。建立中遇暫時錯誤保留最近狀態、顯示錯誤並依原間隔再試。無權限時清空並停止。未取得初始狀態時提供手動重試。

封存或手動同步前使舊 GET 失效。寫入期間停輪詢，寫入完成後僅更新原工作區當前世代。結果不明先重讀，不自動重送寫入。切區不代表伺服器已撤銷寫入。即時媒體與心跳維持獨立。

## 4. Corgi 派工與中斷復原

```mermaid
flowchart TD
    A[準備 Attempt 並固定 messageId] --> B[重驗權限並持久化送件意圖]
    B -->|允許| C[A2A 送件]
    C -->|取得 taskId| D[保存識別並查詢原任務]
    C -->|明確 429| E[依 retryAt 延後]
    E -->|相同 messageId| B
    C -->|送出結果不明且無 taskId| F[對帳，禁止盲目重送]
    D -->|完成| G[核對 receipt、角色與權限]
    G -->|通過且未取消| H[交易內採認一次]
    D -->|取消或撤權| I[保存意圖並取消，拒絕晚到成功]
    G -->|核對失敗| J[不採認]
```

RF-04 保留 Dispatcher 入口及 Tick 的逾時、取消、新派送、查詢、復原順序。分檔依 prepare、send、observe、settle、recovery 分組，交易由原方法持有。送件前拒絕不呼叫 Gateway。重啟先檢查已持久化的階段、期限與識別，僅確定未送或契約允許重試時才重新派送。詳見 [v2 契約](../../contracts/corgi-consumer-sdk-v2.md)。

### RF-07 的條件式試驗

目前上一輪 Tick 返回後再等 2 秒。新派送每批至多 10 筆，預設單次送件逾時 60 秒。只有 R07 重現阻塞才在隔離環境比較下列方案。

1. 優先排程逾時、取消和到期查詢，將新派送交給有上限的執行池。首輪比較 1、2、4 個送件名額，控制工作保留獨立執行機會，不讓等待名額卡住控制迴圈。
2. 以工作區輪替選取待派工作，同區保持 queue_seq 順序。容量不足留在原佇列。排程器只傳 ID，取得名額後重讀權限、期限與取消狀態。
3. 以資料庫交易核對 Attempt 及原狀態，只有成功取得送件權的執行者可呼叫遠端。網路等待不持有交易。觀察、取消、逾時與完成競爭時重讀最新狀態再結算。不得僅以程序記憶體防止雙實例重送。
4. 關閉時停止領件，取消並等待進行中工作。未確定遠端結果者保留對帳，不能當成未送出。若既有資料無法安全辨認送件權，停止試驗並提出契約或資料設計差異。
