# 06: 前端 API 收斂與 mock 刪除（第 3 階段 D）

**What to build:** `WhippetApi` 本卡範圍內的方法改為必填，刪除 mock adapter，清除已刪除功能留下的型別、樣式與入口。規格依據見 [spec.md](../spec.md) 的決策 8。

**Blocked by:** 05

**Status:** done

- [x] 刪除 `mock.ts`，以及只被 mock 使用的程式。
- [x] `WhippetApi` 的選用方法（例如 `listCatalog?`、`continueAuthor?`、`adminWorkspaces?`、`draftCustomReport?`）改為必填，呼叫端刪除「不可用」分支與相關提示。
- [x] 刪除未被引用的元件、樣式與型別（以 `tsc --noUnusedLocals` 或等效工具輔助）。
- [x] 逐一檢查 `PlatformPreview` 等歷史預覽頁面：沒有正式入口者刪除，有入口者保留。

**Owner：** Web Agent。**可寫入：** `apps/web/`。

**驗證：** `tsc` 與正式建置通過。Chrome 由總指揮於整合時走一次登入 → 全站管理 → Workspace → 對話撰稿 → 發佈 → 正式 Run 報告。

## 交接

Web 改用 HTTP API，已清除本卡的選用分支、mock 與 M10 合成預覽；`npm run build` 通過（含 `tsc --noEmit`）。引擎、AI 管理與團隊介面依分工由 STC-3/4/5 處理，Chrome 主流程由總指揮整合驗證。
