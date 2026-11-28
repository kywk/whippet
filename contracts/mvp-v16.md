# v16 AI 主管與 Worker 團隊契約

TEAM-0 固定 TEAM-1 至 TEAM-3 的共用介面。需求與驗收依[團隊規格](../docs/requirements/agent-team/spec.md)及[分工](../docs/tracking/delegation.md#ai-主管與-worker-團隊管理)。沿用 `/api`、Streamable HTTP `/mcp`、Manager WSS `protocolVersion:1`、[v14 管理介面](mvp-v14.md)及 [v15 登入與快照](mvp-v15.md)。

| 交付 | 串接點 |
| --- | --- |
| TEAM-1 | 主管名冊、Workspace 憑證、MCP 報到與心跳、逐主管模型設定及兩種探測。現有單節點可先支援代管探測。 |
| TEAM-2 | 多節點、獨立 Worker、共用實體名額、團隊佇列、受管與外部派工。 |
| TEAM-3 | 指派版本、排空、取消待確認、重連、程序回收與稽核。 |

## 實作基線

| 現行介面 | v16 接線 |
| --- | --- |
| [Manager 驗證](../services/server/internal/server/http.go)、[WSS](../services/server/internal/gateway/websocket.go)、[排程](../services/server/internal/server/engine.go)及 [單例 migration](../services/server/migrations/001_initial.sql) | `managerId` 沿用為 `nodeId`。連線和資源調配依節點隔離，派工、瀏覽器與探測保留同一實體池。 |
| [v14 Agents、Key 與路由](../services/server/migrations/041_site_ai_management.sql)、[個別 Key](../services/server/internal/server/site_ai_keys.go) | 保留原 Agent、Token、固定選用及收據。主管模型另有身分和版本，代管探測重用受保護的模型傳輸。 |
| [MCP 授權](../services/server/internal/server/mcp_http.go)、[接單](../services/server/internal/server/external_author.go)、[Manager journal](../services/manager/internal/manager/journal.go) | 新增依角色列出的工具與穩定 Worker 身分。既有任務租約、內容和結果解析維持原協定。 |

## 共通格式與授權

- 所有新增請求使用單一 UTF-8 JSON 物件。拒絕未知欄位、重複鍵與多個 JSON 值。新增 HTTP body 限 16 KiB。型別中 `?` 才可省略，`null` 必須明列。`UUID` 沿 Server UUID 語法，輸出小寫。`Time` 為 UTC RFC 3339，版本與序號為 1 至 `2147483647` 的整數。新增 `nodeId` 符合 `^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`，舊 ID 沿原語法，HTTP path 對每個 ID 做單段 URL 編碼。名稱 trim 後為 1–200 UTF-8 bytes。
- 全站人員沿 v14 session、Origin 與 bootstrap 規則。`/api/admin/ai/team/**` 僅 `manageAIResources`（Super Admin）。Site Manager、Workspace Admin 及一般成員不得讀寫團隊管理或模型設定。一般 Run、報告及原 Workspace 操作沿 v13–v15 授權。
- 新憑證是不可互換的 Bearer，身分由 Server 資料推導。主管可持有同一 `supervisorId` 在不同 Workspace 的憑證，每個 `(supervisorId,workspaceId)` 同時至多一個有效 Token。Worker Token 綁一個 `workerId` 及 Workspace。節點憑證綁一個 `nodeId`。憑證異動不改穩定 ID。

| 憑證 | 入口與可用權限 |
| --- | --- |
| 主管 Token | `/mcp` 的 `team_*` 主管工具。可在憑證 Workspace 讀自身狀態及名冊，變更須有後台授權、報到宣告及有效連線。 |
| Worker Token | `/mcp` 的 `team_worker_register`、`team_worker_heartbeat`、既有 `task_*` 與接單要求的技能資源。原任務工具限該次租約及凍結清單。 |
| 舊 Workspace 或 v14 專用 Agent Token | `/mcp` 的原互動、接單、控制 method、資源及授權。共用 Token 續以 `mcp:<tokenId>` 彙整。 |
| 節點 Bearer | WSS 與 `/api/manager/**`。所有既有工具、媒體、附件、登入機密與模型解析先查目標的節點、Workspace、attempt／lease／probe。WSS `managerId` 必須等於憑證綁定節點。原共用 Manager Bearer 只服務遷移指定的舊節點。 |

Server 在讀取及寫入交易時查目前角色、憑證、Workspace 與資源關聯。主管工具的 `workspaceId` 與 `supervisorId` 由憑證推導，Worker 工具的身分同理。送入這些欄位回 `invalid_request`。非本 Workspace 或非當前管轄成員回 `not_found`。主管角色停用或撤回 Workspace 時撤銷相關 Token 與登錄，關聯與歷史保留供 Super Admin 改派。撤回單一操作的權限後下一次操作即套用。新工作在 `archiving` 或 `archived` 時依 v14 拒絕，歷史讀取、撤權及回收依既有封存規則。

## TEAM-1 主管設定與報到

```ts
type Engine = "builtin" | "vercel" | "pi"
type TeamEngine = Engine | "codex"
type Provider = "opencode" | "openai-responses"
type Skill = "test-author" | "workspace-author" | "acceptance-summary" | "module-authoring" | "usecase-planner"
type RunKind = "author" | "run" | "validation"
type Connection = "waiting_connection" | "reconciling" | "online" | "offline"
type Operation = "launch" | "dispatch" | "set_accepting" | "cancel" | "stop"
type SupervisorPolicy = {
  name: string, enabled: boolean, workspaceIds: UUID[], operations: Operation[],
  limits: {workers: number, launches: number}
}
type SupervisorCapabilities = {
  operations: Operation[], runKinds: RunKind[], engines: TeamEngine[], skillIds: Skill[],
  maxWorkers: number, maxLaunches: number, modelModes: ("managed" | "self_managed")[]
}
type ModelSettings = {
  mode: "managed" | "self_managed", engine: TeamEngine | null, provider: Provider | null,
  model: string | null, profileId: string | null, probeNodeId: string | null
}
type ModelConfig = ModelSettings & {
  configVersion: number, key: {configured: boolean, version: number} | null,
  missingFields: ("engine" | "provider" | "model" | "profileId" | "apiKey")[]
}
type ProbeState = "pending" | "running" | "passed" | "failed" | "cancelled" | "timed_out"
type Probe = {id: UUID, configVersion: number, state: ProbeState, deadlineAt: Time, reason: Reason | null}
type SupervisorWorkspace = {
  workspaceId: UUID, tokenId: UUID | null, registrationId: UUID | null,
  connection: Connection, lastActivityAt: Time | null, expiresAt: Time | null,
  capabilities: SupervisorCapabilities | null, allowedOperations: Operation[],
  readiness: "needs_configuration" | "needs_probe" | "verifying" | "ready" | "failed",
  probe: Probe | null, verifiedAt: Time | null, reasons: Reason[],
  capacity: {assignedWorkers: number, retainedLaunches: number, running: number,
    reportedFreeLaunches: number | null, reportedFreeDispatches: number | null,
    launchable: number | null, dispatchable: number | null}
}
type Supervisor = SupervisorPolicy & {
  id: UUID, revision: number, model: ModelConfig, workspaces: SupervisorWorkspace[]
}
type SupervisorContext = {
  supervisorId: UUID, name: string, limits: SupervisorPolicy["limits"],
  model: ModelConfig, workspace: SupervisorWorkspace
}
```

`workspaceIds` 有 0–100 個不同 ID，空陣列撤回全部授權。新增授權須指向管理狀態 `active` 的 Workspace。能力陣列無重複，可用空陣列表示未宣告。各 `limits` 與 `max*` 為 0–100，`launches <= workers`、`maxLaunches <= maxWorkers`。`allowedOperations` 是後台與報到的交集，有效連線之外回空陣列，個別目標還需過交易查核。`assignedWorkers` 跨 Workspace 計算目前歸屬且尚可管理的 Worker，含啟動中預留的成員。`retainedLaunches` 跨 Workspace 計算該主管建立、尚未回收的程序，改派後仍由建立者負擔。`running` 是當前 Workspace 內依歷史快照屬於該主管、狀態為 `dispatched|running|collecting|cancelling` 的 attempt 數。

`model` 沿 v12 模型 ID 語法及 128 字元上限。`managed` 使用既有 v12 profile 和三種 `Engine`，`engine`、`provider`、`model`、`profileId` 須匹配同一部署 profile 才能探測。`probeNodeId` 有值時只用該節點，須能服務該 Workspace。為 `null` 時取符合能力且有名額的最小節點 ID。`self_managed` 可用 `codex`，`profileId`、`probeNodeId`、`key` 為 `null`。缺設定以 `null` 保存，`missingFields` 按上列欄位順序列出缺項。Key 從未寫入時回 `{configured:false,version:0}`。`configVersion` 從 1 起，非機密設定變更、輪替及撤銷都增加版本並使該主管各 Workspace 的探測失效。模式離開 `managed` 時撤銷舊 Key，保留遞增計數。模型就緒證據綁 `(supervisorId,workspaceId,registrationId,configVersion)`，代管另綁 Key 版本與節點 `workerRevision`。同一主管可先報到、查缺項及心跳。配置完成且目前能力包含其模式與引擎，就能探測。`author` 新派工另須當前模型為 `ready`。

### 管理 HTTP

下列 path 均以 `/api/admin/ai/team` 為前綴。`Page<T>` 為 v14 `{items:T[],nextAfter:string|null}`，GET 清單接受 `limit`（1–100，預設 50）與 `after`，按 ID 的 UTF-8 bytes 升冪，篩選條件須一致。詳情回物件本身。`Access` 為 `{tokenId:UUID,token:string,url:string}`，`url` 為含代理前綴的 `/mcp` 或 HTTPS 對應的 WSS `/api/manager/connect`。

| Method 與 path | Request → 成功回應 |
| --- | --- |
| `GET /supervisors?workspaceId=`、`GET /supervisors/{supervisorId}` | `200 Page<Supervisor>` 或 `200 Supervisor`。選填 Workspace 篩選。 |
| `POST /supervisors` | `SupervisorPolicy` 加 `{requestId,modelMode}`，`modelMode` 為 `managed\|self_managed` → `201 Supervisor`。初始 revision 1、模型只設定模式。 |
| `PUT /supervisors/{supervisorId}` | `SupervisorPolicy` 加 `{revision}` → `200 Supervisor`。政策有異動增加 revision，心跳與探測不影響此值。 |
| `POST /supervisors/{supervisorId}/access/{workspaceId}` | `{requestId,expectedTokenId:UUID\|null}` → `201 {access:Access}`。`null` 預期目前無有效憑證。換發使原 Token 與登錄同交易失效。 |
| `DELETE /supervisors/{supervisorId}/access/{workspaceId}` | `{expectedTokenId:UUID}` → `204`。對同一已撤銷且無後繼的 Token 重送回 `204`。 |
| `PUT /supervisors/{supervisorId}/model` | `ModelSettings` 加 `{configVersion}` → `200 Supervisor`。相同設定沿用版本。 |
| `PUT /supervisors/{supervisorId}/model-key` | `{expectedSecretVersion,apiKey}` → `200 Supervisor`。Key 格式、輸入大小及等值檢查沿 v14。 |
| `DELETE /supervisors/{supervisorId}/model-key` | `{expectedSecretVersion,confirmed:true}` → `200 Supervisor`。目前版本已撤銷時重送沿用版本。 |
| `POST /supervisors/{supervisorId}/model/probes` | `{workspaceId,configVersion,requestId}` → `202 Probe`，已結案的相同請求回 `200 Probe`。由 Server 綁目前登錄，自管客戶端可用 `team_probe_start` 取得同一未過期挑戰。 |

建立、授權、換發與探測重送規則見下文。`POST /supervisors` 重送回 `200 Supervisor`，換發重送回 `200 {tokenId}`。`expectedTokenId` 不符回 `stale_revision`，自管模式的 Key 寫入回 `action_unavailable`。Key／Bearer 的寫入與一次性回應沿 v14 `protectedCredentialTransport`、`Cache-Control: no-store` 及關閉 body 記錄。代管 Key 採 v14 Vault 加密，隔離用途的 AAD 為 `whippet-supervisor-key-v1:<supervisorId>:<secretVersion>`。明文只進模型傳輸或受信任程序 IPC。自管 Key 保留於客戶端。主管模型 Key 只供該主管模型工作，受管 Worker 的作者 Run 使用原快照所定模型及憑證來源。

### MCP 工具

新增工具的參數 schema、執行端與上限以[團隊 registry 1.0](tools/team-registry.json)為準，沿用同一 registry codec。團隊工具依憑證角色註冊、列出及逐次驗權，僅列已接線工具。`team_worker_*` 只給 Worker Token，其餘 `team_*` 只給主管 Token。作者快照、adapter、互動及 `task_tool_call` 的 allowlist 仍依[作者 registry 17.0](tools/registry.json)及既有版本、SHA 檢查。

沿 MCP `initialize`、`notifications/initialized` 與協商後的 `MCP-Protocol-Version`。使用 `tools/call` 的 `params={name,arguments}`。成功 `result` 含 `structuredContent`（下表物件）及一筆 `{type:"text",text:<該物件的 JSON 字串>}`。工具錯誤改回 `isError:true`、`structuredContent:{error:code}` 與一筆同 code 的 text。已失效的憑證先走 HTTP `401 unauthorized`。已知工具與 v16 角色不符，或舊 Token 呼叫已知團隊工具，回 `tool_unavailable`。

| 工具 | 參數 → `structuredContent` |
| --- | --- |
| `team_register` | `{version:1,requestId,capabilities:SupervisorCapabilities}` → `{registrationId,heartbeatIntervalMs:30000,expiresAt,context:SupervisorContext}`。 |
| `team_status` | `{}` → `SupervisorContext`，可在報到前讀取本 Workspace 設定、缺項與探測結果。 |
| `team_heartbeat` | `{registrationId,sequence,freeLaunches,freeDispatches}` → `{expiresAt,workspace:SupervisorWorkspace}`。兩個容量值是 0–100，`freeLaunches` 不超過 `maxLaunches`。 |
| `team_probe_start` | `{registrationId,configVersion,requestId}` → `{probe:Probe,challenge:{prompt:string,expiresAt:Time}\|null}`。自管挑戰才有值。 |
| `team_probe_report` | `{registrationId,configVersion,probeId,status}` → `{workspace:SupervisorWorkspace}`。`status=passed\|provider_auth_failed\|provider_unavailable\|probe_failed`，只接受自管。 |

每個 Workspace 的報到建新 `registrationId` 並淘汰前世代。相同 `requestId` 與內容只回原世代的最新狀態，該世代已失效時回 `stale_registration`。報到與有效心跳皆以 Server 收件時間設定 `expiresAt=now+90s`。心跳首筆 `sequence=1`，以後單調遞增，同序號同內容回原收據，較舊或同序號異內容回 `stale_heartbeat`，重送不刷新效期。報到到首個有效心跳之間為 `reconciling`，心跳或憑證失效為 `offline`，無報到紀錄為 `waiting_connection`。`verifiedAt` 只在當前連線和配置仍有有效驗證時回時間，登錄換發後重新探測。主管命令（含重送）重查目前授權和 `registrationId`，派工與啟動另需 `online`。Skill 應保存請求 ID、目前登錄及收據，重連後先報到及核對工作狀態。

### 模型探測

每個當前設定與登錄只保留一個尚未結案的探測。相同請求重送查原探測，同世代已有進行中的探測回同一 ID。缺配置回 `model_not_ready`。失敗／逾時後可用新 `requestId` 重試。代管未能取得節點或名額回 `node_unavailable`／`no_capacity`。探測期限 30 秒，沿 v14 的一次模型呼叫、零工具、128 output tokens 上限及固定挑戰 `WHIPPET_PROBE:<probeId>`，輸入只有探測指令。自管 `challenge.prompt` 為此字串，`expiresAt=probe.deadlineAt`。客戶端核對自身模式、引擎、provider 與 `model`，以此設定取得真正模型輸出，再回傳固定狀態作為客戶端執行證據。期限前的同結果重送回目前狀態，過期、異結果或過期配置回 `probe_stale`。探測期間 `verifying`，成功為 `ready`，失敗或逾時為 `failed`。代管 `reclaimed=false` 時保留占用並顯示 `verifying/cleanup_pending`，待確認回收後才投影結果。配置、憑證或代管映像版本異動需要新證據。

| 方向與 frame `type` | 完整 payload |
| --- | --- |
| Server → Node `team.supervisor_probe` | `{probeId,supervisorId,workspaceId,configVersion,secretVersion,runtime,deadlineAt}`。`runtime` 為完整 v12 `author.runtime`。 |
| Server → Node `team.supervisor_probe_cancel` | `{probeId}`。配置異動、撤權、逾時或封存取消時送出。 |
| Node → Server `team.supervisor_probe_result` | `{probeId,status,code,reclaimed}`。沿 v14 `agent.provision_result` 的 status/code，`reclaimed:true` 確認回收。 |

探測用同節點實體池。節點記錄 `probeId` 再啟動，重送重播原狀態。當前 WSS 與仍有效的 probe 才能核發 Key 或確立就緒。回收證據可稍後重播，失效的 probe 只更新回收。`POST /api/manager/supervisor-keys/resolve` 傳 `{probeId,supervisorId,configVersion,secretVersion}`，帶節點 Bearer 及 `X-Whippet-Manager-Session`（v14 `admin.connectionNonce`）。HTTPS Server 比對目前 WSS、探測、期限、Workspace、設定及 Key。成功 `200` 回原四欄加 `{workspaceId,apiKey}` 與 `Cache-Control:no-store`，失效回 `409 credential_unavailable`。節點沿 v14 私有 NDJSON 與容器探測程式傳遞 Key，該 subprocess 的 `operationId=probeId`、`agentId=supervisorId`，兩個名稱僅為探測 IPC 的對應欄位。

## TEAM-2 節點、Worker 與派工

```ts
type WorkerCapabilities = {engine: TeamEngine, runKinds: RunKind[], skillIds: Skill[]}
type Worker = {
  id: UUID, workspaceId: UUID, name: string, supervisorId: UUID | null,
  assignmentVersion: number, accepting: boolean, accessTokenId: UUID | null,
  origin: {kind: "managed", nodeId: string, launchId: UUID, createdBySupervisorId: UUID}
        | {kind: "external"},
  process: {state: "starting" | "ready" | "stopping" | "failed" | "stopped",
    reason: Reason | null, reclaimed: boolean} | null,
  connection: Connection, lastActivityAt: Time | null, capabilities: WorkerCapabilities | null,
  capacity: {total: 1, occupied: 0 | 1, available: 0 | 1 | null}, reasons: Reason[],
  allowedActions: ("assign" | "set_accepting" | "cancel" | "stop")[]
}
type Node = {
  id: string, accessTokenId: UUID | null, connection: Connection, lastActivityAt: Time | null,
  workspaceIds: UUID[] | null, control: "enabled" | "paused" | "draining" | "removed",
  operations: ("supervisor_probe" | "launch" | "stop")[],
  capacity: {total: number | null, occupied: number, available: number | null}
}
type Routing = {workspaceId: UUID, revision: number, runKinds: RunKind[]}
type TeamAssignment = {supervisorId: UUID, workerId: UUID, workspaceId: UUID, assignmentVersion: number}
type TeamAttempt = TeamAssignment & {attemptId: UUID, nodeId: string | null, leaseId: UUID | null}
type RunTeam = {
  mode: "managed" | "external", dispatchId: UUID | null,
  offerExpiresAt: Time | null, attempt: TeamAttempt | null, reclaimed: boolean | null,
  cancellation: {requestId: UUID, state: "requested" | "resolved", requestedAt: Time, resolvedAt: Time | null} | null,
  reason: Reason | null
}
type TeamRun = {runId: UUID, status: RunStatus, team: RunTeam}
type QueuedRun = {runId: UUID, kind: RunKind, skillId: Skill | null, mode: RunTeam["mode"], createdAt: Time}
```

Worker 為單一 Workspace 穩定身分，初始 `assignmentVersion=1`。外部 Worker 剛核發時 `supervisorId=null`、`accepting=true`、`process=null`、能力未知，指派及對帳後才可領取工作。受管 Worker 起始歸建立者、`process.state=starting`、`accessTokenId=null`，啟動成功且出現在有效盤點才就緒。受管 `capabilities.engine` 為啟動引擎，`runKinds` 含 `run`、`validation` 及節點有宣告對應技能時的 `author`，`skillIds` 取節點支援的主 skill。受管 Worker 的來源節點、`launchId` 與建立者永久保留。`failed` 或 `stopped` 且已回收的受管 Worker 留歷史並退出在役名額，另一次啟動產生新身分。`capacity.occupied=1` 表示已保留 offer、attempt 或仍待回收的任務。接單、派工可用性未知時回 `available:null`，已知有阻擋（例如未指派、暫停、尚有工作）回 0。`allowedActions` 依目前憑證、成員型態與狀態投影，`assign` 只供 Super Admin。

| 管理 HTTP（同前綴） | Request → 成功回應 |
| --- | --- |
| `GET /nodes?workspaceId=`、`GET /nodes/{nodeId}` | `200 Page<Node>` 或 `200 Node`。沿 v14 資源指派、暫停與排空的 Workspace／控制狀態。 |
| `POST /nodes` | `{requestId,nodeId,workspaceIds:UUID[]}` → `201 {node:Node,access:Access}`。workspaceIds 為 1–100 個不同 active Workspace。現有節點重複登錄 ID 回 `conflict`。 |
| `GET /workers?workspaceId=&supervisorId=`、`GET /workers/{workerId}` | `200 Page<Worker>` 或 `200 Worker`。篩選皆選填，以目前身分關聯查詢。 |
| `POST /workers` | `{requestId,workspaceId,name}` → `201 {worker:Worker,access:Access}`，登錄外部 Worker。 |
| `POST /nodes/{nodeId}/access`、`POST /workers/{workerId}/access` | `{requestId,expectedTokenId:UUID\|null}` → `201 {access:Access}`。節點可換發或將舊節點切至專用 Bearer，Worker 只限外部。 |
| `DELETE /nodes/{nodeId}/access`、`DELETE /workers/{workerId}/access` | `{expectedTokenId:UUID}` → `204`，重送同主管憑證撤銷規則。節點撤權關閉 socket 並保留待對帳資源。Worker 撤權沿 v14 停止新接單、失效 lease 並關閉瀏覽器。 |
| `PUT /workers/{workerId}/assignment` | `{expectedAssignmentVersion,supervisorId:UUID\|null}` → `200 Worker`。指派、改派及解除指派共用，`null` 為待指派。 |
| `GET /workspaces/{workspaceId}/routing`、`PUT /workspaces/{workspaceId}/routing` | GET → `200 Routing`。PUT `{revision,runKinds:RunKind[]}` → `200 Routing`，設定相異才遞增 revision。 |

首次建立節點／外部 Worker 的冪等回應為 `200 {node}`／`200 {worker}`。節點切換到專用 Bearer 後，舊共用 Bearer 即失效。節點或外部 Worker 換發時撤銷舊 Token，重新報到並對帳。跨 Workspace 使用同一 Worker 程序時，依 v14 清空並撤銷來源 Token，再在目標 Workspace 核發新 Worker 及 Token。歷史 Worker 及原 attempt 按來源保留。受管 Worker 在來源程序回收後可於目標 Workspace 重新啟動。

### 共用實體名額與 WSS

在原 WSS `hello`、`heartbeat`、`heartbeat_ack` 加選填 `payload.team`，監管及模型解析沿既有 `payload.admin`。`hello.team={version:1,operations:Node["operations"]}` 要求 TLS 及支援 v14 `admin`，`operations` 非空且無重複。TEAM-1 可由指定的舊節點宣告 `supervisor_probe`。`launch`、`stop` 要求專用節點 Bearer，且 `stop` 須有 `launch`。`heartbeat.team={workers:WorkerInventory[],activeProbeIds:UUID[]}` 與 `team` 宣告同時存在。`WorkerInventory={workerId,launchId,state:"starting"|"ready"|"stopping"}`。兩陣列必填、無重複且各至多 `hello.capacity` 筆，列出目前仍占用的團隊程序與主管探測。`heartbeat_ack.team={version:1,connectionId:UUID,reconciled:boolean}` 僅回宣告 `team` 的 WSS。`connectionId` 隨 socket 更換。心跳間隔 10 秒，最近有效回報超過 60 秒即停止新派工、啟動及探測。`hello` 後須收到盤點並完成下文對帳才 `reconciled:true`。節點收到 `heartbeat_ack.team` 才能使用團隊 frame，舊 Server 的 ack 沿原格式。

| 方向與 frame `type` | Payload |
| --- | --- |
| Server → Node `team.worker_start` | `{workerId,launchId,workspaceId,createdBySupervisorId,engine,deadlineAt}`。引擎為節點宣告的 `Engine`。期限從保留起 60 秒。 |
| Server → Node `team.worker_stop` | `{workerId,launchId}`。同一 launch 只執行一次停止／回收，可重播收據。 |
| Node → Server `team.worker_state` | `{workerId,launchId,state:"ready"\|"failed"\|"stopped",code:Reason\|null,reclaimed:boolean}`。`ready` 要求 `code:null,reclaimed:false`。`failed` 用 `launch_failed` 或 `launch_timed_out`。`stopped` 用 `code:null`（已回收）或 `cleanup_pending`（待回收）。 |
| Server → Node `dispatch` | 原 payload 加 `team:TeamAssignment`，只送該 Worker 的節點。Envelope 仍用原 `runId,attemptId`。節點以 `team` 定位受管程序，交給 Worker 的 input 沿原格式。 |
| Server → Node `cancel` | 既有 `runId,attemptId` 及空 payload。節點在啟動前也能持久化同 attempt 的取消紀錄。 |
| Node → Server `ack`、`event`、`result` | 既有 wire 及 ID。節點把團隊 attempt 的結果與子程序回收證據持久化後才送 `result`，同結果重播原 `messageId`。 |
| Node → Server `team.attempt_reconciled` | 既有 `runId,attemptId`，`payload={state:"outcome_unknown",reclaimed:boolean}`。只用於原 attempt 結果遺失時。 |

除明列 Run 協定的 frame 外，省略 envelope 的 `runId`／`attemptId`。TEAM frame 的 `managerId` 為節點 ID。開始前持久化 `launchId` 與原參數，管理程序只操作自己 journal 中的 Worker 及其隔離子程序。啟動識別重送同內容回當前狀態，異內容拒絕。已逾時或有停止紀錄時禁止再啟動。已提交的 Worker 與 attempt 分別有回收紀錄。原 Worker Sandbox、網路範圍、憑證 IPC、清理及附件規則皆適用於每次子程序執行。

一個受管 Worker 從啟動保留到程序確認回收占用一個實體 slot。一次只接一筆 attempt，該子程序使用此 slot。節點的 `admin.freeSlots` 同時計入受管 Worker、非團隊 Run、未回收瀏覽器、v14 探測及主管探測，各占用只算一次。Server 依節點鎖計算實體餘額，取最近心跳的 freeSlots 與 DB／節點回報之未回收占用聯集所允許的餘額較小值。Server 的未送出、啟動中、失敗待回收預留也計入。只有確認回收才釋放實體名額。未盤點、過期或離線容量回 `null`，不得用於分配。舊 Node 不參與團隊 Worker 啟動，仍可依原授權服務 Run 與租約。

`launchable` 取主管管理剩餘名額、啟動剩餘名額、最新 `freeLaunches` 及此 Workspace 可用節點實體餘額總和的最小值。兩個名額各取後台配額與當前宣告較低者再扣持有數。`dispatchable` 取同 Workspace 已指派且有效的 Worker 可用任務容量總和與 `freeDispatches` 較小值。主管與 Worker 須同時支援該任務種類與 Worker 引擎，`author` 另需主 skill、主管模型就緒，以及受管 Worker 引擎匹配 Run 的 runtime。未知的報告使對應值為 `null`，已知受授權或配額阻擋則為 0。每次新承諾須從最新心跳的自報餘額扣除，直到下次心跳。所有閘門在同一提交交易重查 Workspace、主管、節點、成員、Run 與租約，符合 v14 的 Workspace 鎖相容性，同類實體按 ID 排序鎖定。多個主管爭同節點最後一席，至多一筆成功。外部 Worker 本身使用接單租約，任務瀏覽器仍走 v11/v15 的節點租約。

節點暫停、排空、移出或改變服務 Workspace 時，團隊保留與派工一併套用 v14 新工作閘門。節點排空／移出或 Workspace 封存時，Server 先依原模式完成或取消在途任務，再以 `team.worker_stop` 回收受影響的閒置程序，保留 Worker 歷史。同節點其他 Workspace 的程序照原狀態執行。`Workspace` 封存預覽另可回 `impact.teamWorkers`（尚未回收程序數），主管探測計入 `impact.provisionJobs`，兩者清空後才結案。

### 排程與外部接單

`Routing` 初始 `revision=1,runKinds=[]`，`runKinds` 無重複。正常產品入口建立 Run 時才選用團隊路由。未選種類、v14 已固定 `agentId` 的任務、v15 登入驗證、巡檢／部署重測與配置探測保留原路徑。已入列的 Run 永遠保留原路由。`run` 和 `validation` 團隊模式為 `managed`，`author` 依該 Run 既有 `authorEngine`（`builtin→managed`、`external→external`）固定，保留 scope、runtime、技能、內容、預算和版本。團隊 Run 僅從 `team_dispatch` 取得派工綁定，外部模式再從指定 Worker 取得 lease。`team_list_tasks` 提供同 Workspace 已排隊且尚未有有效 offer 的任務。主管只能選用已存在的合格 Run，Server 沿原 Harness 重驗，完成時依原 parser、候選稿 CAS、正式驗證與人工發佈規則處理。`GET /api/runs/{id}` 在團隊路由時附 `team:RunTeam`，一般歷史省略。`RunStatus` 沿 [v1](mvp-v1.md)。

| MCP 工具 | 參數 → `structuredContent` |
| --- | --- |
| `team_list_workers` | `{registrationId,limit?,after?}` → `Page<Worker>`，限目前直屬成員。 |
| `team_list_tasks` | `{registrationId,limit?,after?}` → `Page<QueuedRun>`，以 `runId` 分頁。 |
| `team_launch` | `{registrationId,requestId,nodeId,name,engine}` → `{worker:Worker}`。先提交預留與歸屬再發 WSS。 |
| `team_dispatch` | `{registrationId,requestId,runId,workerId,expectedAssignmentVersion}` → `TeamRun`。 |
| `team_worker_register` | `{version:1,requestId,capabilities:WorkerCapabilities,attempt:ClaimKey\|null}` → `WorkerRegistration`。外部只宣告 `runKinds:["author"]` 及支援的 `skillIds`。 |
| `team_worker_heartbeat` | `{registrationId,sequence,attempt:ClaimKey\|null,stopped:boolean}` → `WorkerRegistration`。`stopped:true` 須有收到取消指令後已停止的同一 attempt。 |

```ts
type ClaimKey = {runId: UUID, attemptId: UUID, leaseId: UUID}
type WorkerRegistration = {
  workerId: UUID, registrationId: UUID, assignmentVersion: number,
  expiresAt: Time, heartbeatIntervalMs: 30000,
  directive: (ClaimKey & {action: "continue" | "cancel" | "discard"}) | null
}
```

MCP 清單預設 `limit=20`，範圍 1–50，`after=null` 從第一頁讀取。受管派工在提交時保留該 Worker 名額、寫 `TeamAttempt` 及 attempt ID，並轉 `dispatched`。外部派工只保留指定 Worker 的 90 秒 offer，Run 仍為 `queued`，`dispatchId` 與 `offerExpiresAt` 有值、`attempt=null`。`task_claim` 依 Worker 有效 Token 取得自己的 offer，重驗指派版本、雙方資格與模型就緒後，原子轉成 `running` Run 與 v11 lease，保存當時 `TeamAttempt`，清掉 `offerExpiresAt`。過期、改派、停用接單或授權失效的 offer 在尚未 claim 時撤回，Run 回到可選佇列且詳情的 `dispatchId`／`offerExpiresAt` 回 `null`。重送舊 offer 只讀收據。外部 Worker 未指派或尚無可領 offer 時回 `{task:null}`，已停用接單回 `claim_paused`，有 offer 但登錄未就緒回 `worker_unavailable`。

`TeamAttempt` 的受管路徑填 `nodeId`、`leaseId=null`，外部路徑填 `leaseId`、`nodeId=null`。`reclaimed` 在尚無 attempt 時為 `null`，保留工作時為 `false`，符合結案及回收條件時為 `true`。`offerExpiresAt` 只在有效外部 offer 存在時有值。

外部新 Worker 用上述兩個標準 MCP 工具報到、活性維護與對帳，登錄／序號／時效規則同主管。`task_claim` 使用 Server 保存的當前有效登錄，原 `task_*` 參數及結果形狀、技能資源、120 秒短租和硬期限沿 [v11](mvp-v11.md)。首筆心跳及已知 attempt 對帳完成後才可領新租約。`task_heartbeat`、`task_tool_call`、`task_submit` 仍核對原 Token、Workspace、run/attempt/lease、期限與範圍，並支援原 `requestId`／`callId`／`submitId` 去重。暫停後，相同 claim `requestId` 可查回已有效領取且未取消的原 attempt。即使管理關係已異動，合法的現行 lease 仍可完成。互動瀏覽器的獨立 Token 與接單瀏覽器均沿 v15 的 scope、登入授權及租約規則。

## TEAM-3 交接、取消與對帳

| 操作 | MCP `arguments`（共同帶 `registrationId`） | Super Admin HTTP（同前綴） | 成功 |
| --- | --- | --- | --- |
| 停用／恢復接單 | `team_set_accepting` 加 `{workerId,expectedAssignmentVersion,accepting}` | `POST /workers/{workerId}/actions/set_accepting` body `{expectedAssignmentVersion,accepting}` | MCP `{worker:Worker}`，HTTP `200 Worker`。 |
| 指定 attempt 取消 | `team_cancel` 加 `{workerId,expectedAssignmentVersion,requestId,runId,attemptId}` | `POST /workers/{workerId}/actions/cancel` body `{expectedAssignmentVersion,requestId,runId,attemptId}` | MCP `TeamRun`，HTTP `202 TeamRun`（待確認）或 `200 TeamRun`（已終態）。 |
| 停止受管程序 | `team_stop` 加 `{workerId,expectedAssignmentVersion,requestId}` | `POST /workers/{workerId}/actions/stop` body `{expectedAssignmentVersion,requestId}` | MCP `{worker:Worker}`，HTTP `202 Worker`（待回收）或 `200 Worker`（已回收）。 |

- 指派以 Workspace、Worker 及兩位主管同交易重驗，新的主管須有有效 Workspace 授權、`enabled=true` 及剩餘管理名額。管理上限取後台值與目前有效登錄宣告較小者。無有效報到時可先按後台上限配置。改派一次只增加一版，指派同人保留版本，已回收且退出在役的成員只可讀取。作用於既有 Worker 的團隊命令依目前歸屬和 `expectedAssignmentVersion` 驗權。舊主管回 `not_found`，A→B→A 後同主管送舊版本回 `stale_assignment`。既有 attempt 的主管、成員與版本快照保持不可變，現任主管有權取消仍在自己團隊成員上的確切 attempt。原 Worker 依原 attempt 授權續約、上傳和回報。
- 停用接單交易提交即阻止新派工及 claim，撤掉尚無 attempt 的 offer，既有工作可繼續。恢復重驗指派、Workspace、憑證、連線與 Worker 就緒狀態。`accepting` 和 `assignmentVersion` 各自保存，取消只更新指定 attempt。停止程序時另查當前主管的 `stop` 權限、節點控制能力及確切的 `launchId`，Worker 還有 attempt 或未回收子程序回 `resource_busy`。停止提交同時停用新工作。外接 Worker 的程序控制回 `action_unavailable`，可管理其接單及平台任務。
- 取消要求先持久化為 `Run.status=cancelling`、`cancellation.state=requested`。未送達或離線仍回待確認。同一 attempt 只接受一次取消請求，後續請求回原 `requestId` 與目前狀態。受管以同 attempt 的 `cancel` 送終止，節點確認停止子程序或寫入未啟動的終止紀錄後回 `result{status:"cancelled"}`。結果先提交時回原終態。取消先提交時只接受取消／回收證據，遲到成功無法套用稿件、報告或新入列。已取消的 attempt 禁止重送 `dispatch`。既有 `POST /api/runs/{id}/cancel` 沿原人員權限與回應進入同一流程，`cancellation.requestId` 由 Server 產生。
- 外部取消在提交時阻止新工具操作與結果套用，開始關閉既有任務瀏覽器。就緒的 Worker 由 `team_worker_heartbeat` 或重連登錄收到 `directive.action=cancel`，`task_heartbeat`、`task_tool_call`、`task_submit` 對尚未結案的取消回 `cancel_requested`。Worker 確認同 attempt 的工作已停止後用心跳 `stopped:true` 確認，Server 收斂至 `cancelled`，實際瀏覽器回收前 `reclaimed=false`。先提交成功的 v11 submit 收據可在原授權下重送。其他過期／結案的 attempt 回 `stale_attempt`。對帳一律先驗原 lease 的 Worker、Token 與 Workspace，關聯不符回 `not_found`。新連線回報有效原 lease 會收到 `continue`，只繼續本機原工作。回報已結案、失效 lease 收到 `discard`，須清掉該本機紀錄。若客戶端未回報本機 attempt，但 Server 有待確認取消，回原 `ClaimKey` 的 `cancel`。仍有有效 lease 而本機無紀錄時暫不派新工作，等 lease 對帳或到期。
- WSS 重連首筆 heartbeat 盤點 Run、瀏覽器、兩種探測及各 `launchId`，Server 可先回 `reconciled:false`。節點收到含 `team` 的 ack 即可重播既有終態／回收，Server 也可重送待處理取消及回收。已提交而未 ACK 且無取消或逾時的命令只能以原識別重送。只接受現行 socket 且屬該節點與原 attempt、lease 或 launch 的訊息。未回報的團隊程序繼續占用，直到 journal 提供可驗證的停止與回收證據。舊 socket 回報被捨棄，無狀態寫入。盤點與各筆待確認紀錄完成核對後，下一筆 `heartbeat_ack` 回 `reconciled:true`，才開放新工作。
- 已確認停止且無其他有效終態時為 `cancelled`。外部 lease 到期且客戶端未確認已停止或提交，或節點回報 `team.attempt_reconciled` 的結果遺失，團隊 attempt 轉 `interrupted` 且 `reason=outcome_unknown`，若有取消一併標成 `resolved`。已知正常逾時依原 Run `timed_out`。任務終態與名額回收分開追蹤，外部 Worker 名額在 lease 結束且瀏覽器已回收才釋放。結果未知時由管理員判斷是否從既有入口建立新 Run。

## 去重、錯誤與稽核

建立、換發、報到、探測、啟動、派工、取消及停止的 `requestId` 為 UUID，依 `(actorKind,actorId,scope,operation,requestId)` 持久去重。`scope` 為 Workspace ID 或無單一 Workspace 的固定全站範圍。開始命令及建立收據必須同一交易提交，WSS 發送在後。重送先驗目前角色、Workspace、目標關係及適用的當前登錄，再查相同請求收據。指紋排除已重連的 `registrationId`，包含所有其餘輸入、目標與 `expectedAssignmentVersion`，授權相符的已提交重送優先於 CAS。若同指紋的目標已離開主管管轄，回 `not_found`。不同指紋回 `idempotency_conflict`。收據指向原資源，成功重送只查原工作。派工重送即使 offer 已撤回仍回原 `dispatchId` 的結果，`status=queued`、`offerExpiresAt=null` 表示該次已無待 claim 的 offer。現行 Run 狀態可從原 Run 詳情讀取。提交前拒絕不消耗 `requestId`。

HTTP 錯誤沿 `{error:{code,message}}`，`message` 是無敏感內容的固定句，客戶端依 `code` 分支。新 MCP 工具使用相同代碼和工具錯誤包裝。既有工具及 method 的未變更行為沿 v11–v15。WSS 驗權失敗在 upgrade 前回 HTTP 401／403，upgrade 後對不符身分、錯誤 payload、前世代分別關閉 `1008` 並送固定 reason `forbidden`、`invalid_request`、`stale_connection`。

| HTTP | `code` | 觸發條件 |
| --- | --- | --- |
| 400 | `invalid_request`, `protected_transport_required` | JSON、參數或機密傳輸條件不符。 |
| 401 | `unauthorized` | 無有效憑證。 |
| 403 | `forbidden`, `tool_unavailable` | 角色、Origin 或目前授權的操作不足。已知工具與 MCP 角色不符用 `tool_unavailable`。 |
| 404 | `not_found` | 不存在、跨 Workspace 或成員不在目前主管管轄。 |
| 409 | `stale_revision`, `stale_assignment`, `stale_registration`, `stale_heartbeat`, `stale_attempt`, `probe_stale` | 各自版本、登錄、序號、attempt 或 probe 已失效。 |
| 409 | `conflict`, `idempotency_conflict`, `resource_busy`, `action_unavailable` | 狀態衝突、異內容重送、尚有工作／回收、目標不支援。 |
| 409 | `workspace_archiving`, `workspace_archived`, `credential_unavailable` | Workspace 或指定的 Key 解析不允許。 |
| 409 | `model_not_ready`, `worker_unavailable`, `node_unavailable`, `quota_exhausted`, `no_capacity`, `claim_paused`, `cancel_requested` | 配置未就緒、Worker／節點未就緒、主管配額不足、可用容量耗盡、暫停新接單、取消等待確認。 |
| 422 | `unsupported_combination` | 引擎、skill、模型、profile 或 Run 路由組合不受支援。 |
| 429／503 | `rate_limited`, `disabled`, `secrets_unavailable` | 既有 MCP 限流／停用，或 Vault 不可用。 |

`Reason` 可用於管理投影，不另成新的 HTTP 狀態。固定值為 `waiting_connection`、`heartbeat_timeout`、`reconciling`、`not_assigned`、`model_not_ready`、`verification_required`、`key_missing`、`provider_auth_failed`、`provider_unavailable`、`probe_failed`、`probe_timed_out`、`worker_changed`、`worker_unavailable`、`node_unavailable`、`claim_paused`、`quota_exhausted`、`no_capacity`、`workspace_archiving`、`workspace_archived`、`launch_failed`、`launch_timed_out`、`cleanup_pending`、`cancel_requested`、`outcome_unknown`、`token_revoked`、`action_unavailable`。無阻擋回 `[]` 或 `null`（依型別）。顯示計數以目前持久化 attempt／lease 為準。

`GET /api/admin/ai/team/audit?workspaceId=&limit=&after=` 回 `Page<Audit>`，`after` 與 audit `id` 是十進位字串，按既有 audit 序號升冪。`Audit` 為 v14 稽核欄位加 `{id,supervisorId,workerId,runId,attemptId,assignmentVersion}`，無關聯填 `null`，可增加 `actorKind=supervisor|worker|node`（`actorId` 為穩定身分 ID）。管理改動、允許與拒絕的團隊命令、取消或回收結案以固定 action 與原因記錄。動作使用 HTTP 尾段／MCP tool 名稱，含非操作尾段的管理 CRUD 以 `create_supervisor`、`set_supervisor`、`set_model`、`set_model_key`、`revoke_model_key`、`issue_access`、`revoke_access`、`start_probe`、`create_node`、`enroll_worker`、`assign`、`set_routing` 區分。成功異動與稽核同一交易，異步結案沿用原關聯 ID。紀錄、log、對話、journal、快照、工具回應、報告與 fixture 只使用識別、狀態和遮蔽後的資料。

## 相容與遷移

| 基線 | 升級對照 |
| --- | --- |
| `managers.singleton`、`managers.id` 及 Engine 單 session | 移除單例限制後以 `id` 為節點主識別。保留目前列、Workspace 範圍、pause/drain 及所有 `manager_id` FK。一個有效 WSS 世代一個節點。原共用 Bearer 只綁原 `id`，無既存列時可首次綁一個舊節點。新節點逐台核發。 |
| v14 `site_ai_agents`、Key、routing、provision 及專用 Token | 原 ID、Key 版本、驗證、路由及生命週期保留。新增主管與 Workspace 授權、模型世代及探測各獨立保存。建立新主管憑證後才能使用新增工具。 |
| 舊 Manager／Worker 程序及舊 MCP Token | 缺 `hello.team`、團隊登錄或角色欄位一律按原協定。舊 Worker 仍按原 Run 或 Token 彙整，獨立管理需另核發 Worker 身分。v16 組件使用舊憑證連舊入口時按舊能力執行原工作，新身分與專用 Bearer 需要 v16 Server。 |
| 在途 Run、瀏覽器租約、claim、固定快照、收據及報告 | 交易與歷史資料保留原 `workspaceId`、`managerId`、`attemptId`、`leaseId`、`agentId` 及 registry pin。有待清理的資源繼續計入原池。原 journal 與 Bearer 可完成原任務或依既有期限結案。Run 無 `team`、路由預設空清單。舊 Web 讀原欄位，新 Web 對不存在的團隊路由視為功能未開放。 |

持久資料須滿足單一 Worker 目前指派、單一節點有效 WSS、單一 Worker 未結案 offer／attempt、同 Run 唯一有效 attempt，以及上述 Token、探測與去重條件。既有 claim、瀏覽器、Run、探測與 Team 操作共用交易鎖及機密守衛。團隊功能按能力宣告啟用，逐入口驗證內建、Vercel、Pi、MCP 互動租約及接單 claim-to-submit 的放行、跨 Workspace 與撤權拒絕。

## 可重用範例

[正反 JSON fixtures](testdata/agent-team.json)提供 TEAM-1 至 TEAM-3 的 HTTP、WSS、MCP 及升級片段。案例是獨立情境，由 `actor` 指向測試身分，依 `precondition` 建立前置狀態，以 `assert` 查資料或副作用。HTTP `request`／`response` 使用 method/path/status/body，路徑接在 `publicBaseUrl`。WSS `frame` 與選填 `replyFrame` 為完整 v1 envelope，`close` 含 code/reason。MCP 使用 JSON-RPC，`response.result` 展示 `structuredContent`／`isError`，由測試依上文產生 `content`，`httpError` 表示 transport 拒絕。`bodySubset` 與 `resultSubset` 是部分斷言。ID、時間及網域皆為合成資料。`${...}` 由測試工具注入合成 Key，`secretFieldsPresent` 只查欄位存在。使用 fixtures 核對 A1–A6 介面，實際執行證據由各正常入口收集。
