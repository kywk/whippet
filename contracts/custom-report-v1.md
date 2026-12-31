# CR1 客製報告契約

[English](../docs/en/contracts/custom-report-v1.md) | 繁體中文

## 正式 Run

`POST /api/tests/{id}/runs` 接受空 body 或 JSON 物件，沿用既有 Workspace 測試執行權限。

| 欄位 | 行為 |
| --- | --- |
| `versionId` | 選填。指定同一 Test 的已發佈版本，省略使用目前發佈版本。版本不屬於該 Test 時回傳 `404`。 |
| `customReport` | 選填布林值。省略時依選定版本是否已設定客製報告決定。`false` 關閉本次取證。版本無設定卻指定 `true` 時回傳 `409 custom_report_not_configured`。 |

Server 建立 Run 時一併固定版本與客製報告快照。CR1 整合測試建立單一 Test 的發佈版本時，在 `test_versions.custom_report` JSONB 欄位預置下方與派送相同的物件。未設定客製報告時，正式 Run 關閉客製報告。驗證、巡檢和複測等其他觸發來源預設關閉。

版本詳情及版本清單回傳 `hasCustomReport`。Run 詳情及測試的 Run 歷史回傳 `customReportEnabled`，可以辨認每次手動執行的選擇。HTML 已保存時另回傳 `customReportUrl`。開啟取證的 Run 另有 `customReportStatus`。

| 狀態 | 條件 |
| --- | --- |
| `pending` | Run 仍在執行流程中，報告尚未齊全。 |
| `ready` | HTML、完整索引及索引所列的所有同 attempt PNG 均已保存。 |
| `partial` | Run 已結束，仍可讀取部分報告。可能缺少 HTML、索引或 PNG，或索引記錄了未完成項目。 |
| `unavailable` | Run 已結束，HTML 與索引均未保存。 |

Run 的 `status` 及既有 `reportUrl` 分別提供測試結果及一般 Playwright 報告。

## Manager 與 Worker 派送

Manager 的 `hello.payload.customReportSchemaVersion` 為 `1` 時，宣告目前 Worker 映像支援本契約。映像以 `org.whippet.worker.custom-report=1` 宣告能力。省略或其他版本表示目前 Server 無法派送客製報告 Run。一般 Run 仍可派送。開啟取證的 Run 會等有能力的受管節點，重送派工也會重新核對連線的能力。

派送 `payload.customReport` 省略表示關閉。開啟時傳入固定的設定物件及同次 `versionId`。Worker 在 `/work/input.json` 接收相同物件，並以 `runId`、`attemptId`、`testId` 及 `versionId` 辨認其上下文。

```json
{
  "schemaVersion": 1,
  "items": [
    {
      "id": "total-after-submit",
      "stepId": "submit-order",
      "timing": "after",
      "title": "送出訂單後的總額",
      "description": "框出此次訂單的應付金額。",
      "capture": "element",
      "target": "[data-testid=order-summary]",
      "highlight": "[data-testid=order-total]"
    },
    {
      "id": "submit-summary",
      "stepId": "submit-order",
      "timing": "before",
      "title": "送出前檢核"
    }
  ]
}
```

- `items` 為陣列，最多 64 項。陣列順序是報告順序，`id` 在設定內唯一，`stepId` 對應腳本中的取證點。兩者接受 1 至 128 個 `[A-Za-z0-9_.:-]` 字元。
- `timing` 接受 `before` 或 `after`。`title` 必填，最多 256 個 UTF-16 單元。選填的 `description` 最多 2048 個 UTF-16 單元。
- `capture` 選填 `page` 或 `element`。`element` 需要 `target`。`target` 和 `highlight` 採 Playwright locator 字串，每個最多 1024 個 UTF-16 單元。省略 `capture` 時只記錄摘要，兩個 locator 欄位也省略。

## 附件與授權

| Worker 輸出與上傳名稱 | 清單 `kind` | 讀取格式與大小 |
| --- | --- | --- |
| `custom-report.html` | `custom-report` | `text/html; charset=utf-8`，上限 64 MiB。 |
| `custom-report.json` | `custom-report-index` | `application/json`，上限 1 MiB。 |
| `data/<40 個小寫十六進位字元>.png` | 沿用一般截圖 | `image/png`，與一般截圖共用個別及總量限制。 |

