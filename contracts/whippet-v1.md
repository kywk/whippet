# Whippet 平台契約 v1

[English](../docs/en/contracts/whippet-v1.md) | 繁體中文

> 本檔記錄現行介面。新版 Agent 與正式證據另見[目標契約](agent-access-v1.md)。全部路由與存取條件見[路由索引](http-routes.md)。

HTTP 使用 /api，MCP 使用 Streamable HTTP /mcp，Manager WSS 使用 protocolVersion 1。JSON 欄位採 camelCase，識別碼為字串，時間採 RFC 3339。HTTP 錯誤格式為 `{error:{code,message,reason?,params?}}`。平台固定句的代碼見「訊息代碼」。每次操作重新核對角色、Workspace 及資源歸屬。

另有預設關閉的 [MCP 使用者委派入口](external-ai-v1.md) `/mcp/interactive/v1`。其工具、憑證與原有 Agent Token 分開管理。

## 訊息代碼

平台固定句同時提供中文原文與穩定代碼，用戶端可依代碼翻譯。原有欄位、HTTP 狀態與 `code` 不變，新欄位均為選填。清單在 [server-codes.json](server-codes.json)，由 Server 的 `internal/notice` 產生。代碼發佈後不改義、不重用。

| 位置 | 欄位 |
| --- | --- |
| HTTP 錯誤 | `reason` 為句子代碼，`params` 為句中已出現的值。沒有 `reason` 時可用 `code` |
| 對話訊息、部分完成 | `notices:[{code,params?,message}]`，依 `content` 或 `nextStep` 內的順序。`message` 與內文逐字相同 |
| Run、Plan | `errorCode` 對應 `error` |
| 訊息收據 | `messageCode` 對應 `message` |
| 系統狀態 | `actionCode` 對應 `action` |
| 配對與個體 | `installStepCodes` 與 `installSteps` 同序，`nameCode` 對應 `name` |

沒有代碼表示內容來自使用者、AI、外部系統或舊資料，照原文顯示。`messages.notices` 自 V4 起寫入，既有資料為 `null`。流程不得比對句子。

## 開發登入

登入頁提供四個固定身分，預選 **QA User**。

| `userId` | 登入選項 | 初始全站角色 | Workspace 初始成員角色 |
| --- | --- | --- | --- |
| `dev-admin` | Super Admin | `superadmin` | — |
| `dev-site-admin` | Site Manager | `site_admin` | — |
| `dev-workspace-admin` | Workspace Admin | `none` | `workspace_admin` |
| `dev-qa` | QA User | `none` | `qa` |

- `POST /api/dev-login` 接受 `{userId}`，回傳 `{user}` 並發送同源 HttpOnly session cookie。既有不帶 body 的開發登入請求對應 `dev-admin`。`POST /api/dev-logout` 撤銷 session，`GET /api/me` 讀取當前角色與權限。
- 啟用 `WHIPPET_ADMIN_TOKEN` 時，登入要求管理 key。共用管理 key 可登入任一固定身分，適用開發與驗收。使用該 key 的部署端 CLI 可獨立管理 Server。Web 在登入後以 session 存取 API。
- User 包含 `id`、`name`、`role`、`permissions`。全站權限欄位為 `createWorkspace`、`manageUsers`、`manageSuperAdmins`。

## Workspace 與成員

| 操作 | 權限及回應 |
| --- | --- |
| `GET /api/users?q=` | Super Admin、Site Manager。選填 `q` trim 後最多 100 UTF-8 bytes，對帳號 ID 或名稱做不分大小寫子字串比對。省略或空字串回全部，依 ID 排序。`200 {items:User[]}`。 |
| `PATCH /api/users/{userId}/role` | 僅 Super Admin，`{role:"superadmin"\|"site_admin"\|"none"}` → `200 {user}`。原路由一併收緊。交易連同操作者與目標角色鎖定名冊，任何並行異動後仍須至少有一位 `superadmin`，否則 `409 last_super_admin`。 |
| `GET /api/workspaces/{id}/members` | `200 {items:[{id,name,role}]}`，含可指派帳號，未加入者的 `role` 為 `none`。Web 以路徑中的 Workspace 及帳號名稱顯示關係。 |
| `PUT /api/workspaces/{id}/members/{userId}` | 沿用 `{role:"workspace_admin"\|"qa"\|"none"}` → `200 {member:{id,name,role}}`，`none` 刪除成員關係。提交後下一次 HTTP／報告附件讀取即套用，重查並關閉已失效的即時監看。全站角色仍保有其對應的全站權限。 |
| `GET /api/admin/workspaces?state=all` | Super Admin、Site Manager。`state=all\|active\|archiving\|archived`，預設 `all`。`200 {items:WorkspaceSummary[],nextAfter}`。 |
| `POST /api/workspaces` | 沿用 `{name?:string}` → `201 Workspace`。`{}` 或空名稱依舊使用「未命名工作區」。同一交易建立設定對話與 預設成員，`lifecycle=draft`、`management.state=active`、管理 revision 為 1。 |
| `GET /api/workspaces`、`GET /api/workspaces/{id}` | 原本的可見範圍與回應。一般清單顯示 `active` 及 `archiving`，歷史連結或直接查詢仍可用於有權讀取的 `archived`。 |
| `GET /api/admin/workspaces/{id}` | 全站管理角色。`200 ManagedWorkspace`，在同一讀取快照提供封存預覽。 |
| `PATCH /api/admin/workspaces/{id}` | 全站管理角色。`{revision,name}` → `200 ManagedWorkspace`。保存獨立的管理名稱覆寫，投影到清單及詳情的頂層 `name`。未覆寫時沿用原名稱。設定提案的 `settings.name`、範圍、登入角色、執行快照及設定 revision 照原流程處理。原 `PATCH /api/workspaces/{id}` 仍回 `405 proposal_required`。 |
| `POST /api/admin/workspaces/{id}/archive` | 全站管理角色。`{revision,mode:"drain"\|"cancel"}`。提交後 `202 ManagedWorkspace` 表示 `archiving`，已清空則 `200 ManagedWorkspace` 表示 `archived`。 |
| `POST /api/admin/workspaces/{id}/restore` | 全站管理角色。`{revision}` → `200 ManagedWorkspace`。`archived` 轉 `active`，清空三個封存欄位。`archiving` 回 `409 workspace_archiving`。 |

