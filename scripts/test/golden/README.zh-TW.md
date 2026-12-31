# 黃金任務集

[English](README.md) | 繁體中文

以 14 題固定任務檢查 AI 撰稿流程，分成新建、修復、複用、拆解、越界、注入頁、預算耗盡七類，各兩題。題目定義在唯讀的 `golden-v1.json`。

成本與品質的離線評分另見 [P10 離線評分](p10.md)，過去的驗收紀錄見 [M10.8 工作紀錄](../../../docs/tracking/m10-golden-baseline-log.md)。

## 離線驗證

不連線產品或模型，也不寫入資料。從專案根目錄執行，輸出目錄名稱須以 `m10-golden-score-guard` 結尾。

```sh
node scripts/test/golden-baseline.cjs --out /path/to/m10-golden-score-guard
node scripts/test/golden-offline.cjs --out /path/to/m10-golden-score-guard
```

第一個指令檢查題目定義，第二個以假 Server 回放評分規則。離線結果只證明評分腳本正確，不代表模型表現。

## 實際執行

實際執行會建立測試、呼叫模型並產生費用。先備妥：

- 專用環境，介面與 API 都是 `http://127.0.0.1:19087`。
- 專用工作區與已發佈的共用步驟，寫成 fixture manifest。欄位由 `golden-baseline.cjs` 的 `validateGoldenManifest` 檢查。
- QA 登入狀態。以 `POST /api/dev-login` 登入，把 `Set-Cookie` 的 `whippet_admin_session=<value>` 存成權限 `0600` 的檔案。

```sh
WHIPPET_UI_URL=http://127.0.0.1:19087 \
WHIPPET_API_URL=http://127.0.0.1:19087 \
WHIPPET_GOLDEN_SESSION_FILE=/path/to/session \
node scripts/test/golden-baseline.cjs --run-live --allow-mutation \
  --fixture-manifest /path/to/manifest.json --out /path/to/output
```

缺少任何條件時結果為 `BLOCKED`，不寫入資料。腳本不會發佈或確認網站範圍，結束時只清理自己建立的編輯週期。

評分只採用 Server 保存的狀態、草稿、驗證與版本。無法核對的項目記為 `UNVERIFIED`，不算通過。
