# Whippet 專案規範

使用繁體中文與台灣用語。優先交付可操作的 MVP。

- 開發須維持向下相容，禁止未經使用者明確核准的 breaking change。異動前比對 Git 歷史與既有資料、API、MCP、Worker、部署設定和用戶端契約。優先採加法變更，保留舊入口與預設行為。若無法相容，先說明影響、遷移及回復方案，取得核准後再實作。
- 已合入主線或已套用的 Flyway migration 一律凍結，不得修改、改名、刪除或重用版本。結構異動新增下一版 `V<N>__<description>.sql`，同步更新封裝、啟動及健康檢查。驗證空庫建置、既有庫保留資料升級及重跑，禁止用清庫、改歷史或 repair 掩蓋差異。
- 修改 Web 介面先讀 [DESIGN.md](DESIGN.md)，依設計版本與聯動範圍更新共用樣式、權限入口及瀏覽器回歸。
- 功能範圍與驗收從 [MVP 規格](docs/requirements/mvp.md)進入。變更資料、API、Worker 或通訊時核對[架構](docs/architecture/design.md)與[平台契約](contracts/whippet-v1.md)。
- 修改 Use Case、模組、MCP、Agent 或 adapter 前讀[共用 Harness](docs/requirements/usecase-agent-platform.md#agent-harness)。規則變更須同步涵蓋內建、MCP 互動與接單、所有支援的 adapter，依[驗證原則](.agent-rules/verification.md)逐入口驗收。
- 開工與交接查[實作計畫](docs/tracking/implementation.md)及[追蹤規則](.agent-rules/tracking.md)。派工、並行或改共同介面先查[分工](docs/tracking/delegation.md)，同一檔案同時只由一人修改。
- 新增檔案或建立 worktree 看[專案結構](.agent-rules/project-structure.md)，選環境或依賴看[技術堆疊](.agent-rules/tech-stack.md)。私人實驗腳本、設定與說明放 `local/`，不提交。測試環境與產物依[驗證原則](.agent-rules/verification.md)隔離。
- 可安裝依賴、建置映像與階段性提交。每次提交前載入 `smart-commit` 並核對[提交格式](.agent-rules/commit-message.md)。推送與改寫歷史需另有明確指示。
- 交付時列出變更、實際檢查與未驗證項目。