### 受管 Manager

Super Admin 使用 `GET /api/admin/managers` 查詢連線、最近心跳、容量、占用與 Workspace 指派。清單回傳 `{items,nextAfter}`，以 `after`、`limit` 分頁。以清單的 `id` 查詢 `GET /api/admin/managers/{id}` 可取得執行中的嘗試與瀏覽器租約。

`POST /api/admin/managers/{id}/actions/{action}` 接受目前的 `revision`。支援 `assign`、`pause_dispatch`、`resume_dispatch`、`drain_remove`。`assign` 另帶 `workspaceIds`，傳入非空陣列指定 Workspace，或傳入 `null` 指派所有使用中的 Workspace。成功回傳更新後的節點，等待排空時回 202，版本過期回 409。

## Run 與編輯週期

GET /workspaces/:id/tests 回 {items:[{id,workspaceId,name,description,publishedVersionId}]}；GET /tests/:id 回同一 Test。
POST /tests/:id/runs 回 202 {id,testId,status,createdAt}；GET /tests/:id/runs 回 {items:[Run]}；GET /runs/:id 回 Run。

每次修改前先建立或恢復編輯週期；草稿查詢不建立編輯週期。

### 編輯週期 HTTP

沿用 camelCase 與 `{error:{code,message}}`。所有 sessionId 都須核對屬於 URL 的 Test／其 Workspace；跨 Test 引用回 404。

| 介面 | 回應與規則 |
| --- | --- |
| POST /api/tests/:id/editing-session，body {} | 無活躍週期：201 `{session:EditingSession}`；已有 active：200 同一 session（即 resume），不建立 revision／Run；discarding：409。一個 endpoint 合併 start/resume。 |
| GET /api/tests/:id/editing-session | 200 `{session:EditingSession|null,workflow:Workflow|null}`，未知 Test 404。純讀取。 |
| GET /api/tests/:id/editing-sessions/:sessionId | 200 `{session:EditingSession,workflow:Workflow}`，供放棄進度／已結束週期查詢；不存在或不屬於 Test 回 404，純讀取。 |
| GET /api/tests/:id/versions/:versionId/conversation，選填 `after` | 200 `{testId,versionId,messages:[{id,role,content,notices?,createdAt}],nextCursor}`。限發佈時來源為 `ai` 且綁定封存對話的版本，依訊息順序每頁至多 40 則。`after` 使用上一頁傳回的 `nextCursor`，末頁為 `null`。未綁定或跨 Test 版本回 404。 |
| POST /api/tests/:id/editing-sessions/:sessionId/discard，body {revision,confirmed:true} | active 須核對 revision；若可立即結束回 200，等待取消／回收回 202。重複 discarding／discarded 請求冪等；不得放棄 published session。 |

EditingSession 包含所屬 Test、來源版本、對話、狀態及目前 revision。

- POST /api/workspaces/:id/tests {name,description?} → 201 Test，新測試未發佈。

- PUT /api/tests/:id/draft {revision,script} → Draft；revision 為 optimistic lock，過期回 409；實際修改時遞增，清除驗證資格。
- Draft {testId,revision,script,updatedAt,validationRunId?,validationStatus?,reportUrl?}。
- POST /api/tests/:id/draft/validate {revision} → 202 Run；固定當下腳本與 revision，修改草稿不改既有執行。
- POST /api/tests/:id/publish {revision,confirmed:true} → 201 Version。交易中核對目前 revision、對應驗證 succeeded、report.html 已存在與使用者確認；不滿足回 409 或 400。已發佈版本不可修改。
- GET /api/tests/:id/versions → {items:[Version]}；Version {id,testId,revision,script,createdAt,validationRunId}。由種子資料載入的版本沒有驗證紀錄，`validationRunId`、`summaryRunId`、`editingSessionId` 為 null。
- POST /api/tests/:id/runs 只跑目前已發佈版本；未發佈回 409。
- Run 擴充 draftRevision?、versionId?、kind:"run"|"validation"。歷史 Run 腳本與設定快照不可因編輯而改變。
- POST /api/runs/:id/cancel → Run；queued 直接 cancelled，其餘進入 cancelling；終態呼叫可冪等回傳。

## 對話、提案與背景

- Message {id,role:"user"|"assistant",content,notices?,createdAt,runId?,baseRevision?,baseScript?,appliedRevision?,proposedScript?,validationRunId?}。
### 非同步訊息

兩種 POST 都必須帶一個 UUID 格式的 `Idempotency-Key`。例如
`8cc50265-6bdd-442c-b9ef-c089d4ae6d35`。保留完整原文，限 1–16000 字。

| 入口 | JSON 範例 |
| --- | --- |
| POST /api/tests/:id/messages | `{"editingSessionId":"cb1a15fa-202e-4050-89de-b469691be708","revision":2,"content":"驗證登入"}` |
| POST /api/workspaces/:id/messages | `{"revision":1,"contextRevision":0,"content":"設定測試站台"}` |

