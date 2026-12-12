# QA 測試流程系統設計

[需求 R1–R8](../requirements/qa-workflow/spec.md) · [現行架構](design.md) · [任務分工](../tracking/delegation.md#qa-測試流程與執行可靠性)

以下為開工設計。欄位與路徑是預定的契約差異，尚未上線。W1-01 同次修改 Web、HTTP、測試工具、fixture 與現行契約。

## 一、領域邊界

```mermaid
sequenceDiagram
    participant QA as QA 與 Web
    participant A as Server 訊息受理
    participant P as 計畫與執行
    participant C as Corgi
    participant W as Manager 與 Worker
    QA->>A: 帶請求識別碼送出訊息
    A->>A: 授權、去重、提交受理紀錄
    A-->>QA: 202 與查詢位置
    A->>W: 既有意圖判定（交易外）
    alt 需澄清、相似或拒絕
        A-->>QA: 查詢取得結果，不派工
    else 放行
        A->>P: 再驗權限和版本，建立唯一訊息與 Run
        P->>C: 依 Workspace 目標規劃
        C->>W: 受管任務經 Whippet 節點交付
        W-->>P: 候選計畫與回收收據
        QA->>P: 確認計畫版本
        P->>P: 逐步產稿、驗證、組合、摘要
        P-->>QA: 候選、同版本報告與發佈資格
        QA->>P: 確認整批發佈
        P->>P: 同一交易保存不可變版本
    end
```

圖中省略節點轉接細節。Server 的 `author` 管理受理與意圖，`plan` 依既有 `ProgressWork / ProgressPlan / RunRecovery` 推進，`run` 管理容量、attempt、報告與回收，`corgi` 管理遠端對帳，`testcase` 管理草稿和發佈。組裝留在 `server/assembly`，HTTP 層不碰 SQL。既有 Manager 意圖判定只做分類，受管撰稿與撰稿後驗證維持 Corgi 單軌。正式 Run、retest、inspection、登入驗證保留本地佇列。

## 二、非同步訊息契約

目前 `POST /api/tests/{id}/messages` 可能直接回相似案例或 Run，Workspace 訪談也同步等待意圖。Web 12 秒、Manager 意圖上限 15 秒。改成先受理再分類，不能只延長前端等待。

| 操作 | 預定行為 |
| --- | --- |
| 上述 Test POST 與 `POST /api/workspaces/{id}/messages` | 必填 `Idempotency-Key` UUID。保留原 body，測試含 editingSessionId、revision、content，訪談含 revision、contextRevision、content。新受理回 202、Location 和收據。 |
| `GET /api/workspaces/{wid}/message-requests/{key}` | 用送出前已知的 key 查自己的收據。相同身分、Workspace 與目標存取權缺一不可。404 不揭露其他人是否存在。 |
| `POST /api/workspaces/{wid}/message-requests/{key}/cancel` | 未派工以條件更新取消，傳回 200 最新收據。若已綁 Run，改走原 Run 取消服務，回 202 等回收。終態重送回現況。 |
| 既有聊天讀取端 | 加入本人尚在處理或最近一筆未顯示結果的收據，依 key 合併。重新登入可恢復，不依賴前端暫存。 |

收據範例，省略非必要欄位。

```json
{
  "requestId": "8cc50265-6bdd-442c-b9ef-c089d4ae6d35",
  "state": "accepted",
  "sequence": 1,
  "conversationId": null,
  "runId": null,
  "reasonCode": null,
  "actions": ["cancel"]
}
```

- requestId 即該 key。狀態由 `accepted → classifying → dispatched` 或 `needs_input / similar / rejected / failed / cancelled` 結束。dispatched 表示已綁 Run，後續進度由 Run 提供。similar 附原受限的 similarTest，開啟時重驗權限。新的回答是新請求，保留前次關聯。
- 格式錯誤 400、未登入 401、禁止操作 403 或隱藏資源 404、版本衝突或同鍵異文 409、治理限流 429 搭配 Retry-After。缺少可用路由在本地檢查時回 503 gateway_unavailable，不呼叫意圖。受理後才發現的錯誤寫入收據。可重試訊息提供 reasonCode、使用者說明與追蹤 ID，不放供應商回覆。
- 同身分、同 Workspace、同鍵且正規化請求相同，先驗存取權再回原收據，處理中 202，已決定 200。不因目前 revision 已前進而再建一次。相同內容但不同鍵視為新意圖，仍受作用中請求與 Run 互斥限制。
- Web 送出前保存 key 與資源 ID，不在瀏覽器持久保存訊息或機密。網路結果未知先 GET，再以**原鍵、原內容**重送，不能自動換鍵。重整後找不到紀錄又缺原文時提示人工確認。前景每 1、2、4、5 秒查詢，遵守 Retry-After，背景暫停，回到前景立即同步。過期 sequence 不覆寫較新狀態。

## 三、資料與競態

以現有 PostgreSQL 單一 V1 baseline 建立下列資料。先在隔離空庫做 Flyway 與同源建置。已套用舊 V1 的 Lab 不直接覆寫 checksum，依[部署手冊](../requirements/qa-workflow/operations.md)切換獨立新庫。

| 資料 | 最小欄位與限制 |
| --- | --- |
| message_requests | workspace_id、actor_id、request_id 複合唯一，target_kind/id、editing_session_id、revision/context_revision、payload_hash、受限內容或引用、state、sequence、claim_generation、claim_until、next_check_at、conversation_id、run_id、reason_code、timestamps。run_id 非空唯一。 |
| 活躍請求 | 依 Workspace 訪談或測試編輯週期設部分唯一索引，僅涵蓋 accepted、classifying。用同一領域鎖檢查未終止 author Run，不讓兩個分頁同時建立。待辦索引按 next_check_at、request_id 排序。 |
| 後續操作 | 以現有 Plan、Stage、驗證 Run 與摘要綁定為主。新增唯一操作紀錄，鍵含操作種類、目標、來源 Run、快照雜湊及重試序號，附發起者、原因、子 Run 與時間。相同來源只能有一筆進行中的同類操作。 |

1. 授權、機密檢查、輸入大小與本地路由檢查後，在短交易保存請求和快照版本。hash 包含方法、路徑、完整已驗證欄位，不自行裁切使用者內容。收據與冪等指紋隨所屬資產保留；原文依對話存取規則保護，轉入正式訊息後移除暫存副本，拒絕或取消即清除原文。
2. 背景工作以 `FOR UPDATE SKIP LOCKED` 短交易取得 claim，預設租期 30 秒，分類上限 15 秒。網路 I/O 全在交易外。到期僅重取未建立 Run 的工作，舊 generation 不能寫回。分類重試最多一次且記帳，結果不明又無法查證用量時停止並顯示恢復選項。
3. 寫回時重驗 actor、角色、範圍、Project、會話、版本與取消狀態。按領域既有鎖序鎖目標再鎖收據。允許時在同一交易寫訊息、建立 Run、保存派工快照與收據關聯。commit 後喚醒排程，漏通知由掃描補齊。取消與派工競爭由這筆交易分勝負。意圖拒絕、相似或待澄清不建立 author Run。
4. 平台只保證單次狀態提交。跨服務以既有冪等鍵、task ID、lease version、attempt ID 對帳。無法證實是否產生外部效果時禁止盲目重送。資料不足、缺回收或未完成取消都不釋放容量。

## 四、復原決策

前端從 Server 取得 phase、sequence、reasonCode、actions、lastProgressAt、相關 ID 與可顯示的證據。phase 是既有紀錄的投影，不能用來直接設定 Run 狀態。操作送出後重新授權，檢查來源與版本，過期回 409 並重新整理。

| 證據 | 允許的下一步 | 禁止 |
| --- | --- | --- |
| 尚未派送或遠端明確 not_sent | 依原鍵退避重送，最多 2 次，預設 1、2 秒加抖動，供應商要求更久時從其規定 | 401/403 自動重試、無限重試 |
| 遠端在途、網路斷線、收據或報告未齊 | 查原 task、查 Manager journal、取回同 attempt 產物。沿用現有 collecting 與對帳退避。超過 60 秒顯示延遲和追蹤 ID，仍持續對帳 | 新建 Worker、僅靠心跳宣告成功 |
| 逾期取消且已回收，候選完整 | 保留原失敗。顯示可能副作用，由 QA 明確要求同快照重新驗證，產生新 Run | 把已取消 Run 改成功、重跑前置步驟 |
| 使用者取消、要求停止或撤權 | 取消後續、等待回收。使用者日後另行明確開啟工作，撤權須重新授權 | 自動續跑、用舊許可執行 |
| 原因未知、外部寫入結果不明 | 顯示最後完成步驟與可能影響，先確認外部狀態、回收及人工決策 | 把未知當成未執行 |
| 定位失敗 | 可證明原斷言、順序、範圍與副作用不變時，限一次候選修復及重新驗證；缺少結構化證據預設人工處理 | 移除檢查、改值、跳步、擴大站點 |
| 業務斷言不符 | 呈現預期、實際、截圖與報告，保存失敗；需求修改另建 revision | 自動改預期、僅重跑到綠燈 |
| 模型輸出格式無效 | 同一輪附最小欄位錯誤，剩餘預算內只修正一次，關閉工具並重新驗 schema、機密與來源 | 重播工具、套用部分 JSON、補造證據 |

新增 `POST /api/plans/{id}/stages/{stageId}/revalidate`，帶 Idempotency-Key、planRevision、sourceValidationRunId、candidateVersionId、confirmed。只處理系統中斷且具完整可用候選的模組驗證。整體中斷用同語義的 `POST /api/plans/{id}/revalidate`，以 bundleHash 取代 candidateVersionId。回 202 和新 Run，重放回原綁定。驗證角色、原計畫、來源終態、全數回收、目標與內容快照未變，鎖定後清除失效摘要關聯，保存舊證據。回收不全或無法區分取消原因時拒絕。原有 retry（重新產稿）、continue（沿剩餘額度續接）和 split 保持各自語義。

## 五、自動摘要與發佈

- Plan 確認交易凍結步驟、使用者預期、版本及範圍。在 `ProgressPlan` 與復原掃描中共用同一判定，只有所有必要 Stage ready、整體 revision 驗證成功、報告可讀、Worker 已回收、授權與預算有效時才排摘要。只執行單步的選擇不得被背景工作擴大。
- 自動與手動 POST summary 共享同一操作鍵，包含 planRevision、validationRunId、候選集合雜湊、上下文及 bundle。併發只建立一筆，程序重啟補漏。摘要失敗可單獨重試，不重跑網站。重試受原總預算約束，缺用量收據不能增加額度。
- 編輯、撤權、目標、設定、候選、腳本或 Worker 映像異動，依驗證快照失效規則重新確認。舊摘要即使晚到也不能放行。發佈交易重新核對最新綁定、證據、摘要、必要客製報告決策及人工確認。全部寫入或全部回滾，雙擊與回覆遺失重查同一批版本。禁止在 Agent 工具或 MCP 暴露確認權限。
- 結構化紀錄 request、workspace、plan、run、task、attempt、reason、狀態時間與重試次數。追蹤受理延遲、等待、租約過期、對帳耗時、重試與重複攔截。不得記錄明文憑證、完整提示、敏感頁面或模型原始回覆。

## 六、畫面狀態與相依契約

W1-02 在既有編輯週期與 Plan 讀取回覆加入 workflow 投影。W1-01 的訊息收據只反映單次提交，進入 dispatched 後以編輯週期投影為準。Workspace 訪談沿用該收據加原有訪談狀態。回覆須附適用目標、editingSessionId、revision、contextRevision、planRevision（適用時）及 sequence。sequence 在同一目標內單調遞增，客戶端不同目標不得交叉比較。跨表讀取用同一資料庫快照。

| phase | 可回傳的 actions | 判定 |
| --- | --- | --- |
| preparing、running | cancel、view_progress | 有未完成的分類、規劃、製作、驗證或摘要 |
| awaiting_input | reply、open_similar | 缺資訊，或有可選的相似案例 |
| awaiting_confirmation | confirm_plan、edit_plan | 有可檢視且與目前版本一致的計畫 |
| reconciling | refresh、view_evidence | 取消中、回收未完成、遠端結果不明或證據未齊 |
| blocked | revalidate、retry_author、continue、retry_summary、view_difference | 逐項計算資格，允許空集合，不得一次無條件開放 |
| ready_to_publish | review、publish | 完整證據且有權限，發佈另需當次人工確認 |
| published | run_version、edit | 已固定的正式版本，另行執行 |

同時有正式版與新草稿時分開呈現。後端優先處理權限、取消或待對帳，再判斷可執行工作、輸入需求和發佈資格。進度來源是實際完成的階段數和事件時間。reasonCode 至少區分意圖拒絕、供應商限流、格式不合、預算不足、站點不可達、斷言不符、使用者取消、租約逾期、結果未知、缺少報告及版本過期。保留原始領域碼供受權診斷，Web 只顯示對應的可操作說明。新舊頁籤碰到不認識的狀態時停用寫入，要求重新載入。

W1-01 先列出與測試所有受影響的 Web、CLI、smoke、黃金題、客製報告與 MCP 接點。HTTP 消費端改用收據取回 Run 或相似結果；共用領域服務的 MCP 呼叫保留原協定與授權，不能委派給 Web 身分。變動跨服務訊息時一併更新契約範例及收發兩端，發版時排空舊請求並以同一來源切換。不得留雙軌。
