# Whippet 架構與協定

[Agent 接入與委派執行架構](agent-access.md)為三種來源與 Corgi SP6 的目標設計。下方執行邊界及[單軌架構](agent-gateway.md)記錄改版前現況。

下一階段的[QA 測試流程設計](qa-workflow.md)說明待實作的非同步訊息、對帳與安全復原。上線介面以現行契約為準。

## 執行邊界

對話撰稿與撰稿後驗證、外部 MCP 接單及 MCP 互動瀏覽器由 Corgi 派工。Workspace 缺少 Project、有效 Key 或對應目標時，入口回覆 `gateway_unavailable`。正式 Run、retest、inspection 與登入驗證由受管 Manager 從 PostgreSQL 佇列領取。兩種工作共用 Manager 的實體容量與占用計算。

Web 經 Server HTTP API 管理 Workspace、Test、Module、Plan 與版本。Server 在 PostgreSQL 保存權限、固定的任務快照、attempt、驗證與發佈結果。Manager 主動建立 WSS，啟動 Docker Worker 並上傳附件，回收容器後釋放名額。

## 編輯與發佈

每個 Test 同時只允許一個作用中的編輯週期。候選稿綁定 revision、網站範圍、角色與驗證結果。人工確認時由 Server 在同一交易核對成功報告與目前 revision，建立不可變版本。

## 即時畫面

Worker 擷取瀏覽器畫面 → 媒體傳輸元件 → 前端；Server／Manager 提供 session 與 signaling。
WebRTC 作主要方向，預留 TURN；受限環境可用 WSS 畫面轉送備援。控制連線可用不代表媒體連線可用。
先以可替換 LiveView 介面串出畫面；套件由執行 Agent 在功能實作時選擇，不設獨立長期研究階段。
只讀、不要求音訊／滑鼠鍵盤接管。無人觀看可停止串流；觀看中斷不影響測試。WebRTC 未完成時明列狀態，備援不能被回報成 WebRTC 已驗證。

[Whippet 通訊契約](../../contracts/whippet-v1.md) · [派工與對帳](agent-gateway.md) · [客製報告](custom-report.md)

### 網站與機密邊界

Server 固定 Workspace 已確認 targets、dependencies、排除項目及角色引用。一般測試、Module Harness 與 Use Case 使用相同執行邊界。範圍縮減時終止使用已撤銷範圍的任務。工程師來源保留獨立的稽核與驗證記錄。

Worker 在自己的 Linux Docker 網路命名空間安裝 IPv4／IPv6 出站規則，並以降權 UID 執行 Playwright 腳本。該 UID 的連線只能送往同容器內的 HTTP 代理。代理核對快照中的 origin 後才連線，轉址交回用戶端重新核對。受控 Chromium 另外檢查導覽、popup、子資源及 WebSocket 的相依用途。腳本可用代理連線至核准的 origin，測試監看會切至 JPEG，補足隔離網路無 WebRTC 出站的情況。隔離初始化失敗時停止腳本。

Server 使用獨立、無工具的 Responses 請求判斷最新對話是否與測試相關。分類輸入只含當輪文字與最近兩則有界對話。拒絕或無法判定時不排入 author，通過時記錄至 Run。網頁、腳本、報告、工具輸出及舊對話在作者流程中皆視為資料。Workspace 新範圍與發佈仍由既有人工確認流程授權。

機密使用 AEAD、TLS 及角色引用。Worker 以 attempt 綁定的 Unix socket 提供登入，模型從登入工具取得操作狀態與去敏頁面。報告保留必要驗證證據，敏感輸入期間暫停監看。

## Server 模組邊界

2026-12-11 使用者確認，STC-9（任務卡 12–24）已依本節完成拆分：`internal/core` 為共用核心，各領域位於 `internal/<領域>`，HTTP 位於 `internal/httpapi`，`internal/server` 只保留啟動組裝與 WSS Engine。[符號與檔案對照、跨群呼叫統計](server-modules-draft.md)

### 套件與公開入口

以下為建議的 service 操作與其使用的 store 操作，方法名稱供確認邊界。store 介面由呼叫端定義，SQL 實作放在資料主責套件內；同一個連線池可供多個 store 使用。