提交後回 202，Location 為 `/api/workspaces/{wid}/message-requests/{key}`。
GET 同址回 200。僅本人有目標權限時可查，跨人、跨區或目標隱藏回 404。
同人同區同鍵同內容重送即使版本已前進也回原收據，處理中 202、已決定 200。
POST 同址加 `/cancel` 取消未派工請求回 200，已派工走 Run 取消回 202，終態回 200。
兩種 conversation（含 Test page）附本人最近的 `messageRequest`，依 requestId 合併、忽略舊 sequence。
新回答使用新鍵，previousRequestId 指向本人同一對話的前一筆。requestId 亦為追蹤碼。

以下依序是受理、分類、派工及其他結果的範例，首筆以外只列變動欄位。dispatched 後以 runId 查 Run。
similar 沿用原有決策流程，開啟案例時重新驗權。needs_input、similar、rejected、failed、cancelled 都不派工。

```jsonl
{"requestId":"8cc50265-6bdd-442c-b9ef-c089d4ae6d35","state":"accepted","sequence":1,"conversationId":null,"runId":null,"reasonCode":null,"actions":["cancel"]}
{"state":"classifying","sequence":2,"actions":["cancel"]}
{"state":"dispatched","sequence":3,"conversationId":"72a74522-5885-4813-afaf-874618586fd7","runId":"6cf7895c-efa9-4e36-b38d-03e0ad93269a","actions":[]}
{"state":"needs_input","sequence":3,"reasonCode":"author_clarification_required","message":"請補充頁面、操作或預期結果。","actions":["reply"]}
{"state":"cancelled","sequence":3,"actions":[]}
{"state":"similar","sequence":3,"conversationId":"72a74522-5885-4813-afaf-874618586fd7","actions":["edit","continue"],"similarTest":{"id":"1e97f4b1-8901-44ac-ad93-940ac90f4376","testId":"bc5f56e3-39fe-4250-a52e-bc26a3897df1","name":"登入","content":"驗證登入","createdAt":"2026-12-12T00:00:00Z"}}
{"state":"rejected","sequence":3,"reasonCode":"author_off_topic","message":"請描述要驗證的測試行為。","actions":["reply"]}
{"state":"failed","sequence":3,"reasonCode":"author_policy_unavailable","message":"無法確認分類結果，請檢查後再送出。","actions":["review"]}
```

格式錯誤 400、未登入 401、無權 403 或 404、同鍵異文／版本或作用中工作衝突 409、治理限流 429 搭配 Retry-After。缺少路由不呼叫分類，回 503
`{"error":{"code":"gateway_unavailable","message":"Agent Gateway 暫時無法執行這項工作。"}}`。
已知未送至 Manager 時最多重試一次。無法確認分類用量時停止，自行確認後以新請求繼續。
Web 收不到 POST 回覆時先查，查無收據才以原鍵原文重送，前景按 1、2、4、5 秒輪詢，背景暫停。

- assistant baseScript 從 baseRevision 的不可變草稿取得；proposedScript 有產生腳本時即使已套用也回傳，支援重開後前後對照。

| Workspace 操作 | 回應與條件 |
| --- | --- |
| GET /api/workspaces/:id/conversation | 純讀設定 Conversation 與完整已存歷史 |
| POST /api/workspaces/:id/messages | `{content,revision,contextRevision}` → 202 訊息收據（見上節），依角色指派來源派工；最多一個未結束設定author |
| GET /api/workspaces/:id/proposals/:proposalId | 純讀該 Workspace 的 Proposal；跨Workspace404 |
| POST /api/workspaces/:id/proposals/:proposalId/confirm-scope | `{baseRevision,confirmed:true}` → Proposal＋scope確認狀態；僅授予該提案範圍內的設定探索，不啟用測試或覆寫現行設定 |
| POST /api/workspaces/:id/proposals/:proposalId/confirm | `{baseRevision,confirmed:true}` → `{workspace,proposal}`；QA 已檢視範圍／角色，原子套用設定及許可，revision+1／active |
| POST /api/workspaces/:id/proposals/:proposalId/cancel | `{baseRevision,confirmed:true}` → Proposal權威狀態；取消暫時探索許可、保留現行設定／歷史 |

`read_conversation_history` 經 `POST /api/manager/runs/:runId/attempts/:attemptId/tools` 呼叫。

- 沿既有Manager認證與目前control session/attempt ownership；HTTPS，不跟redirect，回Cache-Control:no-store。
- 工具參數僅接受 `{cursor:string|null}`，首次傳 null。Server 拒絕未知欄位與無效 cursor，並從凍結的任務快照決定範圍。
- 只允許目前有效且未取消的author attempt，且Run固定conversation與當前同Workspace的owner相符。test-author的editingSession須active且revision/context仍匹配；workspace-author的設定conversation/revision/context仍匹配。終態、取消、已關閉session、跨owner、summary、缺history都拒絕。
- 成功回應的 `result` 為下列物件。
  {workspaceId,testId:null|string,runId,attemptId,editingSessionId:null|string,conversationId,maxSequence:string,items:[{sequence:string,role:"user"|"assistant",content:string,offsetBytes:number,hasMoreContent:boolean}],nextCursor:string|null}
