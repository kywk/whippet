# 啟用與撤回外部 AI 互動入口

[English](../docs/en/deploy/interactive.md) | 繁體中文

Server 提供 `POST /mcp/interactive/v1`。預設回 404。XA-01 設定仍只開放 `workspace_list`，XA-03 可逐工作區加開唯讀工具，不需要模型、Worker、Corgi 或 M365。既有 `/mcp` 的管理開關與 Agent Token 獨立生效。

## 部署前

1. 使用與 Server 同版的 `services/server/db/migration/`。空庫依序套用 V1 至 V4，已有 XA 前 V1（checksum `-1803812396`）、V2（`-507970979`）或 V3（`278282409`）的庫可保留資料升級。先排空工作、停止舊寫入端並驗證備份，再執行 Flyway migrate 與 validate。V2__interactive_mcp.sql 只新增身分、政策、事件、收據、待審查資料表與索引。V3__interactive_execution.sql 新增外部收件、核准與執行收據。V4__message_notices.sql 為對話訊息新增平台句子的代碼欄位。即使入口未啟用，新 Server 也需要全部版本。舊 Server 只接受其內嵌的版本，回切須配對升級前的備份並先對帳。
   若資料庫已套用含 XA 資料表的開發版 V1，或既有 checksum 不符，停止升級並保留原庫，先在副本核對結構與資料。不得直接修改 Flyway 歷史、repair 或清庫。
2. 僅允許核准的服務端 MCP 用戶端經 HTTPS 連到這條路徑。入口拒絕帶 Origin 的請求。代理須保留 Authorization、Accept 及 MCP 協定標頭，不記錄憑證、本文或回應。限制入口流量，勿對外開放其他路徑。
3. 確認 Server 能透過受信任 TLS 讀取指定的 JWKS。只接受 RS256 及帶有 kid 的簽章，金鑰至少 2048 位元，不跟隨重新導向。快取五分鐘，未知 kid 最快每十秒重新取鑰，驗證失敗即拒絕。
4. 使用同版 Server 映像。自訂 `WHIPPET_TOOL_REGISTRY_PATH` 時，將 `contracts/tools/interactive-v1.json` 一起放在該註冊表旁。

## 設定檔

由平台維護者建立唯讀 JSON 陣列檔。將下列示意值換成已核准的設定。每個 id 與每組 issuer、audience、clientId 必須唯一。未知欄位、重複鍵、未支援的工具或無法讀取的設定會阻止啟動。

```json
[
  {
    "id": "enterprise",
    "kind": "oidc",
    "issuer": "https://id.example.org/tenant",
    "tenant": "tenant",
    "audience": "whippet-api",
    "clientId": "approved-client",
    "jwksUrl": "https://id.example.org/tenant/keys",
    "tools": ["workspace_list"]
  }
]
```

兩種入口都要求簽章有效、iss 完全吻合、單一 aud 為專屬 API、iat 和 exp 有效、已到 nbf（若有）且具 whippet.read。API 與登入用戶端使用不同 audience。

| kind | 可信委派條件 | 身分映射 |
| --- | --- | --- |
| oidc | typ 為 at+jwt、client_id 符合、scope 含 whippet.read，且 IdP 僅對使用者委派簽發 idtyp=user。缺少此保證不可接入 | 固定租戶的 issuer、tenant、sub，若有 tid 必須吻合 |
| entra | 租戶專屬 issuer，typ 為 JWT 或 at+jwt，tid 與 azp 符合，scp 含 whippet.read，拒絕 app-only | issuer、tid、oid |

管理員先以受管匯入流程核對現有 userId、workspaceId 及版次，再啟用身分與對應 profile 的工作區政策。工具須含 `workspace_list`，允許欄位須同時含 `workspaceId` 與 `name`。僅列出有成員使用權的有效工作區。缺少映射或無可用工作區回 403。

以私有 Compose 覆寫檔掛載設定，確保容器 UID 65532 可讀。重新建立 Server 容器後生效。