| 套件 | service 職責與代表操作 | store 介面代表操作 |
| --- | --- | --- |
| access | 驗證管理員 session、Agent Token 與角色，AuthorizeAgentToken、SetWorkspaceMember | FindToken、LockMembership、SaveRole；access/audit 提供同交易的 Append |
| workspace | 維護範圍、封存、測試帳號、登入與機密，Archive、ResolveCredentials | LockWorkspace、LoadAccount、SaveArchiveStatus |
| testcase | 測試、模組、編輯 session、草稿 revision 與版本，SaveDraft、ValidateDraft、Publish | LockDraft、CheckRevision、InsertVersion |
| run | 執行正式 Run、retest、inspection，接收事件、結果與 Artifact，CreateRun、Complete、ListArtifacts | InsertRun、LockAttempt、SaveResult、SaveArtifact |
| plan | Use Case 階段編排、重試、組合及發佈，ConfirmPlan、RetryPlanStage、PublishPlan | LockPlan、LoadPinnedModules、UpdateStage |
| author | 對話意圖、快照、輸出驗證、續寫與外部接單，CreateAuthor、ContinueAuthor、SubmitExternalAuthor | AppendTurn、LockClaim、SaveSubmission |
| corgi | 對應既有 internal/agentgateway 客戶端，管理 Project、目標、Assignment、回呼與退避，Admit、Reconcile | ReadTargets、InsertDispatch、LockReceipt、UpdateHealth |
| browser | 互動租約、憑證授權與呼叫去重，OpenBrowserLease、ReserveBrowserCall、CloseBrowserLease | LockLease、FindRequest、SaveCall |
| node | Manager 登錄、WSS session、心跳、占用與 Workspace 指派，Attach、Claim、ReleaseSlots | LockCapacity、ReadAssignments、ReserveSlot |
| customreport | 客製報告預覽、驗證、採用，Preview、Decide、ForPublication | LoadEvidence、SavePreview、LockDecision |
| mcp | 將已授權的互動工具與接單請求轉給領域 service，ListTools、CallTool | 工具註冊表讀取；租約、提交與重送紀錄由對應領域 store 管理 |
| httpapi、server | 前者負責路由、輸入解析、授權入口與回應；後者負責啟動、schema 檢查與依賴組裝 | 啟動只需 Ping、CheckSchemaVersion |

### 跨領域呼叫與交易

- **Plan 發佈。** 現況 Plan → testcase 有 55 對索引呼叫。由 plan service 開交易、鎖定 Plan 狀態，再透過呼叫端定義的版本介面發佈已固定的模組與組合版本。同一交易內更新 Plan；中途 revision 衝突須整筆回滾。
- **撰稿與驗證。** author 透過 workspace 的 ScopeReader、testcase 的 DraftReader 取得指定 Workspace 的快照，以 corgi 的 DispatchWriter 在建立 Run 的交易內寫入派工紀錄。缺對應目標回 gateway_unavailable。Corgi 網路呼叫在提交後進行，重試沿用派工識別。結果回寫時以 attempt 與提交識別去重，再交給草稿或 Plan 完成操作。以組裝層接回呼可避免 corgi 與 author 彼此匯入。
- **節點與執行。** 本地 Claim 與 Corgi 受管節點共用 node 的容量判定與鎖；保留席位和綁定 attempt 同成敗。run 擁有執行狀態，node 擁有連線 epoch、容量與占用。登入驗證由 workspace 提供角色與範圍，交 run 排入純 Playwright 佇列。
- **互動租約。** MCP 從驗證後的 Token 帶入 Workspace 與 Token 身分。browser 在同交易核對擁有者、租約與 request ID 後保留呼叫，透過 corgi 送出瀏覽器要求。跨 Workspace 或 Token 依契約回 404。customreport 只透過 EvidenceReader 讀指定 Run 證據，採用結果由 testcase 在發佈交易中核對。
- 同一使用案例由最外層 service 決定 commit。跨領域操作由組裝層提供綁定同一交易的窄介面，各 store 只執行其 SQL。HTTP、MCP 與 WSS 分別注入所需 service；共用領域授權與去重檢查。HTTP handler 不取得 DB，WSS Engine 不持有全域 Store。

### 混合符號與搬移順序

Postgres.DB 留在啟動組裝；Artifacts 注入 run；Secrets、CredentialTLS、WorkspaceLoginEnabled 歸 workspace；nodeConnections 歸 node；gateway 歸 corgi；AuthorIntent、NewTestReview 由 author 接收。model.go 的 Store 依實際消費者拆開，DTO 隨資料主責移動；postgres.go 的各方法見對照表。tool_registry 的契約讀取應抽為 author 與 mcp 共用的唯讀元件，保持 contracts 中單一註冊表。execution_gate 的範圍判定由 workspace 提供，撰稿輸入整理由 author 接手。gateway_routing 中只分析 Project、Key 與目標。Manager 的 WSS 與 Worker 的 builtin、Vercel、Pi 邊界沿用；本草案未提出跨程序協定變更。

| STC-9 建議順序 | 每步驗證（後續實作時執行） |
| --- | --- |
| 1. 先抽組裝、access、workspace、node 的已收斂容量介面 | 確認 schema 啟動、角色拒絕、封存、兩路競爭最後一席時僅一方取得 |
| 2. 拆 run、testcase、customreport | 從 HTTP 驗證正式執行、retest、inspection、登入、Artifact 及客製報告採用 |
| 3. 拆 corgi、author、browser 與 mcp | 驗證三種 harness、外部接單、互動瀏覽器、重送、越界、401／403／429 與 Key 輪替 |
| 4. 拆 plan 並清除舊 Store、完成 transport 組裝 | 驗證 Plan 重試與原子發佈、Go 套件無循環、handler 無 SQL；依 R8 重跑 R1–R4 |