- items從新到舊；只回訊息content，絕不附proposed_script/baseScript、角色機密、provider設定或token。每頁最多6片段，content UTF-8 bytes合計最多8192。大訊息按UTF-8合法邊界切片，不靜默漏字；hasMoreContent標記本訊息尚未讀完。
- cursor格式sequence:offsetBytes，無新token/HMAC。sequence為非負十進位字串、offsetBytes為非負安全整數。片段未完則nextCursor指同sequence下一byte offset；整筆完才往前查較小sequence。全域sequence有間隙可查較舊同conversation訊息；offset>0必須對應該conversation的確切sequence與合法UTF-8邊界。任何cursor仍受權威cutoff及owner約束，不能藉cursor擴範圍。沒有更多內容nextCursor=null。
- Server 依工具契約限制每頁大小，並依 Run、attempt 與 callId 記錄讀取結果，供重送時回覆相同頁面。

## Manager 與 Worker

Manager 連 /api/manager/connect，Authorization: Bearer 部署 token。envelope: {protocolVersion:1,messageId,type,managerId,runId?,attemptId?,payload}。
hello payload {capacity:1}；heartbeat {active:[{runId,attemptId}]}。
dispatch payload {kind:"run",script:string,timeoutMs:60000}，script 為完整 TypeScript spec。
ack payload {}；event payload {eventId,kind:"started"|"log",message?}；result payload {status:"succeeded"|"failed"|"timed_out"|"cancelled",error?}。
Server 在派送時分配 attemptId，同 attempt 重送不可重跑。
POST /api/manager/runs/:runId/artifacts/:name 使用相同 token，header X-Attempt-Id，raw body；name MVP 為 report.html 或 results.json；限制檔名且禁止 traversal。
上傳成功後才回 result；Server 提供 /api/runs/:id/artifacts/:name，Run.reportUrl 指到 report.html。

新增 envelope type:"cancel"，帶 runId、attemptId，payload {}。Manager 只取消匹配 attempt。
Worker timeout 與 cancel 皆先停止／移除容器，確認回收後才回 result 並釋放名額；容器自行退出亦須回收。
heartbeat active 列出尚未完成回收的 attempt。Server 成功處理後回 type:"heartbeat_ack"、payload:{}（不帶 runId/attemptId）；Manager 以 35 秒讀取逾時偵測半開連線並重連。斷線不立即重派；重連以既有 journal／active 對帳，同 attempt 不重跑。

正式 Run、重測、inspection 與登入驗證由本地佇列領取。撰稿依工作區角色選用來源，MCP 接單及互動依各自權限與租約執行。受管引擎依 companyAgent.harness 使用 builtin、vercel 或 pi。

Worker：輸入 /work/input.json {runId,attemptId,script,timeoutMs}，輸出 /work/output/report.html、results.json 與 result.json {status,error?}；stdout NDJSON {kind,message?}。Manager mount 任務目錄到 /work，使用 WHIPPET_WORKER_IMAGE，程序結束後讀結果、上傳並移除容器。

## 受管引擎與候選稿

Whippet 將 Assignment 的公司指引、已核准工具、Skill pins 與預算固定在 attempt。未知或缺少 harness 時拒絕。三個引擎共用工具與機密守衛。Worker 將候選寫入 author.json，Manager 上傳後由 Server 核對 attempt、編輯週期、revision 與取消狀態。部分完成只保存可信 checkpoint，受控續接沿用剩餘預算。候選須經獨立驗證與人工確認才能發佈。

## Viewer ↔ Server

`GET /api/runs/:runId/live` 升級同源 WebSocket，沿用開發身分授權與 Origin 檢查。Server 綁定目前非終態 Run 的 managerId／attemptId，產生 viewerId。不把 Manager token 給前端。

JSON 訊息：
- Server→Viewer `{type:"ready",viewerId,iceServers:[]}`。
- Server→Viewer `{type:"state",state:"waiting"|"connecting"|"streaming"|"unavailable"|"ended",transport?:"webrtc"|"jpeg",reason?:string}`。
- Runtime→Viewer `{type:"offer",offerId:UUID,sdp:string}`。
- Viewer→Runtime `{type:"answer",offerId:UUID,sdp:string}`。
- Viewer→Runtime `{type:"mode",mode:"webrtc"|"jpeg"}`。初始 webrtc；前端 20 秒沒有可播放影像或 peer failed 時切 jpeg，也提供手動切換。
- Viewer→Server `{type:"ping"}`，Server→Viewer `{type:"pong"}`。每 10 秒、30 秒租約。
- 拒絕／錯誤 `{type:"error",code:string,message:string}`（包括 busy、不支援與無作用中的 attempt）。

採 non-trickle ICE：offer／answer 等 gathering complete（最多 8 秒）後傳送完整 localDescription.sdp，不新增 candidate 訊息。TURN 透過部署 `WHIPPET_LIVE_ICE_SERVERS` JSON RTCIceServer 陣列設定，預設 []；這是提供給觀看者的媒體設定，不可使用 Manager 或 AI 憑證。不要在 log 印 credentials。

JPEG 備援每個 binary WS message 是一張完整 JPEG，最大 1 MiB；前端只保留最新 Blob URL。預設最大寬 1280、約 3 FPS、quality 55。WebRTC 必須真的收到可播放 video track 才顯示串流成功。

## Server ↔ Manager

原任務控制 envelope 新增 `live.start`／`live.stop`，runId、attemptId 沿用 envelope，payload `{viewerId,iceServers?}`。控制只傳短指令，不放影格。Server 在 viewer 斷線／逾時／Run 終態清理並送 stop；stop 依 viewerId 去重，不能關掉後來的 session。