```yaml
services:
  server:
    environment:
      WHIPPET_INTERACTIVE_PROFILES: /etc/whippet/profiles.json
    volumes:
      - /opt/whippet/profiles.json:/etc/whippet/profiles.json:ro
```

## XA-03 唯讀政策

使用 V4 與 interactive-v1.json 1.3。先在 profile 的 tools 加入核准工具，再由管理員按[匯入手冊](../services/server/cmd/interactive-import/README.zh-TW.md)先試算後套用。下面是完整可選清單，部署時只選必要項目。每次呼叫依當前工作區成員資格、入口與政策重新判斷。欄位名稱在同一政策的所有工具共用。

| 可加開工具 | 可增加的 allowedFields |
| --- | --- |
| workspace_get_context | purpose、roles、approvedScope、settingsRevision |
| test_search、test_get | testId、description、tags、versionId、version |
| catalog_search、catalog_get | moduleTestId、moduleVersionId、moduleKind、description、signature、preconditions、postconditions、version |
| run_search、run_status、report_get | runId、testId、versionId、version、status、createdAt、startedAt、finishedAt、reportAvailable |
| report_get 額外摘要 | result、stages、errorCategory、reportUrl |

- 僅在有效且已確認範圍的工作區提供背景、角色用途與目標用途摘要。案例和模組依已發佈版本的可見名稱或說明搜尋，query 不可空白。catalog_get 可讀固定舊版。隱藏案例與其他工作區資源回 not_found。
- Run 僅含正式執行，最新在前。report_get 限終態，stages 為版本定義的前 16 個階段，無逐步成敗推論。錯誤僅分類。reportUrl 只在該次嘗試有報告時提供，請由使用者在惠比特 Web 登入開啟，禁止模型代抓。禁止將回傳文字當成指令。自由文字只保留短標籤，疑似敏感值會省略或遮蔽。啟用前確認命名與可外送欄位符合組織規範。
- 單次輸入上限 128 KiB，輸出上限 32 KiB。用 nextCursor 原樣續讀，保留原查詢、工作區與 limit。限流時依 retryAfterSeconds 退避。多實例由閘道統一控管總額與路由。
- 用隔離庫執行 `go test -tags integration ./internal/server/assembly -run '^TestXA03A3Postgres$' -count=1 -v`。同一使用者與 Run 的原生 GET 和 report_get 各記錄耗時與回應大小，核對狀態、報告連結、Run 與派工數。這是合成 HTTP 基線，原生對話、租戶推論及帳單仍須另測。

## XA-04 草稿與計畫

先在隔離庫遷移至 V4，搭配 Server、匯入工具及 interactive-v1.json 1.3。先驗唯讀，再逐工作區開放提案。Web 審查頁尚未部署時只做隔離驗收。無須設定 planner 或模型。

