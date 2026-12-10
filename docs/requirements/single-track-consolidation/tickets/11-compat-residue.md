# 11: 相容殘留清除（第 3 階段 F）

**What to build:** STC-3～7 合併後，程式中仍有為舊資料、舊協定或舊客戶端保留的相容分支。依「不需要任何向下相容」原則全部刪除，讓 R5 的搜尋清單在程式中歸零。拆成三個可並行的子任務，依模組劃分寫入範圍。

**Blocked by:** 03、04、05、06、07（已合併）

**Status:** todo

## 共同決策（三個子任務一致套用）

- `scriptOrigin` 只剩 `ai`、`manual`，而且必填。刪除 `legacy` 列舉值、預設補值與「來源未記錄」顯示。
- Workspace 提案只接受現行形狀（每個網站都有 `testScope` 與 `testAccounts`），刪除舊形狀。
- 角色與帳號只認現行 ID，刪除「舊角色 ID 視同帳號 ID」。
- Live View 的 offer 必須帶 ID，刪除無 ID 的初次 offer 相容。
- 刪除 Web localStorage 舊標籤（以 Server `tags` 為唯一來源）。
- 刪除「舊版資料／升級前／舊列／舊客戶端」等只為歷史資料存在的分支、預設值、nullable 欄位與 fallback。欄位改成 `NOT NULL` 時，同步修改 V1。
- 刪除 `DELIVERY*.md`、`M10-SHOP-*.md` 等歷史交付紀錄；README 中過時的說明（例如自寫遷移器、`schema_migrations`）改為現況。
- 「相容」若是現行協定本身的規則（例如 JSON schema 相容判斷、Corgi 上游欄位），予以保留，並在交接中列出保留理由。

## 子任務

- [x] 11a Server、Manager、V1 與契約：`services/`、`contracts/`
- [ ] 11b Worker、Skill 與 agent-bridge：`runtimes/`、`skills/`
- [ ] 11c Web：`apps/web/`

**驗證：** 各子任務跑自身模組的建置與測試（Server 需含整合測試）；`git grep -niE "legacy|compat|相容|舊版|升級前"` 在自己範圍內只剩已列保留理由的項目。

### 11a 搜尋保留理由

- Corgi 上游的公司設定、工具與技能版本、可重用模組的適用條件，以及 Playwright HTML 報告的瀏覽器儲存處理，都是現行介面的一部分。
- 測試中的舊名稱分別指完整 API 與摘要的回應比較、內建種子、一般 HTTP、Manager 容量與取消、選用的報告能力、首次撰寫尚無驗證結果，以及不同工具組合的預算。這些測試涵蓋目前仍可由正常入口觸發的行為。
- 錯誤來源、缺少收據或權限、錯誤的 Gateway 派工、已移除的 HTTP 操作與不存在的歷史版本，均保留拒絕案例。

## 交接

11a 已同步 Server、Manager、V1、契約與種子資料，登入驗證派送使用 `manual`，Worker 派送已移除 `workspaceSettings`。Server build、vet、PostgreSQL 整合測試（`stc_w3`，`-race -p 1`）、11b Worker build、Manager build/test，以及 gateway smoke 的 `py_compile` 與 `--help` 均通過。
