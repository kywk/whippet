# Corgi Go SDK

[取得與 Gateway 同版的 SDK](../../docs/guides/subproject-consumer.md) · [子案範例](../../examples/subproject/go/README.md) · [HTTP 契約](../../contracts/http-v1.md)。子案由母案繼承需求，無須另行註冊 Manifest。

支援 [Manifest 1.0 與註冊](../../docs/requirements/consumer-registration/sdk.md)的離線驗證、握手、比對與增量補送，固定配給版本送件及[可用性心跳](../../docs/requirements/consumer-registration/heartbeat.md)。需要支援 CR4 契約的 Gateway。

Go 1.23 以上，YAML、離線 JSON Schema 與安全開檔套件版本見 [go.mod](go.mod)。完整驗收使用 Go 1.25 以上的 `testing/synctest` 虛擬時鐘。實驗環境從同一提交的 sdks/go 模組引入，見[本機模組設定](../../docs/guides/subproject-consumer.md#go)。

## 離線驗證 Manifest 1.0

`Validate` 不需要端點或憑證。從 `sdks/go` 執行 `env -u GOROOT go test -run 'Manifest|ConsumerRegistration|ExampleValidate' .` 可驗證 [CR01 共用向量](../../integration/testdata/consumer-registration/README.md)及[程式化範例](manifest_test.go)。

```go
m, err := corgi.Validate(corgi.ManifestInput{Path: "corgi.yaml"})
if err != nil { return err }
fmt.Println(m.Normalization, m.ManifestHash)
for _, agent := range m.Agents {
    fmt.Println(agent.Name, agent.Required, agent.RequirementHash)
}
```

`Path` 與 `Document` 擇一。JSON 與單文件 YAML 採 UTF-8。檔案中的 `file` 相對於清單所在目錄，可另用 `ResourceRoot` 縮小允許範圍。程式化宣告若使用 `file`，必須明訂根目錄。以下範例從該目錄讀取正文。

```go
m, err := corgi.Validate(corgi.ManifestInput{
    ResourceRoot: "skills",
    Document: &corgi.ManifestDocument{
        ManifestVersion: "1.0", Project: "accounting", Namespace: "erp",
        Skills: []corgi.ManifestResource{{Name: "check", File: "check.md"}},
        Agents: []corgi.ManifestAgent{{
            Name: "invoice-reviewer",
            RequiredSkills: []any{"erp.check", corgi.ManifestReference{
                Name: "shared.read", Version: "^0.2.3",
            }},
        }},
    },
})
if err != nil { return err }
for _, resource := range m.Resources {
    fmt.Println(resource.Kind, resource.Name, resource.ContentHash)
}
```

- `Project` 接受 Slug、正式 ID 或 `ManifestProject`。Agent 的 `Required` 省略時為 true。nil 清單省略，明列空清單會保留。內嵌 Schema 的精確小數請用 `json.Number`，避免呼叫前先被浮點數四捨五入。只允許文件內片段參照。
- [Manifest 規格](../../docs/requirements/consumer-registration/manifest.md)限制 100 個 Agent、200 個 Skill、50 個 Harness、每篇正文 32 KiB。原檔、展開後緊湊 JSON 和正規化完整 JSON 各限 2 MiB。正文保留換行與空白。用 `m.TextSHA256(resource)` 取得原文純十六進位摘要。
- `m.Canonical()` 回傳計算 manifestHash 的四鍵 JSON。`m.HandshakeProject("manifest")` 或 `"hybrid"` 產生握手的單一 ProjectRequest。`m.Registration(missing)` 只替握手列出的 `[]corgi.ResourceIndex` 附上正文與行為，保留完整索引。兩者只產生 JSON，不送出請求。避免記錄含正文的資料。
- 驗證失敗用 `var e *corgi.SDKError` 和 `errors.As(err, &e)` 讀取 `ConfigurationError` 與 `Code`。修正設定後再試。離線驗證檢查本地循環、欄位和版本語法，正式 ID 與 Slug 的一致性、外部缺件、版本解析與授權由 Gateway 判定。

## 比對、申請與背景連線

`Plan` 和 `Register` 都先在本機驗證所有設定與檔案，再逐專案呼叫 `POST /v1/handshake`，結束後不啟動輪詢。每次只送一個專案物件，協定與清單版本均為 `1.0`，必要能力為 `agent_bindings`，選用能力為 `incremental_sync`。只接受新版 Gateway。舊字串陣列握手已移除。

```go
opts := corgi.Options{
    Endpoint: os.Getenv("CORGI_ENDPOINT"),
    APIKey: os.Getenv("CORGI_API_KEY"),
    Manifest: &corgi.ManifestInput{Path: "corgi.yaml"},
}
plan, err := corgi.Plan(ctx, opts)
if err != nil { return err }
for _, p := range plan.Projects {
    fmt.Println(plan.Workspace.Name, p.ID, p.AccessClient, len(p.Missing))
    for _, a := range p.Agents {
        fmt.Println(a.Name, a.Registration, a.Reason)
    }
}

// 明確申請時會重新比對，僅補送這次缺少的正文。
result, err := corgi.Register(ctx, opts)
if err != nil { return err }
for _, p := range result.Projects {
    if reg := p.Registration; reg != nil {
        for _, item := range reg.Items {
            fmt.Println(reg.RegistrationID, item.Name, item.Status, item.ActionRequired)
        }
    }
}
```

- `Plan` 唯讀。握手送完整需求、資源索引與摘要，不含正文或路徑。`Register` 以正式 ID 呼叫 `POST /v1/projects/{id}/registrations`，保留原始 Project 宣告和完整索引。只為種類、名稱和摘要完全相符的缺件附正文與行為。201 新建或 200 沿用都可能仍在審核。
- `PlanResult` 和 `RegistrationResult` 保留 Workspace、API Key 名稱與期限、支援及協商能力。專案含名稱、可為 nil 的 Slug 與 ParentProjectID、Access Client、權限、需求、缺件及逐項錯誤。多專案失敗時仍可讀取其他結果，`Index` 對應設定順序。請分別檢查結果、專案和申請的 `Errors`，以及各需求和項目的 `Error`。
- 控制請求預設每次最多 5 秒，每個握手或補送最多嘗試 3 次，`MaxAttempts: 1` 關閉重試。暫時網路錯誤或可重試的 429、502–504 以相同身分和內容重送，預設從 5 秒倍增，抖動 ±10%，取回應正文及標頭 `Retry-After` 較長者。取消或逾時會停止後續嘗試，已受理的申請仍保留。
- 使用 `errors.As(err, &sdkErr)`（`var sdkErr *corgi.SDKError`）讀取 Category、Code、Message、Reasons、ActionRequired、TraceID、Retryable 和 RetryAfter（秒）。HTTP 200 仍可能有專案拒絕或逐項錯誤。不要記錄憑證或補送正文。

### 來源與註冊策略

`Connect` 完成本地檢查就回傳，背景逐專案並行握手。只帶 `Projects: []string{"accounting"}` 預設為 `discover`，提供單一 `Manifest` 預設為 `manifest`。多專案可改用 `ProjectOptions`，各項可覆寫全域 `Source` 和 `Registration`。

```go
client, err := corgi.Connect(ctx, corgi.Options{
    Endpoint: os.Getenv("CORGI_ENDPOINT"),
    APIKey: os.Getenv("CORGI_API_KEY"),
    ProjectOptions: []corgi.ProjectOptions{
        {Manifest: &corgi.ManifestInput{Path: "corgi.yaml"}, Registration: "verify-only"},
        {Ref: "support", Source: "discover"},
    },
})
if err != nil { return err }
defer client.Close()

p := client.Project("accounting") // corgi.yaml 的 project
wait, cancel := context.WithTimeout(ctx, 10*time.Second)
defer cancel()
if err := p.Agent("invoice-reviewer").WaitUntilAvailable(wait); err != nil { return err }
snapshot, err := p.Result()
if err != nil { return err }
for _, a := range snapshot.Agents {
    fmt.Println(a.Name, a.Registration, p.Agent(a.Name).Status().Reason)
}
```

| 來源 | 需求範圍 |
| --- | --- |
| `discover` | 必須有 discover，只探索已授權配給，沒有清單可補送 |
| `manifest` | 只精查宣告，無 discover 仍可依自身授權比對。未保存需求依宣告順序保留為 unassigned |
| `hybrid` | 必須有 discover，合併宣告與探索。同名異版回版本衝突，禁止覆蓋 |

預設 `auto` 在授權範圍內補送缺件或尚未配給的需求。僅待審或已拒絕的需求不會自動重開。`verify-only` 只比對，明確呼叫 `Register` 會在網路請求前回 ConfigurationError。部署可分開使用同一 Access Client 的申請 Key 與執行 Key。

### 狀態與執行限制

- `Project(ref)` 只查本機，未設定回 nil。單專案可用 `Project("")` 或 `client.Agent(name)`，多專案必須明選。ID 與 Slug 解析為相同專案後共用狀態。`client.Projects().Open(ctx, ref)` 可加入探索專案或重驗被拒絕的專案。
- `p.Result()` 回傳最近一次比對、同步與申請結果的副本。要判定當下能否送件，讀取 `agent.Status()`。它會套用本機期限、專案狀態和派工限制。`Info()`、`Capabilities()` 都回傳副本。
- Client、Project、Agent 均提供 `WaitUntilAvailable(ctx)` 和 `WaitUntilReady(ctx)`。前者可接受排隊，後者等待立即執行。整體等待只納入 Manifest 必要項目，無必要項目時仍等專案握手完成。探索模式請直接等待指定 Agent。逾時或取消只結束該次等待，從 `Status().UnavailableAgents`、`UnreadyAgents` 查看未達標清單。拒絕或失權可用 `errors.As` 讀取 SDKError。
- `IsOnline()` 只在 online 回真。忙碌仍可能在線且可送件。離線或 unknown 只有 Gateway 明示 allowQueue 且 available 才可送件。設 `RequireOnline: true` 可禁止離線排隊。送件與串流每次都確認身分和有效配給，遇版本衝突先阻擋該需求，等重新同步。
- `HeartbeatProfile` 可設在 Options 或個別 ProjectOptions。預設 standard 10 秒，realtime 5 秒，background 30 秒。每個正式 Project 共用一次請求，探索用 GET 和 ETag，有宣告用 POST 精查。主動 `Refresh(ctx)` 與背景請求共用，取消等待不終止其他使用者的同步。每次最多 5 秒，失敗從 5 秒倍增至 60 秒，間隔抖動 ±10%，遵循服務端下限與 Retry-After。
- `client.Status().State` 和 `p.Status().Connection` 顯示連線狀態。失敗先轉 Degraded，標準模式 30 秒無成功回應轉 Disconnected，background 預設 39 秒。在線證據最多 30 秒，可用性最多 90 秒，會扣除往返時間，304 不延長證據。失聯時轉 unknown 不會觸發 offline。401 或 Key 到期會讓全部專案失效。
- 預設不回報個體。可設 `ReportInstance: true`，每程序共用隨機 UUID，附 SDK 語言、版本和適用的 Manifest 摘要。選填 AppName、AppVersion 限 1–64 個 ASCII 英數、點、底線或連字號。
- `client.Subscribe(fn)` 依變化送出 connectionChanged、projectStatusChanged、agentStatusChanged、registrationChanged、bindingChanged。Agent 可訂閱 statusChanged、online、offline、available、unavailable。每個訂閱依序非同步處理，取消訂閱會丟棄未處理事件。服務結束呼叫 Close 或取消 Connect 的 ctx，停止心跳並釋放等待者。

```go
off := p.Agent("invoice-reviewer").Subscribe(func(e corgi.StatusEvent) {
    fmt.Println(e.Type, e.Before.Online, e.After.Online, e.Reason)
})
defer off()
if err := p.Refresh(ctx); err != nil { return err }
```

### 更新 Manifest

檔案變動不會自動換版。以下沿用前面的 Project。單專案也可直接呼叫 `client.ReloadManifest`。參見[可編譯範例](native_example_test.go)。

```go
diff, err := p.ReloadManifest(ctx, corgi.ManifestInput{Path: "next.yaml"}, corgi.WhenApproved)
if err != nil { return err }
fmt.Println(diff.Added, diff.Changed, diff.Removed, diff.ResourcesChanged)
s := p.Agent("invoice-reviewer").Info()
fmt.Println(s.ActiveRevision, s.DesiredRevision, s.PendingApproval, s.DesiredReason)
```

- 先驗證本機設定與已知範圍，失敗保留原設定。成功後重新握手，沿用原註冊策略。原本只探索的專案載入清單後採 manifest，hybrid 仍合併探索。移除的需求不再以舊版接新件。
- `corgi.WhenApproved`（或空字串）保留每一項仍有效的舊配給，核准啟用後逐項切換。`ManifestHash` 表示實際送件用的清單，`DesiredManifestHash` 是目標清單。尚未核發的版本可能為零。等待會檢查目前使用中的配給。需要新版才可送的程序應指定 `corgi.Immediate`，待審期間無法使用該項目。
- 精查每次只能指定一份清單。新舊版本並存時，同一排程輪流更新目標清單、仍接件或尚有未完成任務的舊清單。版本愈多，每版間隔愈長。證據過期會暫停送件。只有資源、沒有 Agent 的 manifest 無法建立精查選取條件，改用唯讀握手重新比對，不補送。
- `Diff.Changed` 依個別需求摘要判定。只修改資源正文時，請同時檢查 `ResourcesChanged` 和整份摘要 `Before`、`After`。

### 原生送件、串流與續行

接續上面的 `p`，以 Manifest 需求名稱選取 Agent。新件需要 `invoke`，續行需要 `resume`。可編譯的[完整範例](native_example_test.go)示範兩種來源。

```go
agent := p.Agent("invoice-reviewer")
task, err := agent.SendMessage(ctx, corgi.SendMessageRequest{
    Message: corgi.Message{Parts: []corgi.Part{corgi.NewTextPart("檢查發票必填欄位")}},
})
if err != nil { return err }
if task.Status.State == "input_required" {
    task, err = agent.ResumeInput(ctx, task.ID, task.ContextID, map[string]any{"currency": "TWD"})
    if err != nil { return err }
}
fmt.Println(task.ID, task.Status.State, task.Output)
```

- `SendMessage` 呼叫 `POST /v1/projects/{projectId}/messages:send`。只接受一個文字或 JSON 物件 Part，不接受 A2A configuration、metadata 或附件。SDK 帶入正式專案 ID、需求名稱、配給 ID 與版本，有 Manifest 時附摘要。回應的 `taskId`、`contextId`、`status`、`output` 分別對應 `Task.ID`、`ContextID`、`Status.State`、`Output`。
- `StreamMessage` 呼叫同專案的 `messages:stream`。每個 SSE data 都從 `stream.Event().Task` 讀取，迴圈結束檢查 `stream.Err()` 並關閉串流。`SendAndWait` 讀到串流結束並回傳最後一個 Task。斷線不自動重送。
- 專案模式用 `agent.GetTask(ctx, task.ID)`（read）及 `agent.CancelTask(ctx, task.ID)`（cancel）依原需求名讀取原生 Task。取消只送一次，回 `cancelling` 時按需輪詢，重複取消維持終態。403 檢查現權，404 `task_not_found` 核對專案、身分和需求名稱。保留 `SDKError.TraceID`。獨立 A2A 仍使用對方的任務路徑。
- `ResumeInput` 產生新的 messageId。也可以在兩種送件的 `Message` 同時指定原 `TaskID` 與 `ContextID`。SDK 在同一連線、同一專案記住未完成任務的配給，換版後續行仍帶原摘要和配給版本，找不到原任務、證據過期或原版失效時拒絕續行。跨連線不保留。Gateway 每次重新驗權。
- 未指定 `MessageID` 時自動產生 UUID。一般送件暫時失敗預設最多重試三次，固定內容、身分與版本，取標頭和正文的較長等待時間。可設 `RetryPolicy: &corgi.RetryPolicy{DisableRetries: true}`。版本衝突或撤銷不換版重送。以 `errors.As` 讀取 `*corgi.SDKError`，HTTP 失敗也可用 `corgi.IsAPIError`。

## 子專案建立、查詢與執行

使用有 `discover` 的母案 Key。建立另需管理員對該母案的來源 Access Client 開權，預設關閉。母案握手的 `ParentProjectID` 仍為 nil，`Permissions.CreateSubproject` 可為 true。Gateway 每次重新驗權。已用 `Connect` 選案時，直接用 `p.Subprojects()` 共用母案連線。只做建立與查詢時，以下入口不啟動握手或心跳。

```go
children, err := corgi.NewSubprojectClient(ctx, corgi.Options{
    Endpoint: os.Getenv("CORGI_ENDPOINT"), APIKey: os.Getenv("CORGI_API_KEY"),
    Projects: []string{"testing"}, // 母案 Slug 或正式 ID
})
if err != nil { return err }
req := corgi.CreateSubprojectRequest{
    ExternalProjectID: "WS-001", Name: "結帳流程測試",
    IdempotencyKey: "create-1", // 使用已保存的本次操作識別碼
}
created, err := children.CreateSubproject(ctx, req)
if err != nil { return err }
found, err := children.Subproject(ctx, req.ExternalProjectID)
if err != nil { return err }
detail, err := children.GetSubproject(ctx, found.ID)
if err != nil { return err }
fmt.Println(created.ID, detail.Status, detail.Configured, detail.Total)
```

- 外部 ID 區分大小寫，完整符合 `[A-Za-z0-9_.-]{1,128}`，含 `.` 和 `..`。名稱限 256 個 UTF-8 位元組。新建 201 與重送 200 都回摘要。新案為 `PENDING_CONFIGURATION`，詳情的 `Agents` 只含可見需求，未配置時查看 `Reason` 和 `Error`。
- `ListSubprojects(ctx, corgi.ListSubprojectsQuery{Status: "PENDING_CONFIGURATION", Limit: 50})` 支援 `ExternalProjectID` 精確篩選。預設 50、上限 100，下一頁保持相同篩選並把 `*page.NextCursor` 傳給 `Cursor`，nil 表示末頁。`Subproject` 查無可見項目回 `project_inaccessible`，`GetSubproject` 只收正式子案 ID。
- 省略冪等鍵時每次建立呼叫產生一個 UUID。自動重試沿用原鍵與本文，暫時斷線、429 和 502–504 依 `RetryPolicy` 預設最多重試 3 次，遵守 `Retry-After`。用 context 設定整體期限。跨呼叫或重啟需自行保存原鍵與請求，結果未知時先用原外部 ID 查詢。不要改用新 ID。
- 用 `errors.As` 讀取 `*corgi.SDKError` 的 `Code`、已知的 `ExternalProjectID`、`Retryable` 和 `RetryAfter`（秒），HTTP 錯誤另可用 `corgi.IsAPIError`。403 檢查建立權，404 不區分失權和不存在。409 的 `idempotency_conflict`、`external_project_id_conflict`、`invalid_state` 或 `subproject_limit_exceeded` 均不自動重試。

從儲存庫根目錄注入 `CORGI_ENDPOINT`、`CORGI_API_KEY`、`CORGI_PARENT`、`CORGI_EXTERNAL_ID` 後執行 `bash examples/subproject/go/run.sh`。[範例](../../examples/subproject/go/main.go)只允許 HTTPS 或測試用 loopback HTTP。選一個新的外部 ID，建立、重送、精確查詢與詳情須回同一個待配置子案，成功只印出正式 ID。

### 批查、更名與封存

`SubprojectStatuses` 一次接受 1–100 個外部 ID，按原順序保留重複項。每列的 `Index` 從 0 起算，只有 `Subproject` 或 `Error` 其中一個有值。不存在、失權及明拒均回該列的 `project_inaccessible`。批查、更名、封存都不會開啟子案或啟動心跳。

```go
rows, err := children.SubprojectStatuses(ctx, []string{"WS-001", "missing", "WS-001"})
if err != nil { return err }
if rows[0].Error != nil { return rows[0].Error }
child := rows[0].Subproject
renamed, err := children.Rename(ctx, child.ID, "Reviewed", child.Revision)
if err != nil { return err }
if confirmed && renamed.Permissions.Archive {
    _, err = children.Archive(ctx, renamed.ID, "審查完成", renamed.Revision)
    if err != nil { return err }
}
```

更名限已獲更名權的建立者，封存權預設關閉。兩者都傳正式子案 ID 及預期修訂，失敗不自動重送。409 `revision_conflict` 需重讀再確認。封存不可逆，保留外部 ID。已開啟的子案按心跳修訂和可見需求更新，收到封存摘要或存取拒絕後會清除可用快照，丟棄遲到心跳。請關閉所有參照，恢復授權後重新開啟。

### 追蹤與送件

已有外部 ID 時直接開啟，無須重新建立。同一個 `children` 可同時開啟多案。每次 `Open` 等待 discover 握手，待配置也能開啟。選案只傳母案與外部 ID，子案不能寫入 Manifest。若已有正式子案 ID，也可用一般 `Connect` 的 `Projects` 選取，生命週期跟隨連線。

```go
child, err := children.Open(ctx, externalID)
if err != nil { return err }
defer child.Close()
snapshot, err := child.Status(ctx)
if err != nil { return err }
for _, agent := range snapshot.Agents {
    if agent.Name != "writer" || !agent.Available { continue }
    task, err := child.Invoke(ctx, agent.Name, corgi.SendMessageRequest{
        Message: corgi.Message{Parts: []corgi.Part{
            corgi.NewDataPart(map[string]string{"note_id": "welcome"}),
        }},
    })
    if err != nil { return err }
    fmt.Println(task.ID)
}
```

- `Status(ctx)` 讀取即時詳情。狀態包含 `PENDING_CONFIGURATION`、`PARTIALLY_AVAILABLE`、`AVAILABLE`、`UNAVAILABLE`、`SUSPENDED`、`ARCHIVED`。部分可用時逐項檢查 `Available` 和 `Reason`。
- 送件使用握手與心跳取得的配給。管理員變更後可用 `child.Refresh(ctx)` 主動更新，與進行中的心跳合併。同一連線同一正式 ID 共用排程，預設約 10 秒一次。304 不延長證據。最後一個參照關閉即停止追蹤，伺服器設定保留。取消 `NewSubprojectClient` 的 context 可一併停止全部子案。
- 送件仍會重新驗權。子案送件不自動重試，也不改送母案。未配給時 `SDKError.Code` 為 `agent_not_configured`，保留 `ExternalProjectID`、`AgentName` 和 `Retryable=false`。`HTTPStatus` 在本地拒絕時為 0，Gateway 拒絕未配給時為 409。401 會讓同一連線的所有專案失效。

移轉待決期間仍可使用原配給。接受後沿用原 Key、外部 ID 及已開啟的 `child`，依序呼叫 `child.Refresh(ctx)` 和 `child.Status(ctx)`。待配置時停止送件，當地重配啟用後再刷新，確認需求可用才以 `Invoke` 送新件。移回來源也須重配。SP5 的 A2A 歷史查詢依原主體和目前讀權判定，勿沿用舊對話或訂閱。詳見 [SP4 範例](../../examples/subproject/go/README.md#sp4-跨工作區往返)。

舊查詢晚到可能回 `stale_snapshot`，失效的心跳可能回 `context.Canceled`。仍需要狀態且呼叫端尚未取消時可重新查詢。明拒與撤權優先，輪替時關閉舊參照並以新 Key 建立 Client。

整合測試另設 `CORGI_SP2_LIVE=1`。範例建立原外部 ID 及加上 `-B` 的兩案，印出 `SP2_CREATED`。測試端為兩案各自啟用 writer 後輸入 `ENABLED`。範例檢查 reviewer 未配置、兩案各送一次 writer，印出 `SP2_SENT` 與任務 ID。輸入 `CLOSE` 釋放心跳，看到 `SP2_CLOSED` 後輸入 `EXIT`。

### SP7 以需求名讀回任務

保存母案、外部 ID、需求名與 taskId。程序重啟後用原主體建立 Client 並重新 Open。以下操作均接受選填的 `...corgi.CallOption`，每次呼叫只送一次，不需要記憶體中的配給或接新件的資格。

```go
child, err := children.Open(ctx, externalID)
if err != nil { return err }
defer child.Close()
task, err := child.GetTask(ctx, "writer", taskID)
if err != nil { return err }
if r := task.ExecutionReceipt; r != nil {
    valid, err := child.VerifyReceipt(ctx, "writer", task.ID, *r)
    if err != nil { return err }
    if !valid || r.ResultDigest != expectedDigest { return errors.New("結果未通過查核") }
}
```

- `Invoke` 回當下快照，可能直接 completed。用 `task.Status.State.IsInProgress()` 判斷 queued、working、cancelling，按需以 GetTask 輪詢。具 read 才能取得可內嵌的 Output 與可選的 ExecutionReceipt。缺回條時不能採認為節點執行證據。上例的 expectedDigest 為預期結果的小寫十六進位 SHA-256。查核失敗會回 403 `receipt_invalid` 或 410 `receipt_expired`。
- `child.CancelTask(ctx, "writer", taskID)` 需 cancel，重複取消已終態任務會回原狀態。錯名、跨案或他人任務回 404 `task_not_found`。403 `project_inaccessible` 或 `task_action_denied` 請查現權。409 `task_project_transferred` 或 `task_binding_changed` 表示移轉或配給變更，停止輪詢，不改送新目標。從 `SDKError` 讀取 HTTPStatus、Code 與 TraceID。
- `Invoke` 和 `InvokeStream` 預設不宣告工具。可在 SendMessageRequest 設 `ConsumerTools: []corgi.ConsumerTool{{Name: "lookup", Execution: "consumer"}}`。串流用完請 Close。input_required 且 ToolCall 非空時，消費端自行核對 Name 與 Arguments、驗權、去重、執行及稽核。僅使用受管帳密，不在任務中傳秘密。
- 具 resume 權才能以 `child.SubmitToolResult(ctx, "writer", task.ID, corgi.ToolResult{ToolCallID: task.ToolCall.ToolCallID, MessageID: messageID, Status: "completed", Output: result})` 回填。失敗填 failed。完全相同的重送回原結果，衝突回 409 `tool_result_conflict`，未核准回 403 `tool_not_allowed`。回填不能證明節點執行。
- `child.GetTaskResources(ctx, "writer", taskID)` 需 read。將 Skills 的 Name、Version、ManifestSHA256、Loaded 與 Files 各 Path、SHA256 對照管理端核准的套件。409 `resource_load_unverified` 或 `resource_digest_mismatch` 時不可採認。Manifest 維持單正文。

## 獨立標準 A2A

使用 `NewClient` 加上完整名片或 HTTP+JSON 網址，不經 Corgi 握手。可用 `StaticTokenProvider` 或 `NewOAuthClientCredentialsProvider`，也可用 `WithToken` 傳入單次委派權杖。此模式不追蹤 Gateway 的可用性。直連及名片中的介面網址不得指向 Corgi 專案的發布別名路由。

```go
direct, err := corgi.NewClient(corgi.Config{
    TokenProvider: corgi.StaticTokenProvider(os.Getenv("ACCESS_TOKEN")),
})
if err != nil { return err }
agent, err := direct.FromCardURL("https://agent.example.invalid/.well-known/agent-card.json")
// 已知介面時可改用 direct.FromHTTPBaseURL("https://agent.example.invalid/http")
if err != nil { return err }
task, err := agent.SendMessage(ctx, req, corgi.WithToken(userAccessToken))
```

## 串流、成果與錯誤處理

### 外部 A2A 的 SSE 串流與訂閱

```go
stream, err := agent.StreamMessage(ctx, corgi.SendMessageRequest{
	Message: corgi.Message{
		Parts: []corgi.Part{corgi.NewDataPart(map[string]any{"text": "週五完成報告"})},
	},
})
if err != nil {
	log.Fatal(err)
}
defer stream.Close()

for stream.Next() {
	ev := stream.Event()
	switch {
	case ev.Task != nil:
		fmt.Println("Initial task:", ev.Task.ID, ev.Task.Status.State)
	case ev.ArtifactUpdate != nil:
		fmt.Println("Artifact:", ev.ArtifactUpdate.Artifact.ArtifactID)
	case ev.StatusUpdate != nil:
		fmt.Println("Status:", ev.StatusUpdate.Status.State)
	}
}
if err := stream.Err(); err != nil {
	log.Fatal(err)
}
```

### 下載受保護大檔

```go
dl, err := agent.DownloadArtifact(ctx, signedDownloadURL)
if err != nil {
	log.Fatal(err)
}
fmt.Println(dl.ContentType, dl.ContentDisposition, len(dl.Data))
```

### 統一錯誤處理

A2A 與既有業務操作的非 2xx 回應解析為 `*corgi.APIError`，同時支援 Corgi Gateway `{"error":{"code","message"}}` 與 A2A 錯誤格式：

```go
if apiErr, ok := corgi.IsAPIError(err); ok {
	fmt.Printf("HTTP %d code=%s retryable=%v retryAfter=%v\n",
		apiErr.StatusCode, apiErr.Code, apiErr.Retryable, apiErr.RetryAfter)
}
```

## 管理面子套件（`sdks/go/admin`）

僅有 `settings.read` 時，Key 清單回傳[遮罩摘要](../../contracts/http-v1.md#管理清單的唯讀欄位)。若 `key.LineageID == ""`，僅顯示名稱、狀態與可見專案。不可將列 ID 當成譜系或用空的動作與目標覆寫授權。

用 `ListAccessClients(ctx, workspaceID)` 讀取 Workspace 身分與整體 revision。更新時沿用 Key 的 Grant 結構，明列完整授權，衝突時重新讀取並核對變更。以下以既有身分為例。

```go
page, err := adminClient.ListAccessClients(ctx, workspaceID)
if err != nil { return err }
for _, item := range page.Items {
    if item.AccessClient == selectedID {
        _, err = adminClient.PutAccessClient(ctx, workspaceID, selectedID, admin.PutAccessClientRequest{
            Name: item.Name, Enabled: true, Grants: item.Grants, Revision: page.Revision,
        })
        return err
    }
}
```

新建 Key、申請及 OAuth 消費端時，省略 `AccessClient` 會建立獨立身分。只有明確指定相同 ID 才共用身分，例如在下方核發前設定 `req.AccessClient = selectedID`。從 `issued.Key.AccessClient`、Key 詳情、申請或 Consumer 回應核對歸屬。授權取身分與憑證的交集，新增動作為 `requestAgent`、`registerSkill` 和 `registerHarness`。

管理面操作請獨立匯入 `github.com/whippet/corgi/sdks/go/admin`，支援 Bearer Token 或 Session Cookie（自動保存與附帶 `gateway_admin_session`）：

```go
import (
	"context"
	"github.com/whippet/corgi/sdks/go/admin"
)

func issue(ctx context.Context, workspaceID, projectID, ownerID, password string, save func(string) error) error {
	adminClient, err := admin.NewClient(admin.Config{
		BaseURL: "https://gateway.example.invalid/corgi",
		Origin:  "https://admin.example.invalid",
	})

	if err != nil {
		return err
	}
	// LDAP 登入（自動記錄 gateway_admin_session cookie）
	_, err = adminClient.LoginWithLDAP(ctx, "operator", password)
	if err != nil {
		return err
	}
	defer adminClient.Logout(ctx)

	// 登錄 OAuth 消費端
	_, err = adminClient.PutConsumer(ctx, workspaceID, projectID, "notes-web", admin.PutConsumerRequest{
		Issuer:   "https://idp.example",
		ClientID: "notes-web",
		Enabled:  true,
		Actions:  []string{"discover", "invoke", "read", "resume", "cancel"},
		Targets:  []string{"notes-summary"},
	})

	if err != nil {
		return err
	}

	// 非正式環境直接核發。projectID 必須是正式 ID。
	page, err := adminClient.ListKeys(ctx, workspaceID, "")
	if err != nil {
		return err
	}
	req := admin.CreateKeyRequest{
		Name: "notes-dev", Environment: "non_prod",
		Owner: ownerID, OwningTeam: "notes-team", Revision: page.Revision,
		Grants: []admin.Grant{{
			ProjectID: projectID, Enabled: true,
			Actions: []string{"discover", "invoke", "read"},
			Targets: []string{"notes-summary"},
		}},
	}
	issued, err := adminClient.CreateKey(ctx, workspaceID, req)
	if err != nil {
		return err
	}
	// 將 issued.Token 直接交給機密儲存服務，不記錄到日誌。
	return save(issued.Token)
}
```

- Workspace 前綴為 `/v1/admin/workspaces/{workspace}`。透過 `GetKey` 取得最新 revision，使用 `UpdateKey` 更新 `/api-keys/{lineage}`。省略 Grants 保留授權，傳入 `&grants` 會整份取代。若要撤回全部專案授權，使用 `grants := []admin.Grant{}` 並傳 `&grants`。勿傳指向 nil 切片的指標，這會序列化成 Gateway 拒絕的 `null`。核發時至少啟用一個 active 專案。OAuth 登錄另用 `PutConsumer`。
- 正式環境用 `CreateKeyRequest(ctx, workspaceID, req)` 申請，環境改為 `prod`。`ListKeyRequests(ctx, workspaceID, admin.ListKeyRequestsQuery{Status:"pending"})` 查同一 Workspace 的 `/key-requests`。由另一位管理員以 `ApproveKeyRequest` 或 `RejectKeyRequest` 覆核。
- 正式領取由具 `key.issue` 的原申請人使用核准單 ID 呼叫 `POST /key-requests/{request_id}/issue`，帶最新 Workspace `revision`。例如 `issued, err := requester.IssueKeyRequest(ctx, workspaceID, approved.ID, revision)`，確認 `err == nil` 後將 `issued.Token` 直接存入機密儲存服務，勿記錄明文。成功回 201，非申請人回 404，重複領取回 409。回應遺失時先查申請狀態，勿自動重送。
- 待交接的 Key 由具 `key.issue` 的接手人以自己的身分呼叫 `POST /api-keys/{lineage}/claim`，帶最新 Workspace `revision`。例如 `key, err := successor.ClaimKey(ctx, workspaceID, lineageID, admin.ClaimKeyRequest{Revision: revision, OwningTeam: "ops"})`，成功後核對 `key.Owner`。省略 `OwningTeam`會保留原團隊。成功回 200，僅回傳更新後的 Key，不含 token。
- `RotateKey`、`SuspendKey`、`ResumeKey`、`RevokeKey` 都以譜系操作，影響該 Key 的所有專案。撤銷不可逆。
- `GetProjectAvailability` 與 `GetPublicationAvailability` 讀取開關和 revision。寫入用 `SetProjectAvailability(ctx, workspaceID, projectID, enabled, revision)` 或 `SetPublicationAvailability(ctx, workspaceID, projectID, alias, enabled, revision)`。遇 409 重讀差異，不自動覆寫。

### 子專案管理

管理清單的選填欄位 `latestRejection` 只向可調整政策的工作區管理員提供最近一筆仍保留的建立拒絕時間 `at`（UTC）與錯誤碼 `code`。欄位省略時不能推定從未遭拒。

具 `settings.read` 的管理者以 `adminClient.ListSubprojects(ctx, workspaceID, projectID)` 一次取得母案上限、未封存與待配置數量、Client 政策及子案清單。`LastUsedAt` 可為 nil。寫入限有 `project.write` 的工作區管理員。修訂從 1 開始，兩種更新都回 `Revision` 與 `AuditID`。遇 409 請重讀並核對差異。

```go
overview, err := adminClient.ListSubprojects(ctx, workspaceID, projectID)
if err != nil { return err }
for _, policy := range overview.Clients {
    if policy.AccessClient != selectedID { continue }
    allow := true
    _, err = adminClient.UpdateSubprojectPolicy(ctx, workspaceID, projectID,
        admin.UpdateSubprojectPolicyRequest{
            Revision: overview.Revision, AccessClient: selectedID, CreateSubproject: &allow,
        })
    if err != nil { return err }
    _, err = adminClient.UpdateAccessClientSubprojectPolicy(ctx, workspaceID, selectedID,
        admin.UpdateAccessClientSubprojectPolicyRequest{Revision: policy.Revision, RateLimit: 12})
    if err != nil { return err }
}
```

母案 `Limit` 預設 100，可單獨傳入正整數指標，或與成對的 `AccessClient`、`CreateSubproject` 一起更新。撤權傳入指向 false 的指標。來源 Client 的 `RateLimit` 為正整數，預設跨母案及 Key 合計每 60 秒新增 10 案。

### 固定 Agent 任務成功費預算

以具名管理員的登入工作階段讀取母案當月預算，再用讀到的版本設定硬上限。GET 需要 Workspace 的 `cost.read`，母案跨工作區彙總另需該 Workspace 的 `budget.write`。PUT 需要具名人員同時具備 Workspace 的 `cost.read` 與 `budget.write`，原因不可空白，最多 256 字。版本衝突回 409，請重讀並核對變更。

```go
q := admin.TaskBudgetQuery{Scope: "parent", SubjectID: parentID, Period: "month", Currency: "TWD"}
current, err := adminClient.GetTaskBudget(ctx, workspaceID, q)
if err != nil { return err }
_, err = adminClient.PutTaskBudget(ctx, workspaceID, admin.PutTaskBudgetRequest{
    Scope: q.Scope, SubjectID: q.SubjectID, Period: q.Period, Currency: q.Currency,
    Mode: "hard", LimitMinor: "10000", ExpectedVersion: current.Version, Reason: "核定母案月額度",
})
if err != nil { return err }
```

- `scope` 選 `workspace`、`key`、`parent` 或 `child`，`subject_id` 依序填工作區 ID、來源 Key lineage、母案 ID 或子案 ID。母案池含母案自身，子案只計當地持有期間。只回彙總，明細查 `/v1/admin/costs`。主體 ID 須符合 `^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`。SDK 會在送出前拒絕非法 ID、超過 9223372036854775807 的上限及含空字元的原因。
- UTC 日或月（`day`、`month`）預設查當期，GET 可用 `At`（`*time.Time`） 查歷史。幣別為三碼大寫英文字母。上限、已結算與預留金額均為最小貨幣單位的十進位字串，不換匯，與模型 micros 預算及遠端計量分開。
- 未設定時 `mode=none`、`limit_minor="0"`、`version=0`。`shadow` 只告警。`hard` 超額時原生 `messages:send` 回 409 `task_budget_exhausted`，缺價或幣別不符回 403 `task_price_unavailable`。A2A 兩者均回 403，由 `details` 的 `reason` 區分。從 原生 `SDKError.Code` 與 A2A `APIError.Code` 讀取錯誤碼，SDK 不重試，也不改變連線或 Agent 啟停狀態。

### 跨工作區移轉子案

以下方法使用 `admin.Client` 與具名 Workspace 管理員的登入工作階段。兩端各自驗證 `project.write`。來源管理員以當期子案 ID 預覽，從 `Targets` 選擇目標。每次新申請提供唯一的 `IdempotencyKey`，只在相同內容重送時沿用。預設 `AcceptImmediately=false`，兼任管理員可對 `CanAcceptImmediately` 中的目標設為 true。

```go
preview, err := source.PreviewSubprojectTransfer(ctx, from, childID)
if err != nil { return err }
move, err := source.RequestSubprojectTransfer(ctx, from, childID, admin.SubprojectTransferRequest{
    TargetWorkspaceID: to, Reason: "交由營運團隊管理", IdempotencyKey: requestID,
    Epoch: preview.Epoch, Revision: preview.Revision,
})
if err != nil { return err }

// 目標管理員確認申請後，用申請當刻的版本決定。
decision := admin.SubprojectTransferDecision{
    Epoch: move.Epoch, Revision: move.Revision, Reason: "確認接管",
}
accepted, err := target.AcceptSubprojectTransfer(ctx, to, move.TransferID, decision)
if err != nil { return err }
```

目標可改用 `RejectSubprojectTransfer`，來源可用 `CancelSubprojectTransfer`，兩者同樣傳入本端工作區、移轉 ID 和附理由的決定。相同人、決定、理由與版本可重取原結果。兩端以 `ListSubprojectTransfers(ctx, workspaceID)` 讀取 `Transfers`，狀態為 pending、accepted、rejected 或 cancelled。目標以 accepted 紀錄的 `ProjectID` 在當地重新預覽及配給。移轉紀錄不授予當期管理權。

缺少冪等鍵、空白理由或非正版本會在本機拒絕。伺服器錯誤用 `corgi.IsAPIError(err)` 讀取。409 的 `revision_conflict` 需重新預覽，`idempotency_conflict` 需核對原申請內容，`invalid_state` 先查待決紀錄。401 重新登入，403 核對管理權，404 `project_inaccessible` 核對當期工作區與決定方。

### 預覽與套用子案配給

使用子案所在工作區具 `binding.manage` 的具名管理員會話。先以空的 `Bindings` 預覽需求與當地 `Publications`。選好發布版本後，帶入子案修訂，對實際變更再預覽一次。

```go
change := admin.SubprojectBindingsRequest{
    ProjectID: childID, Revision: revision,
    Bindings: []admin.SubprojectBinding{{
        Name: "writer", PublicationID: publicationID,
        PublicationRevision: publicationRevision, Enabled: true,
    }},
}
preview, err := adminClient.PreviewSubprojectBindings(ctx, workspaceID, change)
if err != nil { return err }
// 顯示 Proposed、Skills、Missing，確認變更後才套用。
if confirmed {
    change.PreviewHash = preview.PreviewHash
    result, err := adminClient.ApplySubprojectBindings(ctx, workspaceID, change)
    if err != nil { return err }
    fmt.Println(result.Revision, result.AuditID)
}
```

單案方法每次最多 100 項。首次明確啟用需求才啟用初始待配置子案。`Enabled` 預設 false。遇 `revision_conflict` 重新讀取並預覽，遇 `invalid_state` 檢查當地資源與需求，兩者都需重新確認。

### 獨立授權與批次配給

- 用 `ListSubprojectGrants(ctx, workspaceID, childID)` 查詢完整來源與旗標。用 `SubprojectAccessImpact(ctx, workspaceID, parentID, accessClient)` 檢查母案撤權會影響哪些子案。
- `CreateSubprojectGrant` 傳 `CreateSubprojectGrantRequest`，指定 `SourceWorkspaceID`、`AccessClient`，內嵌的 `UpdateSubprojectGrantRequest.Revision` 用子案修訂。新增後子案修訂加一。`UpdateSubprojectGrant` 另收 GrantID，改用授權修訂，成功只增加授權修訂。兩者必填理由，完整送出 Independent、Denied、Rename、Archive，未設定的旗標為 false。撤銷獨立權時關閉 Independent，明拒 Denied 優先於衍生及獨立授權。
- 管理端用 `RenameSubproject(ctx, workspaceID, childID, admin.RenameSubprojectRequest{Name: name, Revision: revision})` 更名，或以 `ArchiveSubproject` 搭配 `admin.ArchiveSubprojectRequest{Reason: reason, Revision: revision}` 封存，兩者回傳最新摘要。
- 單案與批次每列的 `admin.SubprojectBindingsRequest.AccessClient` 留空時省略，預設為建立者。指定同工作區已獲獨立授權的來源時，預覽及套用須保留相同的 `AccessClient`。只顯示該來源與建立者各自核准的共同需求，配給各自獨立。
- `PreviewSubprojectBindingsBatch` 接受 `admin.SubprojectBatchRequest`，含 1–100 個不重複子案的 `Items`。每個 `admin.SubprojectBatchItem` 內嵌單案請求，`Activate` 必須指向布林值。false 將所選配給存為停用，true 依各項 Enabled 啟用，保留未選配給與手動暫停。`Activated` 表示目前儲存的狀態。
- 確認預覽後，將 BatchID 與每列 Result.PreviewHash 填回原請求，再呼叫 `ApplySubprojectBindingsBatch`。HTTP 200 仍須逐列檢查 Error。成功列修訂加一，僅針對失敗列重讀、重新預覽與確認。重送成功列會遇到 `revision_conflict`。

[Go 範例](../../examples/subproject/go/README.md)示範用獨立管理端授權、批次預覽與套用，再以消費端封存其中一案。

## 驗證

在儲存庫的 `sdks/go` 執行下列指令。Go 1.25 以上才會執行以虛擬時鐘驗證的握手、心跳、換版與原生送件案例。

```bash
env -u GOROOT go vet ./...
env -u GOROOT go test -count=1 -race -v ./...
```

Corgi 模式只接受同源、同部署前綴的 `/artifacts/download`，且查詢字串必須含唯一的 `project`，值為目前專案正式 ID。將 Gateway 提供的簽章網址原樣傳入，勿自行組合或替換參數。

單案配給的 `publications` 只列當地 Agent。受管 Agent 隨發布版本回傳 `providerId` 和 `modelId`，供管理員在核准前核對。Group 不可作為子案配給目標。