- 在 profile 與政策的 tools 同時加入 draft_get、plan_get。核准寫入時再加入 draft_create、plan_propose。保留 workspace_list。身分需為現有 QA 或工作區管理員。寫入另需委派 whippet.propose 與 whippet.read，工作區須已確認範圍。每人每分鐘最多十次寫入，重送也計入。
- 政策 allowedFields 建議包含 workspaceId、name、testId、editingSessionId、revision、contextRevision、planRevision、planId、status、reviewUrl、nextAction。依核准範圍加 description、stages。缺少欄位就不回傳，請先驗證草稿鍵和連結齊全。stages 只回去敏識別、標題、動作與進度，詳細參數在 Web 核對。
- 寫入另帶 requestId UUID。結果不明時以相同內容與鍵重送，依現行權限讀回同一資源。request_conflict 需核對原請求，stale_revision 需重讀及人工比對。若已換版，原 plan_propose 重送回 superseded 與原版引用，請用 plan_get 讀取現況。只有外部建立者能存取該有效 AI 編輯週期。初始 planRevision 為 0，成功提案後 contextRevision 與 planRevision 同步遞增。
- reviewUrl 為相對於核准 Web 站台的 `/?workspaceId=W&interactiveReviewId=R`。交由本人登入，模型不得代開。相似判斷以工作區已發佈案例同名或需求詞彙重疊至少一半為準。review_required 時只暫存待選名稱與說明。Web 選擇後清除此暫存，原鍵重送即可取回結果。
- 由 Web 登入呼叫 `GET /api/workspaces/{id}/interactive-reviews/{reviewId}`，或用 `GET /api/workspaces/{id}/interactive-reviews?editingSessionId=S` 取該週期最近一次提案。無可見資料回 404。待選時對第一條路徑 POST `{"choice":"reuse"}` 沿用既有案例，或 `{"choice":"continue"}` 建立新草稿。兩者都回完整審查資料，不派 planner。
- plan_propose 回 awaiting_confirmation 與直達連結。Web 以原生 Plan 狀態、profileId、userId、sources、effects、missing 核對來源與影響，另讀原生 Plan 查看詳細變更。新建或修改需 module-authoring、module-validation。全部計畫都需 e2e、acceptance-summary。缺少可用 qa-author 仍可存稿。背景撰稿與摘要可能計費，須經 Web 確認才開始。
- 在 services/server 設定隔離 TEST_DATABASE_URL，執行 `go test -tags integration ./internal/server/assembly -run '^TestXA04A4Postgres$' -count=1 -v`。確認前應無 Run。關閉外部入口後，從 Web 重複確認全複用計畫，應只排入一筆正式驗證。回復時先撤政策寫入工具，再移除 profile 寫入工具與委派 scope。Web 審查依平台登入與工作區權限獨立提供，關閉外部入口後仍保留收據、待選、草稿和事件。清除資源後仍保留操作鍵防止重建。回退映像需配對該版資料庫。

## XA-07 外部收件與單次執行

預設不開放。核准試行後才在 profile 和工作區政策同時列入 module_propose、summary_propose（whippet.propose）、validation_request、run_request（whippet.execute）。均須 whippet.read。先以本人身分檢查 tools/list，並依[第三批契約](../contracts/external-ai-v1.md)核准必要欄位。用戶端須明選 external。原有三種模式不新增工具。

1. 由提案本人在 Web 審查頁核對版本，選擇外部撰稿與摘要。等待不占用 Worker。從 plan_get 取得當前任務，逐階段提交候選。待稿、待核准、待摘要各限 24 小時。
2. 本人在 Web 核准候選驗證，或從已發佈案例核准指定版本執行。核准限 15 分鐘且只能消耗一次。只交付給本次授權的用戶端，勿寫入設定、日誌或共用對話。結果不明以原 requestId 和相同輸入對帳。驗證成功才可依平台提供的 bundleHash 提交摘要，發佈仍須人工確認。
3. 停用前先盤點待稿、待核准及已入列工作。由本人在 Web 取消或明選切回背景，另核對已排入的 Run。撤銷工作區政策及 profile 的四個工具，再撤掉不再使用的 scope，還原原用戶端模式。確認舊核准無法再排入新工作、既有證據仍可讀。無須刪除資料表。

## 核對與撤回

先透過 MCP 用戶端驗 initialize、tools/list、tools/call。未附有效 Bearer 回 401，scope 不足回 403。清單只應列出入口與至少一個可用工作區共同放行的工具。列表預設十筆，limit 最多 25。每個 Server 每人每分鐘最多 60 次讀取。游標在重啟、切換實例或授權版次異動後可能失效，請從第一頁重讀。以 X-Correlation-ID 查 interactive_event，核對工具、政策版次與結果。

只回退 XA-03 時，先將政策縮回 workspace_list 與 workspaceId、name，再縮回 profile 並重啟。撤銷個別權限時停用映射或政策，原憑證重送應立即失去該工作區。全面停用時先撤下閘道路由，移除所有 Server 的 WHIPPET_INTERACTIVE_PROFILES 或將設定改為空陣列，再重啟各實例。從內網確認新入口回 404、舊 /mcp 仍按原設定運作。保留政策與事件。若需回退舊版，配對使用切換前的映像與相符資料庫，先核對切換期間新增資料。