索引帶 `schemaVersion: 1`、`status: "complete" | "partial"` 與 `items`。每項含對應取證 ID、步驟和時機，`status` 為 `complete`、`partial`、`missing` 或 `not_run`。有保存截圖的項目附上相對 `artifact` 路徑，缺漏項目附上 `reason`。索引可提供該次執行的 `runId`、`attemptId`、`testId`、`versionId` 與 `testStatus`。上傳時若附 `runId` 或 `attemptId`，須與指定的執行相符。是否成功以 Run 狀態為準。

Manager 沿用 `POST /api/manager/runs/{id}/artifacts/{name}`、節點授權與 `X-Attempt-Id`，應先上傳已取得的 PNG，再上傳 HTML 與索引。名稱、索引內容或未開啟取證回傳 `400`，超出大小回傳 `413`，attempt 不符、已結束或同名內容衝突回傳 `409`。客製報告上傳失敗時仍傳送該次測試結果。

使用 `GET /api/runs/{id}/artifacts` 列出當前 attempt 附件，並依同一 Workspace 權限取得個別附件。HTML 使用安全沙箱與既有 Run 限定附件連結，可用相對的 `data/…` 路徑讀取同 Run PNG。頁面使用靜態 HTML 與內嵌樣式。

## CR2 編輯對話與預覽

下列 REST 路徑以 `/api/tests/{testId}/editing-sessions/{sessionId}/custom-report` 為前綴，使用有 Workspace 測試權限的 QA 平台身分。回應欄位的 ID 皆為 UUID。

| Method 與相對路徑 | Request body | 回應 |
| --- | --- | --- |
| GET 前綴 | 空 | `200`，目前草稿的客製報告狀態。 |
| POST `/decision` | `{revision,stateRevision,action,requestId?}` | `200`，更新後完整狀態。 |
| PUT 前綴 | `{revision,stateRevision,settings}` | `200`，保存候選設定並回傳完整狀態。 |
| POST `/previews` | `{revision,stateRevision,requestId,sourcePreviewId?}` | `202`，預覽物件。 |
| GET `/previews/{previewId}` | 空 | `200`，包含目前證據狀態的預覽物件。 |

狀態為 `{draftRevision,stateRevision,validationReady,behaviorConfirmed,decision,candidate?,latestPreviewId?,previewRequestId?}`。`stateRevision` 從 0 開始，設定、決定及預覽寫入時遞增。`decision` 為 `undecided`、`configure` 或 `skip`。`candidate` 與 v1 派送設定同形。`latestPreviewId` 指同次草稿最近建立的預覽。改設定後可選它作為重製來源。腳本修訂或正常驗證重新綁定後，狀態回到等待目前驗證與 QA 行為確認。

- `confirm_behavior` 確認最新已通過且可讀的正式驗證。QA 確認後可選 `configure` 開始設定，或 `skip` 記住略過。`discard` 放棄客製報告並記為略過。已略過者可主動重新選擇設定。
- `authorize_preview` 接受 QA 指定的 `requestId`。同次候選設定的一次性試跑權限會進入下一次 author 快照。設定有變動或完成試跑即清除授權。QA 也可以直接使用 `POST /previews` 啟動試跑。
- `settings.items` 的每個 `stepId` 都須對應草稿的 `await reportStep(page, "literal-id", …)` 取證點。空陣列適用摘要預覽。

預覽回傳 `{id,draftRevision,evidenceRunId,settings,status,runStatus,reportUrl?,indexUrl?,sourcePreviewId?,createdAt}`。`status` 採前述 `pending`、`ready`、`partial` 或 `unavailable`，可與同次測試結果 `runStatus` 一起閱讀。新試跑沿用正式驗證的腳本、站點、角色、期限及取消；既有正式驗證證據與發布綁定保留。派送維持 `kind:"run"`，自草稿預覽附頂層 `revision` 並省略 `versionId`，Worker 索引與 HTML 顯示該草稿 revision。預覽只執行 Playwright，由支援客製報告的受管 Manager 從本地佇列領取，所有 Workspace 均可使用，無須設定 Corgi。

