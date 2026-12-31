# Whippet Agent 接入契約 v1（目標）

[English](../docs/en/contracts/agent-access-v1.md) | 繁體中文

[需求](../docs/requirements/agent-access/spec.md) · [架構](../docs/architecture/agent-access.md) · [現行契約](whippet-v1.md) · [Corgi 差異](../docs/requirements/agent-access/corgi.md)

以下為第一版實作約定，路由與範例尚未上線。採 UTF-8 JSON、UTC RFC3339 時間、UUID 識別、sha256: 加 64 位小寫十六進位摘要。範例以短字串代表 ID 及摘要。拒絕未知欄位與重複鍵。設定寫入使用 expectedRevision，首次為 0。所有可能造成副作用的命令攜帶穩定 requestId，作用域含已驗證身分、工作區、動作與目標。重播前重驗權限，同鍵同本文回原收據，異內容 409。一次性秘密不重播。

## 1. 管理端

沿用既有 Web Session 與來源檢查。A 代表 `/api/admin`，W 代表 `/api/workspaces/{workspaceId}`。管理權由 Server 查驗，不從 request body 取得。全站來源的管理、憑證與節點設定限定 Superadmin，Site Admin 可依既有權限分派已授權來源。工作區自建與測試帳號交付限具管理權且符合全站政策者。

| 方法與路徑 | 欄位與回應 |
| --- | --- |
| GET、POST A/agent-sources 或 W/agent-sources | 列舉可見來源或建立。name、kind=direct/external/corgi、enabled、config。W 不可建立 corgi。回 id、scope、revision、configured、health、reason，秘密只回是否已設 |
| PUT、POST {來源集合}/{id} 與 {來源集合}/{id}/probe | PUT 更新指定版本，未傳密鑰沿用，輪替以獨立寫入欄位處理。POST 以 model、tool 或 handshake 測試，回逐項結果、traceId 和檢查時間 |
| GET、PUT A/agent-policy | defaults、allowedOrigins、allowWorkspaceDirect、allowWorkspaceExternal 及逐來源 workspaceIds、roles 授權。撤回時立即通知活躍工作 |
| GET、PUT W/agent-assignments | 每角色 sourceId 可為 null，回有效來源版本、狀態與缺件。首次選用 Corgi 回 202 及 linkId，不在交易內呼叫上游 |
| GET、PUT W/agent-execution/{instanceId} | 目錄、站台、階段、帳號、credentialMode、requireManagedRecheck、顯式確認與授權版本。不得由 Agent 自行改寫 |
| POST W/agent-execution/{instanceId}/probe | 發起挑戰，回 202 probeId。GET 同一路徑加 /{probeId} 讀取逐項結果。禁止自由指定命令或 URL |
| GET W/corgi-link、POST W/corgi-link/reconcile | 回建立、子案狀態與 aliases。重查沿用既有映射與原鍵。無建立意圖不自動建立 |
| POST A/agent-sources/{id}/diagnose | 即時核對母案兩個別名與 JWKS，見 [SDK v2 契約](corgi-consumer-sdk-v2.md) |
| POST W/corgi-link/archive | 以 requestId、projectId、reason 永久封存該區子案 |
| POST {來源集合}/{id}/pairings | 具權管理員指定 roles、workspaceIds，回一次性顯示的 code、expiresAt、安裝指令。工作區來源僅限本區 |
| POST {來源集合}/{id}/instances/{instanceId}/revoke | 撤銷個體、終止新領件、租約與秘密交付，進入回收和對帳 |

直連設定欄位為 baseURL、protocol（responses 或 chat_completions）、model、engine、credentialRef 及 budget。建立時由專用秘密輸入換取伺服器端參照，不接受其他來源的參照。核對 scheme、主機、埠與路徑前綴，預設 HTTPS。內網位置由全站端明列，解析及實際連線時重驗，不跟隨重新導向。不要把上游 body 直接回傳 Web。

```json
{
  "requestId": "op-12",
  "expectedRevision": 3,
  "assignments": [
    {"role": "workspace-setup", "sourceId": "direct-1"},
    {"role": "qa-author", "sourceId": "external-2"}
  ]
}
```

執行政策範例。只接受已登記的 rootId，relativePath 禁止絕對路徑、上層跳脫和跨根連結。個體在每次開檔時重驗實際範圍。臨時目錄依工作區與 attempt 隔離並於回收清理，既有目錄不清空。

```json
{
  "requestId": "op-13",
  "expectedRevision": 2,
  "directory": {"mode": "existing", "rootId": "qa", "relativePath": "shop", "access": "read"},
  "origins": ["https://shop.example.test"],
  "stages": ["explore", "script_trial", "validate"],
  "accounts": [{"accountId": "shop-user", "origin": "https://shop.example.test", "credentialMode": "agent_tool"}],
  "requireManagedRecheck": false
}
```

directory.mode 為 existing 或 isolated，access 為 read 或 read_write。stages 採 explore、login_check、script_trial、module_trial、usecase_integration、repair、validate、release_run。缺少階段即不得委派該階段。managed、agent_tool、agent_direct 三種登入模式按帳號與站台設定。agent_direct 須另送 confirmDirectDisclosure=true，記錄核准人、環境和時間。任務資料不能提升授權。