Manager 主動建立 `GET /api/manager/runs/:runId/live?attemptId=...&viewerId=...` 的獨立 WS，Authorization Bearer 沿用 Manager token。Server 驗證目前 Run／attempt／manager 及 viewer 綁定。雙方傳送上述 offer／answer／mode／state；Manager 發 JPEG binary，Server 轉給 viewer。Manager 每 10 秒另送 `{type:"ping"}`，Server 回 `{type:"pong"}`；Manager 使用 35 秒讀取期限偵測半開連線。控制與媒體獨立寫入、有限佇列與寫入期限，慢 viewer 丟舊畫面不阻塞 heartbeat／cancel。媒體通道中斷即停止本機擷取，觀看者可重新連線。

## 名稱、範圍與配額

僅普通 run／validation 新增 `^data/[0-9a-f]{40}\.(zip|md)$`。40 位 hash 為檔案內容 SHA1，沿用 Playwright HTML reporter 的名稱；儲存不可覆寫仍沿用既有 SHA256 機制。author 僅 author.json，原 PNG／報告規則不變。

- ZIP 每檔最多 64 MiB；MD 每檔最多 1 MiB。
- ZIP＋MD 每 Run 合計最多 32 檔／128 MiB，PNG 配額獨立維持原值。
- Worker／Manager 限定 regular file、拒絕 symlink／traversal，核對內容 hash、ZIP 基本 signature（僅 PK0304／PK0506，不接受 PK0708 單獨開頭）與 MD UTF-8。不解壓 ZIP、不執行內容，也不引入 ZIP 套件。
- Server 驗證名稱、kind、大小／總額與 hash；基本 ZIP signature／MD UTF-8 可沿用標準函式。配額與同 attempt 冪等保存沿用 Run 鎖。不同內容不可覆寫。
- Runtime 在上傳前排除超限或無效的可選證據，以不含內容的警示紀錄略過原因，不能讓可選附件造成永久 413 重試。

## API 與瀏覽器行為

沿用附件上傳與下載端點、token／X-Attempt-Id 綁定。

新增 `GET /api/runs/:id/artifacts` → `{items:[{name,size,contentType,url}]}`。未知 Run 回 404；已知 Run 無附件回空陣列。只列該 Run 當前 attempt 已保存、可透過既有下載端點讀取的白名單附件；依 name 排序。不列檔案系統路徑、token 或未上傳成功項目。

- ZIP：`application/zip`。
- MD：`text/markdown; charset=utf-8`。
- 兩者 `Content-Disposition: attachment; filename="<hash.ext>"`、`X-Content-Type-Options: nosniff`、CSP `sandbox; default-src 'none'`（可沿用等效既有安全標頭）。
- HTML 原有 opaque sandbox、storage shim、script／connect 限制不變；不為下載或 Copy prompt 放寬 CSP。

## Harness IPC

保留 v9 history 通道。新增 POST `/api/manager/runs/{runId}/attempts/{attemptId}/tools`，body `{callId,name,arguments}`；成功 `{runId,attemptId,callId,result}`。沿既有 HTTP error envelope。

stdout NDJSON `{kind:"tool_request",requestId,attemptId,name,arguments}`；stdin `{kind:"tool_response",requestId,attemptId,result}` 或 `{kind:"tool_response",requestId,attemptId,error:"tool_unavailable"}`。requestId UUID 即 HTTP callId，禁止兩組獨立識別碼。工具結果不寫 journal。共用 stdin demux 與整幀寫鎖；取消/逾時不收遲到結果。Manager 驗證 server side、allowedTools、上限及活躍 attempt，Worker 不持有 Manager token。

Server 由 Run 推導 scope，核對 epoch、活躍 attempt、Workspace、session/context/baseRevision，交易提交前再核對。寫入與 queue 以 `(run_id,attempt_id,call_id)` 和 request hash 持久去重；同 ID 異內容拒絕。不能以放寬 skill 字串白名單取代能力快照核對。

## Test、Module 與 Stage

Test.kind=`test|module|usecase`，缺省 test。Module slug 在 Workspace 唯一且建立後不可改，格式 `[a-z][a-z0-9-]{0,63}`。revision/version 保存 `module:{slug,moduleKind,exportName,signature,inputs,returns,preconditions,postconditions,harness}`；moduleKind=setup|step|page，inputs/returns 等說明採文字，script 是模組本體，harness 是獨立驗證入口。exportName 為合法且非保留字的 JS identifier。

有序 stages 採 tagged union：
- `{id,title,kind:"module",moduleTestId,moduleVersionId,args,bind?}`。
- `{id,title,kind:"inline",script}`。

args 為具名參數物件，每個值 `{kind:"literal",value:<JSON>}` 或 `{kind:"binding",stageId,path:string[]}`。Module 呼叫約定為 `exportName({page,...args})`，禁止 args 覆寫 page；只引用之前的 Stage 回傳值。id 唯一；bind 可省略，產碼使用 Server 生成的安全區域名稱，不直接拼接使用者 identifier/path。字串與 literal 以 JSON 序列化。inline 為明確腳本區塊，每 Stage 一個 test.step；其結果不提供後續 binding。禁止 Module 相依 Module 或跨 Workspace 引用。

version_dependencies(version_id,module_version_id) 是不可變集合，stages 保留順序。Run 入列即快照所有檔案與依賴；重派不查最新版。新 Module 與 Use Case 同交易發佈時先配置 version IDs，逐一核對 revision、validation、summary 後整批插入，任一步失敗回滾。

### UI API

全部沿既有 UI 所有權/Workspace/session 授權，未知欄位拒絕；衝突與過期409。

