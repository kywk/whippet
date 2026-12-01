# CR1 客製報告契約

## 正式 Run

`POST /api/tests/{id}/runs` 接受空 body 或 JSON 物件，沿用既有 Workspace 測試執行權限。

| 欄位 | 行為 |
| --- | --- |
| `versionId` | 選填。指定同一 Test 的已發佈版本，省略使用目前發佈版本。版本不屬於該 Test 時回傳 `404`。 |
| `customReport` | 選填布林值。省略時依選定版本是否已設定客製報告決定。`false` 關閉本次取證。版本無設定卻指定 `true` 時回傳 `409 custom_report_not_configured`。 |

Server 建立 Run 時一併固定版本與客製報告快照。CR1 整合測試建立單一 Test 的發佈版本時，在 `test_versions.custom_report` JSONB 欄位預置下方與派送相同的物件。舊版本與舊 Run 的空值視為關閉。驗證、巡檢和複測等其他觸發來源預設關閉。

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
