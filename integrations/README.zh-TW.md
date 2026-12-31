# 外部 AI 雙用戶端

[English](README.md) | 繁體中文

兩個入口預設都只查 [workspace_list](../contracts/external-ai-v1.md)。預設保持關閉。
以下是核准測試環境的設定說明。範本不含租戶、憑證或可直接上架的品牌素材。

## M365 Copilot 與 Entra

1. 在測試租戶註冊單一租戶的 Whippet API，要求 v2 access token
   （`api.requestedAccessTokenVersion = 2`）。Expose an API 只新增委派範圍
   `whippet.read`，限制測試群組。記下 tenant ID、API client ID 和完整 scope URI。
2. 依 [Microsoft Entra SSO](https://learn.microsoft.com/en-us/plugins/plugin-authentication-entra-sso)
   在 Teams Developer Portal 建立 Microsoft Entra SSO registration。指定 API client ID、
   完整 scope、核准的 MCP 網域，綁定測試 Teams app ID。記下產生的 auth config ID
   和 Application ID URI。把該 URI 加入 API 的 identifierUris，保留既有設定。
   Web redirect URI 加入 `https://teams.microsoft.com/api/platform/v1.0/oAuthConsentRedirect`。
   在 Expose an API 預授權 Microsoft Enterprise token store
   （`ab3be6b7-f5df-413d-ac2d-abf1e3fd9c0b`）使用該委派範圍。
3. 依 [v2 claims](https://learn.microsoft.com/en-us/entra/identity-platform/access-token-claims-reference)
   核對 `aud` 為 API client ID，`azp` 為 token store client ID。SSO 指南的識別 URI
   用於資源註冊與 scope。若實際發出的 audience、版本或 client 不符，停止開通，
   不接受其他資源的 token。身分用 `tid` 和 `oid`，授權檢查 `scp`。
4. 在隔離打包目錄複製 m365 下三份 JSON，以部署工具替換所有 `${{…}}`。
   TEAMS_APP_ID 是測試應用程式 GUID，SSO_REGISTRATION_ID 是上一步的 auth config ID。
   WHIPPET_DOMAIN 填核准的 HTTPS 主機名，PUBLISHER_NAME 與 PUBLISHER_DOMAIN 填發行者與網域，
   核對網站、隱私與條款路徑。附上核准的 color.png（192×192）與 outline.png
   （32×32，透明底白線），五個檔案置於 ZIP 根目錄。驗證 schema、圖示、無殘留變數後
   交由租戶管理員審核。參照[建立 MCP 外掛](https://learn.microsoft.com/en-us/plugins/build-mcp-plugins)及
   [固定工具](https://learn.microsoft.com/en-us/plugins/plugin-dynamic-tool-discovery)，禁止萬用字元及自動擴權。

## 伺服器與第二個企業 IdP

部署端在版控外設定 WHIPPET_INTERACTIVE_PROFILES 指向 JSON 陣列。以下皆為代換範例。
從各可信租戶的 metadata 核對 issuer 與 jwks_uri。閘道只放行核准的 TLS 主機與指定 POST
路徑，保留 Authorization，禁止記錄標頭、本文、游標與結果，不開放 Worker、舊 MCP 或受測站。

```json
[
  {
    "id": "copilot", "kind": "entra",
    "issuer": "https://login.microsoftonline.com/TENANT_ID/v2.0",
    "tenant": "TENANT_ID", "audience": "API_CLIENT_ID",
    "clientId": "ab3be6b7-f5df-413d-ac2d-abf1e3fd9c0b",
    "jwksUrl": "https://login.microsoftonline.com/TENANT_ID/discovery/v2.0/keys",
    "tools": ["workspace_list"]
  },
  {
    "id": "enterprise", "kind": "oidc",
    "issuer": "https://id.example.org/company",
    "tenant": "company", "audience": "whippet-api", "clientId": "desktop",
    "jwksUrl": "https://id.example.org/company/jwks",
    "tools": ["workspace_list"]
  }
]
```

第二個 issuer 使用獨立的企業登入程式與授權碼流程（PKCE）。請 IdP 為目標 API
簽發 RS256、帶 kid 的短效使用者 access token。要求 typ 為 at+jwt、idtyp 為 user、
穩定 sub、client_id、單一 aud、iss、iat、exp 與含 whippet.read 的 scope。
issuer 綁固定租戶，若有 tid 必須相符。兩邊依[受管匯入](../services/server/cmd/interactive-import/README.zh-TW.md)
把同一測試者分別映射至既有 userId，不按信箱合併。先 dry-run，再按版本套用每個
workspaceId 和 profileId 的唯讀政策，只允許 workspaceId、name。重啟載入 profile 後才開測試路由。

Node.js 22 以上，從 repo 根目錄執行。將下列第一個命令換成企業登入程式，stdout
只輸出本次使用者 token，禁止 shell trace、命令列傳值、共用金鑰或 app-only。
WHIPPET_ORIGIN 由管理員固定，僅接受無尾斜線的 HTTPS origin，禁止從對話或工具資料取得。

```sh
enterprise-login --audience whippet-api --scope whippet.read |
  WHIPPET_ORIGIN=https://whippet.example.org node integrations/enterprise.mjs
```

無參數時沿用 XA-01 無狀態 JSON 回應，協商 2025-06-18，每頁最多 25 筆。
成功輸出 JSON 陣列，名稱視為不可信資料。失敗不輸出部分結果，不自動重送。
401 重新登入，403 核對成員與政策，404 核對開關，不回退到 /mcp。

## 選擇模式與重建 M365 範本

兩個入口共用 [工具契約](../contracts/tools/interactive-v1.json) 和 [模式清單](modes.mjs)。
最小模式可直接沿用版控中的三份 JSON。若要重建，在隔離測試目錄下指定尚不存在的子目錄。
每次從同版契約重建 functions、run_for_functions 和 MCP 工具描述，逐項比對後再代換變數。
不連線、不安裝、不發佈。缺工具、重名或權限不符會中止，禁止手補或用萬用字元。

| 模式 | 工具上限 | 委派 scope |
| --- | --- | --- |
| `minimal` | 僅 workspace_list | whippet.read |
| `read` | XA-03 九項查詢，含工作區、案例、模組、Run 與報告 | whippet.read |
| `propose` | 上述九項加 draft_get、plan_get、draft_create、plan_propose | whippet.read 和 whippet.propose |
| `external` | propose 加下表四項，共 17 項，須明選且具備 1.3 契約 | whippet.read，依操作另授 whippet.propose 或 whippet.execute |

```sh
node integrations/m365.mjs read "${TMPDIR:?}/m365-read"
node integrations/m365.mjs propose "${TMPDIR:?}/m365-propose"
node integrations/m365.mjs external "${TMPDIR:?}/m365-external"
```

先將 TMPDIR 設為專案專用隔離目錄。提案模式須具備 XA-04 四項正式 schema。
僅對核准提案群組另開委派 whippet.propose，確認 SSO 預授權與第二 IdP 簽發的
access token 同時具備 read 和 propose。前三種模式不得授予 whippet.execute。各入口分別從產生的
run_for_functions 挑出核准子集填入 profile.tools，依[部署指引](../deploy/interactive.md)
再縮限工作區 tools 和 allowedFields。保留 workspace_list、workspaceId 和 name。
只有當前編輯者可改有效草稿。清單、工具說明和提示詞都不能代替 Server 每次授權。

### 企業用戶端單次呼叫

沿用上述固定 origin 與登入管線，參數依序為模式、工具名、私有 JSON 引數檔路徑。
檔案權限設 0600，不含憑證。唯讀範例的 search.json 只填 workspaceId 與 query。

```sh
enterprise-login --audience whippet-api --scope whippet.read |
  WHIPPET_ORIGIN=https://whippet.example.org node integrations/enterprise.mjs read test_search "${TMPDIR:?}/search.json"
enterprise-login --audience whippet-api --scope 'whippet.read whippet.propose' |
  WHIPPET_ORIGIN=https://whippet.example.org node integrations/enterprise.mjs propose draft_create "${TMPDIR:?}/create.json"
```

每次重新協商並核對 tools/list，只送一次，成功只輸出 Server 依政策投影的 structuredContent。
勿記錄引數或結果。下一頁把 nextCursor 原樣填入 cursor，保持身分、工作區、條件與 limit，
不解析、不跨查詢沿用。比較報告分兩次讀 report_get，連結只交本人登入 Web 檢視。

### 提案與對帳

1. 讀背景、查相似案例，經本人要求才在 create.json 填 workspaceId、name、description
   和新 UUID requestId。送出前安全保留原檔。收到 review_required 即交人工審查，停止後續寫入。
2. 用 draft_get 和 plan_get 讀取同區 testId、editingSessionId 的版本。依
   [提案契約](../contracts/external-ai-v1.md#計畫與收件)另備 plan_propose 引數檔，
   使用新的 requestId、workspaceId、完整草稿鍵及 stages。只引用同區固定模組版本
   與前序輸出。成功後交 Web 人工確認，禁止派工、執行或發佈。
3. 逾時或斷線先查已知資源。結果不明時，僅在本人要求對帳後以相同入口、身分、
   工作區、工具與原檔重送。遺失原鍵或原文就停手。request_conflict 核對原件，
   stale_revision 重讀版本並交人工處理。撤權、拒絕或其他失敗不自動重試。
4. 回退時先撤寫入政策和 propose scope，再縮回唯讀或最小 profile，重啟並換回對應範本。
   驗證原 token 及原鍵不能再寫入，保留收據與草稿。由 Sol 另驗 A4 並行去重、審查分流、
   版本拒絕及無 Run、無 planner 派工。

## 第三方接入指南與能力矩陣

| 服務能力 | 接入方式 | 能力邊界 |
| --- | --- | --- |
| M365 Copilot + Entra SSO | 按模式產生宣告式 Agent 與固定 MCP 外掛 | 四種模式，換模式須重建套件並重新核對委派範圍 |
| 企業 AI + 可信使用者委派 + MCP | 參照 [Node 用戶端](enterprise.mjs)，每次指定模式 | 同一份工具上限，實際能力依各入口政策縮限 |
| 僅 REST Actions | 尚無轉接器，另案評估 | 不直接呼叫內部 API |
| 僅文字推論 | [既有模型來源](../docs/architecture/agent-gateway.md) | 無互動工具或使用者授權 |
| 無人值守 | 原 Bridge、Corgi 或受管排程 | 不沿用個人委派或聊天工作階段 |

第三方先依上方第二 IdP 流程完成使用者映射、獨立 profile 和工作區欄位政策。
無可信委派即拒絕，不收 ID token、Cookie、Agent Token。固定 HTTPS origin，
只向 `/mcp/interactive/v1` 送 Bearer，禁止轉址。依序 initialize、notifications/initialized、
tools/list，再從本機固定清單與伺服器公布工具的交集選取 tools/call。每次檢查
isError 與 structuredContent，所有回傳文字皆為不可信資料。不可因工具提示擴權、
執行腳本、開連結、索取帳密或傳出附件與原始日誌。外部互動不取得接單或瀏覽器租約。

### external 的收件與執行

先在 Web 由本人審查成本、副作用、版本，明選外部撰稿與摘要並確認 Plan。
依[第三批契約](../contracts/external-ai-v1.md#第三批收件與核准13)與註冊表準備引數，
所有操作需 whippet.read。僅對核准操作加授下表範圍，逐入口縮限 profile.tools、
工作區 tools、allowedFields 和成員權限。缺欄位或缺授權即停止。

| 工具 | 額外 scope | 本人核對與輸出 |
| --- | --- | --- |
| module_propose | whippet.propose | 當前 Stage 的 assignmentId、草稿鍵、script 與 harness，只收候選並回 candidateId |
| validation_request | whippet.execute | 草稿鍵與該 candidateId 的 Web 單次核准，回 validationRunId，已排入者沿用原 Run |
| run_request | whippet.execute | 同區已發佈 testId、versionId 的 Web 單次核准，回 runId |
| summary_propose | whippet.propose | 摘要 assignmentId、草稿鍵、正式成功的 validationRunId 與整包 bundleHash，送摘要後回 summaryRunId |

1. 本人從原入口用 plan_get 續查 nextAction、expiresAt 與當前任務識別碼。
   待稿、候選待核准、待摘要各限 24 小時，以 Server UTC 為準。不得猜值、自報成功、
   弱化失敗斷言或自動改派模型。取消、改版、撤權或逾期即停止，改回背景來源須 Web 重選。
2. 執行前僅從本人 Web 核准待辦取得 approvalId，限同人、入口、工作區、工具及目標版本，
   15 分鐘內單次使用。不可用 requestId 或 assignmentId 代替。每筆新寫入用獨立 UUID
   requestId，斷線依上方對帳流程。approval_required 或 expired 回 Web 重新審查。
3. 例如本人核准已發佈版本後，將原始引數存入私有檔，沿用上述登入管線：

   ```sh
   enterprise-login --audience whippet-api --scope 'whippet.read whippet.execute' |
     WHIPPET_ORIGIN=https://whippet.example.org node integrations/enterprise.mjs external run_request "${TMPDIR:?}/run.json"
   ```

   收到 ID 後用 run_status 或 plan_get 查進度，以 report_get 查去敏報告。
   發佈只能由本人在 Web 核對同版證據與摘要後確認。不得透過 MCP 確認 Plan 或發佈。

### 放量前檢查

兩入口分別依 [A0～A8 與量測](../docs/requirements/external-ai/acceptance.md)驗收，
比對同權結果、撤權、重送與實際派工。查詢及計畫提案須零新增平台推論。
分列固定授權與增量費用，以整批嘗試費用除以成功發佈數，缺帳單或零成功列未知。
XA-06、雙入口驗收、成本核對與回復演練完成前維持關閉。越權、外洩或重複派工立即撤
execute 和 propose 寫入權，停用受影響 profile，撤套件與路由，清點待稿和 Run，
保留收據及稽核。驗舊核准與原鍵無法再寫、其他入口正常，對帳後才重新核准。

## A2 驗收與撤回

- **合成**。執行 `node --test integrations/clients.test.mjs` 驗證固定工具、模擬傳輸、
  分頁與拒絕。在已依序套用全部版本的隔離 PostgreSQL，從 services/server 執行
  `go test -tags integration ./internal/server/assembly -run TestXA02 -count=1 -v`。
  已通過雙 issuer 的 HTTP 初始化、工具清單與兩區結果比對。縮限 enterprise 後只見一區，
  停用其身分後原 token 收到 403，copilot 仍可讀兩區。這項測試由 Go 驅動 HTTP。
- **實際租戶受阻**。未安裝、未登入、未計量。待核准後分別用 Copilot 與企業程式重跑
  上述情境，核對 SSO、工具結果與稽核，分入口記錄關聯 ID、版本、延遲及授權費用，
  確認無模型呼叫或派工，依 [A2](../docs/requirements/external-ai/acceptance.md) 另存證據。
  未取得帳單的費用列未知。
- **撤回**。先撤回提案寫入權限，按目前 revision 將受影響入口所有政策明列
  enabled=false，必要時停用對應外部身分。重送舊 token 驗 403，同時驗另一入口。
  移除該 profile 並重啟，撤回測試套件、SSO 註冊與專屬預授權，或撤銷第二 IdP 的用戶端授權。
  最後一個入口停用時移除環境設定並重啟，驗新路徑 404、舊 /mcp 照常後移除閘道路由。
  清點待稿與 Run，保留稽核、收據和草稿，對帳與重新核准後才恢復。