- GET `/api/tests/{id}/plan?editingSessionId=...` → 200 `{plan:null|Plan}`。
- PUT `/api/tests/{id}/plan` body `{editingSessionId,revision,planRevision,stages}` → 200 `{plan:Plan}`；revision 是目前草稿 revision；僅 draft/stopped 可改，stages 僅接受使用者可編輯欄位 id/title/action/moduleTestId?/moduleVersionId?/module?/args/bind?，所有執行狀態/Run ID 由 Server 生成。
- POST `/api/plans/{id}/confirm` body `{planRevision,confirmed:true}` → 200 `{plan:Plan}`；交易 CAS 並排第一個需要處理的 Stage。只允許 UI 人工確認，不提供 Agent tool。
- POST `/api/plans/{id}/cancel` body `{planRevision}` → 200 `{plan:Plan}`；原子停止並取消 active Run，回收另行等待。
- POST `/api/plans/{id}/publish` body `{planRevision,confirmed:true,summaryRunId}` → 200 `{usecaseVersion,moduleVersions}`。僅 UI；核對全部 revision/context/bundle hash/validation/summary及候選ID，任一失效整批回滾。確認頁必須列出批次 Module 清單；Use Case summary 必須涵蓋整包候選清單，不能以單份 script summary 冒充。

### 原案例復原

**WP06 進度事件**

先讀原資源取得 `sequence`，再用同一身分發出單次長輪詢。兩個端點都回 JSON，僅提示重新讀取，無派工或發佈副作用。

| GET 路徑 | 200 範例 |
| --- | --- |
| `/api/workspaces/:id/message-requests/:key/events?after=1` | `{"type":"receipt","id":"8cc50265-6bdd-442c-b9ef-c089d4ae6d35","sequence":3}` |
| `/api/tests/:id/editing-sessions/:sessionId/events?after=6` | `{"type":"workflow","id":"72a74522-5885-4813-afaf-874618586fd7","sequence":8}` |

`id` 分別為本人的 requestId 與 editingSessionId。必填 `after` 為非負整數，非法回 400。伺服器先訂閱再查已提交版本，有更新立即回最新版本。20 秒後補查仍無更新回 204，沿用原游標續訂。僅在相同身分、工作區、類型與 id 內比較版本。收到較新事件後合併重讀原資源，以實讀 sequence 續訂。收據派工後改追蹤編輯週期。切區、隱藏或卸載中止請求，恢復先重讀，忽略舊回應。斷線時可見活動頁按 1 至 15 秒退避補讀，復線停止退避。終態停訂，403 或資源不可見的 404 清空並停訂。

編輯週期 GET 的 `workflow` 與計畫 GET 的 `plan.workflow` 是同一套唯讀投影。每次讀取以同一資料庫快照組合。沿用原訊息收據，`dispatched` 之後以投影判斷進度。只在相同 Test 與 editingSession 內比較 sequence。進度狀態異動時在同一交易遞增 sequence，允許跳號，重讀不遞增。寫入仍核對 revision。

- `Workflow` 包含 `testId, editingSessionId, revision, contextRevision, sequence, phase, actions, completedStages, lastProgressAt, delayed`。適用時附 `requestId, planId, planRevision, stageId, runId, validationRunId, taskId, attemptId, reasonCode, candidateVersionId, bundleHash`。
- `reconciling` 僅供查詢與檢視證據，逾 60 秒顯示延遲與追蹤 ID。用原 task 對帳，Manager 依相同 Run、attempt 重送已回收的 journal 結果。缺少成功驗證的報告時保留名額。
- 只提供目前 `actions` 允許的操作。租約逾期或取消保留原紀錄，拒絕過期操作，不自動續跑。Plan 與 Stage 不提供 `revalidate` 路由。修改草稿後仍須驗證新 revision。

## HTTP 與帳密版本

`P` 代表 `/api/workspaces/{id}/proposals/{proposalId}`。沿用 session、`Origin` 與 `manageSettings` 規則，含既有全站管理權。新增寫入須在交易內重驗權限與 Workspace 管理狀態。錯誤沿 `{error:{code,message}}`。

| HTTP | 請求與回應 |
| --- | --- |
| `GET P`、`POST P/confirm-scope` | 沿用裸 Proposal。`confirm-scope` 沿用 `{baseRevision,confirmed:true}`。未套用的登入驗證須先確認目前提案的網站範圍。 |
| `PUT P/test-accounts/{accountId}/credentials` | `{baseRevision,expectedSecretVersion,username,password}` → `200 {accountId,configured,secretVersion}`。只向該提案寫入機密。 |
| `DELETE P/test-accounts/{accountId}/credentials` | `{baseRevision,expectedSecretVersion,confirmed:true}` → 同一狀態物件。草稿刪除在該提案標記為未設定。 |
| `POST P/verify-login` | `{baseRevision,requestId,accountId,targetOrigin}` → `202 {run}`。`requestId` 為 UUID。Worker 每次只驗一個帳號與目標站。 |
| `POST P/confirm`、`POST P/cancel` | 沿用 `{baseRevision,confirmed:true}` 與原包裝。`confirm` 在同一交易重算每站資格並套用設定及機密版本。純訪客設定可直接確認。`cancel` 收回草稿工作與機密使用權。 |
| `PATCH /api/workspaces/{id}/test-accounts/{accountId}` | 已套用帳號的描述維護。`{revision,name,role,purpose}` → `200 Workspace`，沿設定 revision CAS。更新說明供之後的任務讀取，沿用既有驗證。入口、適用站台、成功條件及帳密透過提案流程更新。 |