## 2. Bridge 與租約

B 代表 `/api/agent/v1`，只接受外部端主動 HTTPS。初次 POST B/pair 以一次性碼、安裝識別及能力宣告換個體 ID 與專屬憑證。以高熵隨機值核發、只存摘要、短效 10 分鐘、兌換限速、同碼並發最多一次。回應遺失須撤銷並重新配對。Bridge 用 OS 私密儲存或權限受限的檔案保存，後續以 Bearer 驗證，不把密鑰放 URL 或命令列。POST B/rotate 驗當前個體並輪替，舊世代失效，失聯需重新配對。

| POST 路徑 | 輸入與結果 |
| --- | --- |
| B/check-in | instanceId、version、environmentHash、skills、playwright、browsers、capacity、activeAttempts。回 serverTime、heartbeatSeconds、待處理挑戰及取消指令 |
| B/probes/{id}/result | 原 challenge、environmentHash、scopeRevision、目錄實測、逐站最終 origin 及結果、版本與耗時。過期或不符拒絕，不回檔案內容 |
| B/claim | requestId、可用席位。只回符合當前指派的一筆工作及租約，無件 204 與 Retry-After。同一已領 requestId 不得再領第二件 |
| B/attempts/{id}/heartbeat | 租約三元組、progress、已完成步驟及遠端 taskId。回 expiresAt、cancelRequested，不能延長硬期限 |
| B/attempts/{id}/tool | 租約、callId、tool、arguments。先驗權、扣預算並寫收據，再執行一次。無法判斷副作用時回 unknown_result |
| B/attempts/{id}/credentials | 租約、帳號、目標 origin、指定接收模式。短時單次領取，回 Cache-Control no-store。此端點不提供 MCP 通用資源或聊天工具 |
| B/attempts/{id}/submit | submitId、租約、kind、output 或 evidence。先驗權再比內容，重送不重跑。成功回 receiptId、狀態與關聯 Run |
| B/attempts/{id}/release | 原租約、停止結果、清理狀態。已撤權個體不得藉此讀取資料，由管理端另行核對失聯回收 |
| B/reconcile | 上報既有 attempt 與 submitId，限同一身分及歷史範圍查收據或取得停止指令，不派新任務 |

租約三元組為 attemptId、leaseId、generation，另綁 run、instance、workspace、有效期限與硬期限。預設 Bridge 每 30 秒心跳，租約 90 秒，逾期轉對帳。未領件預設等 5 分鐘，實際期限取工作預算與部署設定較短者。重連不可重置已用預算。撤銷即停止續租、工具和取密，關閉帳密通道。既有 MCP task_claim、task_heartbeat、task_tool_call、task_submit 維持原有候選稿語意，與 Bridge 共用後端仲裁，MCP 互動 Token 不能兌換 Bridge 憑證或正式驗證權。

```json
{
  "workspaceId": "ws-7", "runId": "run-8", "attemptId": "a-9",
  "leaseId": "l-1", "generation": 1, "instanceId": "bridge-4",
  "expiresAt": "2026-12-17T07:01:30Z", "deadlineAt": "2026-12-17T07:10:00Z",
  "role": "qa-author", "stage": "validate", "execution": "delegated",
  "policyRevision": 3, "scopeRevision": 5, "environmentHash": "sha256:ab",
  "bundleHash": "sha256:cd", "revision": 17, "challenge": "nonce-1",
  "allowedTools": [], "accountRefs": ["shop-user"]
}
```

其餘技能、測試集合、站台及工具預算由原有固定任務快照提供。探測與正式驗證使用不同的不可預測 challenge，綁定個體、工作、期限與範圍。agent_tool 由已核准登入元件取用，禁止轉交模型。agent_direct 只向明確獲准的 Agent 交付。Corgi 未能綁定同一實際收件者時禁止交付。逾時不重播秘密，需重新驗權及發行一次性許可。

### 執行資格與秘密交付

1. Bridge 配對後不自動取得帳密。POST B/check-in 僅回傳已核准的 rootId、站台範圍與一次性探測要求。環境摘要涵蓋個體、宿主設定、工具鏈及瀏覽器版本。以核准的無副作用頁面測站台。探測只寫入專用測試檔並回收，唯讀配置不試寫。不得傳回目錄清單或頁面實際資料。
2. 派工時取指派、階段政策和能力的交集。核對目錄實際根、最終 origin、登入相依站與核准版本。環境、站台、目錄或配對身分變更時廢止舊結果。執行前的檢查綁本次 attempt，未通過不得開始瀏覽器操作或領取秘密。
3. 帳密交付需當前受權使用者、管理員核准的具體收件個體、對應帳號與登入目的地、當前階段、有效租約及未使用的交付許可。收件端身分及模式由 Server 查表，不採信模型參數。只交付完成登入需要的欄位。禁止交付共用 Agent 的其他帳號、既有 Cookie 或跨站 storage state。
4. 受管路徑沿用 Worker 登入通道。agent_tool 只在已登記工具程序內取用，無法隔離宿主模型時拒絕。agent_direct 經明確核准後由指定 Agent 的私有通道取用，禁止放入 CLI 參數、通用任務內容、A2A 訊息 或稽核紀錄。授權用途結束即清理可控副本。使用者同意交付不能替代對輸出及附件的檢查。
5. Agent 執行前與信任環境內的工具必須遵守網站與目錄邊界。平台不能攔截自管主機上的任意本機行為。能力檢查只證明當下的可用性，對高敏感站台可停用委派。若管理員已撤銷權限，既有任務不得藉重新連線領取新帳密或取得發佈資格。

