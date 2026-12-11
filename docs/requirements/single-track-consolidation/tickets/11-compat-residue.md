# 11: 相容殘留清除（第 3 階段 F）

**What to build:** STC-3～7 合併後，程式中仍有為舊資料、舊協定或舊客戶端保留的相容分支。依「不需要任何向下相容」原則全部刪除，讓 R5 的搜尋清單在程式中歸零。拆成三個可並行的子任務，依模組劃分寫入範圍。

**Blocked by:** 03、04、05、06、07（已合併）

**Status:** done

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
- [x] 11b Worker、Skill 與 agent-bridge：`runtimes/`、`skills/`
- [x] 11c Web：`apps/web/`

**驗證：** 各子任務跑自身模組的建置與測試（Server 需含整合測試）；`git grep -niE "legacy|compat|相容|舊版|升級前"` 在自己範圍內只剩已列保留理由的項目。

## 交接

- 11c Web 已統一腳本來源、Workspace 提案、版本與 Live View offer 的必填欄位，標籤只讀 Server，並刪除歷史交付紀錄。npm ci、正式建置（含型別檢查）、Workspace API（71 項）、測試帳號與 Live View（16 個情境）通過。指定搜尋只命中 package-lock.json 的第三方套件名稱 @babel/compat-data 與 character-entities-legacy，保留以鎖定建置與 Markdown 解析依賴。
- 11b：Worker 只接受明列的 `ai|manual` 來源（登入驗證用 `manual`），撰稿要求技能與工具清單，逐站提案分開驗證角色與帳號 ID，Live View answer 須有 offer ID，Worker 與 agent-bridge 改用 Workspace context；已移除兩份歷史交付文件。Worker npm ci、build、test（2/2）與 agent-bridge build、test（13/13）通過。指定搜尋僅保留 Responses 供應商協定、模組輸入匹配、工具 JSON Schema、MCP 版本協商，以及拒絕舊來源值的負面測試。整合時 11a 請核對登入驗證來源與停止派送 workspaceSettings。
### 11a 搜尋保留理由

- Corgi 上游的公司設定、工具與技能版本、可重用模組的適用條件，以及 Playwright HTML 報告的瀏覽器儲存處理，都是現行介面的一部分。
- 測試中的舊名稱分別指完整 API 與摘要的回應比較、內建種子、一般 HTTP、Manager 容量與取消、選用的報告能力、首次撰寫尚無驗證結果，以及不同工具組合的預算。這些測試涵蓋目前仍可由正常入口觸發的行為。
- 錯誤來源、缺少收據或權限、錯誤的 Gateway 派工、已移除的 HTTP 操作與不存在的歷史版本，均保留拒絕案例。

## 交接

11a 已同步 Server、Manager、V1、契約與種子資料，登入驗證派送使用 `manual`，Worker 派送已移除 `workspaceSettings`。Server build、vet、PostgreSQL 整合測試（`stc_w3`，`-race -p 1`）、11b Worker build、Manager build/test，以及 gateway smoke 的 `py_compile` 與 `--help` 均通過。