- 草稿機密寫入採 v8 的受保護連線、`Cache-Control:no-store`、帳密各 4096 UTF-8 bytes 與 AEAD。`expectedSecretVersion` 必填，`0` 對應首次設定。草稿讀取從自身已保存版本開始，首次修改前可引用該帳號的正式版本。草稿新版本與正式指標分開，版本依帳號遞增且不可重用，刪除須保留版本並遮斷草稿的正式版本引用。草稿驗證成功後，套用交易以同一個版本升為正式，並重核草稿分支所依的正式版本及有效狀態。正式版本期間有其他輪替或撤銷時回 `409 conflict`。取消／失效的草稿機密須收回，只有保有授權的接續提案可承接。
- `verify-login` 在權限檢查後以 `(workspaceId,proposalId,requestId)` 去重。同一鍵與同一請求回原 Run，異參數回 `409 conflict`。新請求須屬目前 `pending` 提案，且 Workspace／對話 revision、`scopeConfirmed`、帳號綁定、完整表單及現行有效憑證都須符合。只接受 `authenticated`／`both` 的站台，`unknown` 回 `409 scope_choice_required`，`guest` 回 `409 conflict`。相同組合已有進行中 Run 也回 `409 conflict`。人工重試使用新 `requestId` 及新 Run，更新該提案該組的目前 Run。Run 取消沿 `POST /api/runs/{id}/cancel`，此 kind 的讀取與取消須核對 `manageSettings`。提案取消、取代及調整收回該提案綁定的工作與授權，正式執行依原有已確認設定繼續服務。回收確認後才釋放 Manager 容量。
- 無授權身分沿 `401 unauthorized`，已登入但無管理權回 `403 forbidden`，跨 Workspace 或不屬該提案的帳號／站台回 `404 not_found`。格式不符回 `400 invalid_request`，非受保護帳密傳輸回 `400 protected_transport_required`。舊提案／revision、舊憑證 CAS 回 `409 conflict`，未核准網站回 `409 scope_confirmation_required`。帳號缺前置資料時以 `409` 回對應的 `VerificationReason`。任一站未就緒時 `confirm` 回 `409 workspace_setup_incomplete`，前端重讀同一提案顯示缺項。儲存機密或執行能力不可用沿 `503 secrets_unavailable`／`security_unavailable`。

## 授權目錄與腳本登入

WLA 帳號能力使用 `workspaceContext.schemaVersion:"2"`，保留 v8 `workspaceId`、`settingsRevision`、範圍 `config` 及舊角色 `roleRefs` 欄位，範圍 `config` 維持 v8 形狀。新增 `testAccounts`，內容為 `[{accountId,name,role,purpose,sites:[{targetOrigin,state}]}]`，`state` 為對外的逐站驗證狀態。Server 依任務／租約授權、核准站台及 `authenticated`／`both` 的選擇提供目錄。Server 到可信 Manager／Worker 另帶 `accountBindings:LoginBinding[]`，固定該次已驗證且可使用的正式綁定。供模型與 MCP 的 `workspaceContext` 投影移除 `accountBindings`，舊 `roleRefs` 的 `secretRef` 和 `secretVersion` 設為 `null`。名稱、角色、用途、網站及工具回傳都依 Harness 當作資料。

| 入口 | 目錄與工具 |
| --- | --- |
| 內建、Vercel、Pi | 使用同一 `runAuthor` 快照投影。依 `allowedTools` 提供可信的 Worker `browser_login_account`。 |
| MCP 互動 | `browser_session_open`／`browser_session_status` 的 ready 回應附 `testAccounts`，其餘狀態回空陣列。呼叫 `browser_login_account` 沿原 `_meta.whippet:{sessionId,leaseId,callId}`。以有效 Token、Workspace、正式設定及租約核對。 |
| MCP 接單 | 目錄隨 `task_claim.task.contextBundle.workspaceContext` 回傳，工具由該 claim 的 registry pins、`allowedTools` 與 `toolDefinitions` 決定。使用 `task_tool_call({runId,attemptId,leaseId,callId,name:"browser_login_account",arguments})` 導向同一 claim 的 browser session。 |
| 腳本 | `whippet/login` 增加 `loginAsAccount(page,accountId,targetOrigin)`，沿自試與正式執行的 attempt socket，從已核准快照選用表單。訪客案例從未登入的 context 開始，多身分案例各取不同 `accountId` 並隔離登入狀態。 |

`browser_login_account` 只接受 `{accountId:UUID,targetOrigin:Origin}`，成功回 `{submitted:true}`。沿 `browser_login` 的 Worker／browser 分類及 15 秒、輸入 16 KiB、輸出 128 KiB 上限。實作同步完成後才在共用 registry 新版本註冊，隨 task／lease 固定版本與 SHA。兩個新登入入口都以快照綁定取入口與選擇器。執行時再核對 Workspace、目標站、帳號、設定／憑證版本及當前 Run／lease 授權。同一帳號在另一站的驗證不能放行此站。無合適帳號時，Agent 從目錄指出缺少的角色或用途；直接呼叫未授權、錯站或已撤銷綁定時，工具回固定 `tool_unavailable`，MCP 沿 `isError:true` 與 `structuredContent.error`，腳本 helper 以 `credential_unavailable` 失敗。

Run Worker 以相同的 account 版 attempt resolver 核對該 Run 的 `accountBindings`。Session Worker 沿 v11 的 credential IPC，在 `credential_request` 使用 `accountId,targetOrigin` 取代 `roleId`，保留 session／lease／call／request 綁定。Manager 在既有 `/api/manager/browser-sessions/{sessionId}/leases/{leaseId}/credentials/resolve` 送 `{callId,accountId,targetOrigin}`，Server 核對租約、既有呼叫記錄與快照版本。成功回 `{sessionId,leaseId,workspaceId,callId,accountId,targetOrigin,loginOrigin,username,password}`。值只通過原受保護管道，沿 v8/v11 防止密碼、Token、cookie 及 storage state 流入模型、腳本、對話、監看、journal 或報告。`submitted` 僅供後續腳本斷言，設定提案的證據來源為專用 Worker 結果。