## 3. 證據與發佈

附件沿用 Server 儲存與存取控制，另設 PUT B/attempts/{id}/artifacts/{artifactId}，核對個體、租約、大小、類型、內容摘要與實際位元組。以固定 ID 加摘要去重，衝突拒絕。禁止以外部 URL 代替附件。先入隔離區，經遮蔽與完整性核對後提供授權讀取，無法確認安全的 trace 或錄影不公開。

```json
{
  "submitId": "s-1", "attemptId": "a-9", "leaseId": "l-1", "generation": 1,
  "kind": "evidence",
  "evidence": {
    "workspaceId": "ws-7", "runId": "run-8", "instanceId": "bridge-4",
    "stage": "validate", "revision": 17, "bundleHash": "sha256:cd",
    "scriptHash": "sha256:ef", "environmentHash": "sha256:ab",
    "scopeRevision": 5, "policyRevision": 3, "challenge": "nonce-1",
    "playwright": "1.55.0", "browser": "chromium", "browserVersion": "140",
    "startedAt": "2026-12-17T07:00:10Z", "endedAt": "2026-12-17T07:00:40Z",
    "status": "passed", "tests": [{"id": "cart", "status": "passed", "assertions": [{"id": "total", "status": "passed"}]}],
    "artifacts": [{"id": "report", "kind": "report", "sha256": "sha256:aa", "bytes": 1224}]
  }
}
```

- kind=candidate 僅允許現有候選稿欄位，拒絕 validated、proof、selfTest。kind=evidence 只允許被核發相符執行任務的收集器。文字回覆無效。由 Whippet 在驗證前固定預期測試與必要斷言清單，無法獨立比對時標示待複驗。收件時核對起訖、測試清單、固定腳本與引用、環境、附件、報告內結果及當前權限。失敗含去識別錯誤與可用診斷，缺必要報告、空集合、漏測、必要斷言跳過或衝突皆不可採認。
- 結果收件、驗證成功、允許發佈是三個狀態。保存 accepted、failed、rejected、stale、requires_recheck 及理由。僅 validate 階段有效成功且滿足複驗政策才可作發佈證據。發佈交易重鎖當前 revision、模組集合、摘要、帳號與範圍版本、證據及使用者授權；任何不同整批拒絕。
- 結果不明先查原收據。重複 submitId 只回相同收據，已提交後的異內容或不同 submitId 不可改寫。遲到或取消後結果只存稽核，禁止觸發後續驗證或發佈。

### 實作形狀（2026-12-18，AA-11）

- 附件 `PUT B/attempts/{id}/artifacts/{artifactId}?sha256=…&leaseId=…&generation=…`，kind 由 Content-Type 推導，本文為實際位元組。
- 正式驗證 task 含 `sealedScript`（計畫語法）或 `files`（Playwright bundle）、`executionScope.stage`（validate 或 release_run）及 `c1.<hex>` 格式 challenge。
- Playwright 預期集合於核發時固定：僅頂層 `test('字面量', …)` 與其體內直線 `expect`／`expect.soft`／`expect.poll` 可獨立比對，id 依序為 `t1..tn`、`a1..ak`。含 describe、only、skip、hooks、迴圈、分支、helper 或測試外 expect 者標 requires_recheck；實際 expect 多於凍結者為 expectation_mismatch。
- 證據 JSON 的摘要帶 `sha256:` 前綴，資料庫存 64 位 hex。Server 依採認結果寫入 results.json 與 report.html。
- release_run 證據不是發佈證明，不要求複驗，也不比對草稿 revision。

## 4. 錯誤處置

沿用 error.code、error.message，增加 traceId、retryable 與可公開的 reason、params，429 加 Retry-After。`reason` 為[訊息代碼](whippet-v1.md#訊息代碼)。下表為 Whippet 端分類，Corgi 原碼另存去識別診斷。

| HTTP | 代表代碼 | 處置 |
| --- | --- | --- |
| 400 / 422 | invalid_request、unsupported_protocol、evidence_invalid | 修正輸入或重新驗證，不回原始機密 |
| 401 / 403 / 404 | invalid_identity、grant_revoked、not_found | 停止存取，範圍外不揭露資源 |
| 409 | revision_conflict、lease_stale、not_configured、idempotency_conflict、unknown_result | 按原因重讀設定、等待別名發布或對帳，禁止盲重送 |
| 429 / 503 | capacity_busy、source_offline、provider_unavailable | 尚未受理才可依期限等待。已送出但不確定結果先對帳 |
