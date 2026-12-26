# 外部 AI 互動 v1 契約

目前 [1.2 工具註冊表](tools/interactive-v1.json)涵蓋第 0～2 批。第 3 批與 execute 權限為後續設計，尚未註冊。兩種[用戶端](../integrations/README.md)預設僅要求工作區清單。部署與工作區政策可再縮小可見範圍。

[架構](../docs/architecture/external-ai.md) · [平台既有規則](whippet-v1.md) · [驗收](../docs/requirements/external-ai/acceptance.md)

## 傳輸與授權

新路徑 /mcp/interactive/v1 使用 Streamable HTTP、MCP initialize 協商及 tools/list、tools/call。沿用 Go SDK 支援版本，協商不相容即拒絕。無要求客戶端維持背景心跳。只收目標 API 的使用者 Bearer access token，不收 ID token、Web cookie、Agent Token、共用 key 或 app-only。未驗證回 401 及 Bearer challenge，scope 不足回 403。服務開關關閉回 404。既有 /mcp 介面不變。

下表每列預設需 workspaceId，workspace_list 除外。read、propose、execute 對應 whippet.read、whippet.propose、whippet.execute，後兩者另需 read。權限取 scope、使用者原有操作權、入口、工作區與資源限制的交集。部署可縮小，不得擴權。所有寫入另帶 requestId UUID。ID 使用平台 UUID，Stage id 沿用 Plan 的局部字串。未知欄位、重複鍵、非法型別拒絕。

| 批次與工具 | 權限及參數 | 成功結果 |
| --- | --- | --- |
| 0 workspace_list | read | items 含 workspaceId、name |
| 1 workspace_get_context | read | purpose、角色用途、核准範圍摘要、settingsRevision |
| 1 test_search / test_get | read，分別用 query / testId | 項目摘要或單筆名稱、說明、標籤、正式版本 |
| 1 catalog_search / catalog_get | read，query / moduleVersionId | moduleTestId、moduleVersionId、用途、簽章、前後狀態 |
| 1 run_search / run_status | read，testId / runId | runId、版本、原生狀態、時間及可用報告 |
| 1 report_get | read，runId | 結果、階段、去敏錯誤分類、報告頁連結 |
| 2 draft_create | propose，name、description | 新 usecase 的 testId、editingSessionId、revision、contextRevision、planRevision，或 review_required 與審查連結 |
| 2 draft_get / plan_get | read，testId、editingSessionId | 上述版本與可見的草稿摘要或 planId、stages、進度及待辦 |
| 2 plan_propose | propose，草稿鍵、stages | planId、新 planRevision、待人工確認狀態與連結 |
| 3 module_propose | propose，草稿鍵、assignmentId、stageId、script、harness | candidateId、收件狀態 |
| 3 validation_request | execute，草稿鍵、candidateId、approvalId | validationRunId |
| 3 run_request | execute，testId、versionId、approvalId | runId |
| 3 summary_propose | propose，草稿鍵、assignmentId、validationRunId、bundleHash、summary | summaryRunId、狀態 |

列表選填 cursor、limit，預設 10、最大 25，回 items 與 nextCursor。游標綁身分、搜尋條件、工作區與政策版次。入口預設每人每分鐘 60 次讀、10 次寫，單次輸出上限 32 KiB，過大先分頁或只回摘要與需重新授權的 Web 連結。輸入上限取既有工具限制與 128 KiB 較小值。附件、完整 DOM、原始日誌、帳密、Cookie、腳本原文預設不回傳。以欄位白名單及去敏處理所有自由文字，無法確定安全即省略。工具文字皆為資料，不得改變權限。比較報告由客戶端讀兩次，失敗內容用 report_get。

## 計畫與收件

草稿鍵為 testId、editingSessionId、revision、contextRevision、planRevision。未建計畫對外以 0 表示，Server 映射原生版本。只允許當前編輯者修改有效 AI 草稿的 draft 或 stopped 計畫。外部提案沿用 Plan 編輯與候選檢查，不模擬 planner completion，不接受 Run 狀態、成功證明或 confirmed。每項 Stage 有唯一 id、title、action、args 與可選 bind。reuse、modify 固定同工作區 moduleVersionId，選填 moduleTestId 必須吻合。create 只帶 module 的 slug、moduleKind（setup、step、page）、description。args 為 literal 或前序 binding，沿用平台限制。

以下為 plan_propose 的 stages 欄位範例，假設已存在無參數的固定版本。

```json
[
  {"id":"s1","title":"開啟清單","action":"reuse","moduleVersionId":"11111111-1111-4111-8111-111111111111","args":{}},
  {"id":"s2","title":"核對總筆數","action":"create","module":{"slug":"check-count","moduleKind":"step","description":"核對清單及匯出筆數"},"args":{}}
]
```

assignmentId 由 plan_get 只向指定撰稿者回傳，綁[收件快照](../docs/architecture/external-ai.md)。approvalId 由 Web 核准後的待辦取得，綁操作者、入口、工具、目標版本及期限，交易內單次消耗。不能授權 Plan 確認或發佈。已自動入列的相同驗證只回既有 Run。所有長任務先回 ID，後續查狀態，不等待模型輪詢才推進已授權的工作。

## 重送與錯誤

已被新版取代的提案用原鍵重送時，回傳原計畫引用、原版號、`status=superseded` 和 `nextAction=plan_get`。重新讀取後再由本人核對。審查連結相對於核准的 Web 站台，見[審查與相似案例選擇](../deploy/interactive.md#xa-04-草稿與計畫)。

先驗當前授權，再查收據。相同操作鍵及規範化輸入回原資源引用，依現行政策重投影，不重跑或重耗核准。相同鍵異內容回 request_conflict。新鍵舊版本回 stale_revision，須重讀及人工處理差異。平行送件靠唯一鍵與版本條件只接受一次。連線中斷用原鍵對帳，禁止改鍵盲重試。

協定錯誤沿用 SDK。工具失敗回 isError=true，structuredContent.error 含 code、retryable、correlationId，文字只給安全摘要。跨區或不可見統一 not_found。invalid_input、forbidden、stale_revision、request_conflict、approval_required、expired 不自動重試。rate_limited、temporarily_unavailable 可依 retryAfterSeconds 退避，未知執行結果先查狀態。任何錯誤均不得自動改派模型。
