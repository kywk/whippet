# Whippet 專案規範

使用繁體中文與台灣用語。

## 紅線

- **相容**：維持向下相容，優先加法變更，保留舊入口與預設行為。異動前比對 Git 歷史、既有資料、API、MCP、Worker、部署設定和用戶端契約。無法相容時，先說明影響、遷移與回復方案，取得使用者明確核准後再實作。
- **遷移凍結**：已合入主線或已套用的 Flyway migration 維持原檔。結構異動新增下一版 `V<N>__<description>.sql`，同步更新封裝、啟動與健康檢查，並驗證空庫建置、既有庫保留資料升級及重跑。禁止用清庫、改歷史或 repair 掩蓋差異。
- **測試意圖**：修復測試時保留原斷言與預期值。
- **Git**：可安裝依賴、建置映像與階段性提交。提交前載入 `smart-commit`，依[提交格式](.agent-rules/commit-message.md)。推送與改寫歷史需使用者明確指示。
- **隔離**：測試環境、測資、報告與暫存放 `~/workspace/tests/whippet/<任務>/`，worktree 放 `~/workspace/worktrees/whippet/<名稱>`。私人實驗放 `local/`，不提交。

## 共用設計

> **共用設計以 [DogStack](https://github.com/kywk/DogStack) 為準。** 任何介面、版型或樣式工作開始前，必須先讀 DogStack 的 [DESIGN.md](https://github.com/kywk/DogStack/blob/main/DESIGN.md)（本機位於 `~/workspace/DogStack`）。嚴格共用層與本檔衝突時，以 DogStack 為準。本專案的 `apps/web/src/dogstack.css` 由 DogStack 同步，禁止直接修改；共用元件的異動先改 DogStack，再同步回來。主色由本專案的 `--color-brand-*` 覆寫。

## 語言與文件

語言、文件與登入插畫的完整規則見 DogStack 的 [ARCHITECTURE.md](https://github.com/kywk/DogStack/blob/main/ARCHITECTURE.md)（本機位於 `~/workspace/DogStack`）。

- 介面文字只放語言包（`apps/web/src/locales/`、`apps/site/locales/`），程式不寫死文字，也不判斷特定語言。
- Server 給使用者看的固定句子須附代碼與參數，登記在 `contracts/server-codes.json`，並在各語言的 `server.json` 補上譯文。
- `README.md` 以英文為主，旁附 `README.zh-TW.md`。
- 重要文件的英文版在 `docs/en/`，中英同一次更新。改完執行 `node scripts/check-docs.mjs`。
- 登入插畫與 README HERO 使用同一張圖。登入頁左側在深淺主題都固定淺底。

## 動手前先讀

| 要做的事 | 讀 |
| --- | --- |
| 改產品行為、權限、狀態或驗收 | [SPEC.md](SPEC.md)，行為改變時同步更新 |
| 改 Web 介面 | 先讀 DogStack 的 [DESIGN.md](https://github.com/kywk/DogStack/blob/main/DESIGN.md)，再讀本 repo 的 [DESIGN.md](DESIGN.md)，依其版本規則升版 |
| 改資料、API、Worker 或通訊 | [架構](docs/architecture/design.md)、[平台契約](contracts/whippet-v1.md)、[路由索引](contracts/http-routes.md) |
| 改 Use Case、Module、MCP、Agent 或 adapter | [共用 Harness](docs/requirements/usecase-agent-platform.md#agent-harness)。規則變更涵蓋內建、MCP 互動與接單、所有 adapter |
| 選環境或加依賴 | [技術決策](.agent-rules/tech-stack.md) |
| 執行測試、判斷驗證範圍 | [驗證原則](.agent-rules/verification.md) |
| 接續任務、登記進度、交接 | [實作計畫](docs/tracking/implementation.md)、[追蹤規則](.agent-rules/tracking.md) |
| 派工或多人並行 | [分工](docs/tracking/delegation.md)。同一檔案同時只由一人修改 |

交付時列出變更、實際檢查與未驗證項目。