## MCP 授權與工具

管理gate通過後，沿Workspace權威關聯核對；未知欄位與錯誤型別拒絕。

- `POST /api/workspaces/{id}/agent-tokens`，body `{name:string}`（trim後非空，最多100 Unicode code points）；201 `{token:string,agentToken:AgentToken}`。密碼學亂數至少32 bytes；明文僅此次回應，Cache-Control:no-store，不記log或audit。不得先持久保存明文再刪除。
- `GET /api/workspaces/{id}/agent-tokens` → `{items:AgentToken[]}`，只metadata。
- `DELETE /api/workspaces/{id}/agent-tokens/{tokenId}` →204；同Workspace重複撤銷仍204，跨Workspace404，不回傳Token。
- `AgentToken={id,workspaceId,name,createdAt,revokedAt,lastUsedAt}`，nullable時間明示null；不含hash、prefix或任何明文片段。

- `browser_session_open({requestId:UUID})`：Token推導Workspace；同Token最多一個未回收lease。持久唯一鍵 `(token_id,request_id)`，同鍵重送回原lease當下狀態，原lease關閉後也不另開。若另一requestId已有active lease則拒；未有可用Manager或capacity則明確拒絕。送出前落地租約與發送意圖，不因網路未知重送open。

- `browser_session_status({sessionId:UUID,leaseId:UUID})`：純讀、核Token/Workspace/lease所有權；不得藉status更新idle或提升權限。

- `browser_session_close({sessionId:UUID,leaseId:UUID})`：冪等標closing並送close；不同Token或lease拒絕，已closed回原終態。

- 公開原 `browser_navigate|browser_snapshot|browser_click|browser_fill`，參數完全沿registry。MCP `tools/call`必有 `params._meta.whippet={sessionId,leaseId,callId}`，三UUID精確驗型、未知內部欄位拒絕；SDK v1.3.1使用`req.Params.GetMeta()`取值。callId是客戶端邏輯操作重試鍵，不是JSON-RPC id。不得將租約欄位塞入工具arguments或默默綁另一session。browser_login未有可信resolver前不列工具；不提供shell/fs/eval/publish。

- `task_claim({requestId:UUID})` → `{task:null|{testId:null|UUID,runId,attemptId,leaseId,state,expiresAt,deadlineAt,contextBundle}}`。由Token決定Workspace，同Token至多一active claim；requestId持久去重，重送回原claim狀態，不重開已終止任務；無可領任務回task:null（不留下禁止之後領單的空tombstone）。contextBundle含原AuthorInput/Workspace/草稿/skill與registry快照，加明確external adapter輸出說明；不含任何模型/網站憑證。允許工具以可接線子集回傳，不能列出未接的Worker-local update_draft。

- `task_heartbeat({runId,attemptId,leaseId})` → `{state,expiresAt,deadlineAt}`。短租120秒、每次續到now+120秒，永不超原AuthorInput budget硬期限（最長30分鐘）；只限原Token與仍有效Workspace/context/attempt。

- `task_tool_call({runId,attemptId,leaseId,callId:UUID,name:string,arguments:object})` → 原工具結果。至少接read_draft、read_validation_report、read_conversation_history與匿名四項browser；每個nested name必在claim實際allowedTools且按原registry inputSchema/limits驗。browser按claim綁定現有session，lazy open；占Manager slot，close確認回收才釋放。相同callId/body只回同結果；busy/unknown_result可辨且不重做。無法同步ready回busy，不能假成功。身份明示於此控制工具args，原browser arguments不改。

- `task_submit({runId,attemptId,leaseId,submitId:UUID,output:object})` → `{state,appliedRevision:integer|null,validationRunId:UUID|null}`。output沿既有author.json `{message,script?,requestValidation,conversationSummary?}`，共用decodeAuthorOutput與既有test-author完成核心；外部一律拒partial、自報selfTest/validated/proof、重複JSON key與未知欄位。同submitId+canonical output hash持久冪等，異內容拒絕；Token/Workspace/attempt/lease/context/期限/取消均重驗。人工改稿後沿原CAS保留人工稿、不啟舊revision驗證。提交候選只成scriptOrigin=ai草稿，requestValidation只排獨立keyless正式Run；不宣稱自試成功。外部claim本身不消耗Docker slot，綁定browser清理後才允許正式validation佔位執行。

- author_start({requestId,testId,editingSessionId,revision,contextRevision,instruction}) → 原 task_claim 的 {task:{runId,attemptId,leaseId,state,expiresAt,deadlineAt,contextBundle}}。建立定向綁定該 Token 的撰稿任務。

有效工具及參數以[工具註冊表](tools/registry.json)為準。任務使用已固定的 Skill、工具版本與雜湊。Worker 核對凍結原稿的位元組邊界、執行模型快照及授權帳號。[原稿分頁範例](testdata/author-snapshot.json) · [模型快照範例](testdata/agent-runtime.json) · [逐站帳號範例](testdata/workspace-test-accounts.json)

站台選用 Corgi 時依 [SDK v2 契約](corgi-consumer-sdk-v2.md) 驗證母案及子案。客製報告另見[報告契約](custom-report-v1.md)。

草稿、版本、Run 與 dispatch 必填 `scriptOrigin`，值為 `ai` 或 `manual`。Workspace 訪談使用 `ai`，固定的登入驗證流程使用 `manual`。Live View 的 answer 須回傳目前 offer 的 UUID。