重製時提供相同草稿的 `sourcePreviewId`。完成的證據 Run 有索引，且項目 ID、步驟、時機、截圖範圍、定位目標及框線設定相同時，沿用該 Run 的索引及 PNG，依目前標題、說明與順序產生新預覽。索引的 `steps[].assertion.expected` 和 `actual` 仍來自同一次執行。附件缺漏會在預覽顯示。修改取證設定後建立新的試跑。

同一編輯週期的 `requestId` 與相同參數重送回同一 `id` 及 `evidenceRunId`。相同 ID 搭配不同參數、舊 revision 或狀態版本、缺少 QA 行為確認或錯用重製端點時回 `409 conflict`。不合法欄位或未知步驟回 `400 invalid_request`。跨 Workspace 或以其他 Session 的 ID 請求時回 `404 not_found`，Agent Bearer 呼叫 QA REST 時回 `403 forbidden`。

Run 歷史由 `GET /api/tests/{testId}/runs?view=summary&scope=editing&editingSessionId={sessionId}` 讀取，客製預覽列為草稿驗證。`scope=formal` 讀取已發佈版本執行。分頁歷史和 `GET /api/tests/{testId}/versions?view=summary` 回 `{items,nextAfter}`，省略 `view` 時回 `{items}`。附件清單為 `{items:[{name,kind?,size,contentType,url}]}`。

### CR2 共用 Harness

Registry 17.1 的工具透過既有 Manager HTTPS callback 或 MCP `task_tool_call` 執行。MCP 互動入口從 `author_start` 取得任務，接單入口從 `task_claim` 取得任務。Builtin、Vercel 與 pi 走相同受管 Harness。工具回執沿用相應入口的 Run、attempt 與 call ID，所產生的預覽也可使用上述 REST 與同一 `evidenceRunId` 查核。

單一 Test 以 `author_start` 進入客製報告時，草稿須由 AI 產生，Workspace 的網站範圍須已確認。使用同 Workspace 的 Agent Token、目前編輯週期、草稿 revision 及 contextRevision。`author_start` 為本次互動使用外部作者，Workspace 可維持既有作者引擎設定。

| 工具 | 參數 | 結果 |
| --- | --- | --- |
| `propose_custom_report` | `{stateRevision,settings}` | 完整狀態 |
| `request_custom_report_preview` | `{stateRevision,requestId}` | 預覽物件 |
| `read_custom_report_preview` | `{previewId}` | 預覽物件 |

AuthorInput 的 `customReport` 與 QA 狀態物件同形。Server 會核對目前 Workspace、編輯週期與版本，以及快照所允許的工具。試跑同時需要凍結的 QA 授權與仍有效的候選設定。參考指引為 `whippet://skill/test-author/references/custom-report`。

## CR3 採用、發佈與繼承

QA 以平台登入 Session 使用上述前綴的 `POST /adopt`，帶入 `{revision,stateRevision,previewId,requestId}`。成功回 `200`，以及含 `adoptedPreviewId` 的完整狀態。Server 在同次交易確認 QA 身分、目前草稿、當前候選設定、最新預覽、正式驗證成功、證據 Run 測試成功和必要取證齊全。過期回 `409 custom_report_preview_stale`，測試或取證未完成回 `409 custom_report_preview_incomplete`。同一 Session、QA 與 `requestId` 的原請求重送回原採用回執，發佈結束後仍可重送。相同 ID 搭配不同參數回 `409 conflict`。

既有 `POST /api/tests/{testId}/publish` 將有效採用設定與來源預覽一併固定到新版本。版本詳情可用 `customReportPreviewId` 辨認採用來源。新編輯週期沿用來源版本的設定，正常驗證成功及 QA 確認後選 `configure` 即會帶入候選設定。新草稿有自己的驗證、預覽及採用記錄。選擇 `skip` 或 `discard` 後可按原流程發佈一般版本。
