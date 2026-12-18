# Corgi SP6 串接實證與差異（AA-04）

[corgi.md](corgi.md) · [AA-04](tickets/aa-04.md) · fixture：[scripts/test/corgi-sp6](../../../scripts/test/corgi-sp6)

## 1. 版本鎖定

| 項目 | 結果 |
| --- | --- |
| Corgi HEAD | 3d126ef94f05a9e18ce0260680d043cb88a2e59a，與設計基準相同，無差異；工作樹乾淨 |
| sdks/go | 同 SHA（最後變更提交亦為 3d126ef）；module github.com/whippet/corgi/sdks/go，go.mod 為 go 1.23 |
| SDK 測試 | `/opt/homebrew/bin/go -C sdks/go test -count=1 -v ./...`（go1.27.5）：兩個套件 ok；103 筆 `=== RUN` 含 Subproject 名稱（AC01/08/09/10/11、Vectors、Retry、Query、SharedConnection、Transfer…），皆 PASS，非 no tests。屬上游模擬測試 |
| Go 版本 | SDK 本身只需 1.23；1.25 僅為其測試的 testing/synctest 所需。依賴 go 1.21/1.21/1.16。services/server 維持 go 1.23.0 不需升級即可 require SDK（未實際以 1.23 toolchain 編譯：本機無，未驗）。Dockerfile 的 golang:1.23.12 建置需 AA-12 實測 |

## 2. 必做實證逐項

標記：**真實**＝真實 Gateway＋Postgres（隔離庫）；**模擬**＝SDK/上游 httptest；**未驗**。

### 2.1 自訂 Skill 子案引用與載入 — 部分；載入端未驗
- 真實：Manifest 離線 Validate 通過（見 §3）。上游 TestSubprojectAC07Inheritance 真實通過（繼承、配給隔離）。
- **G2（設計限制）**：Manifest 1.0 禁止套件／附件，資源只有一個 ≤32768 bytes 正文。Whippet 技能含 references 與 `read_skill_reference` 工具，只能內嵌攤平（最大 9,709 B，皆未超限），失去獨立 reference 與其 sha256 語意。保留 references 需走 Corgi 管理員 Skill 套件（agent-resources-v1 B4，由管理端上傳、節點預裝），不經 Manifest。
- 未驗：子案當地資源同摘要、實際節點載入主文與 references（需真實 Worker 節點，未啟動）。阻擋：AA-13 宣稱「載入正確」。

### 2.2 原生派工後查詢／取消／重啟對帳 — **缺口 G1（真實重現）**
- 事實：`*corgi.Subproject` 只有 Close/Invoke/Refresh/Status；無 GetTask/CancelTask。`Invoke` 回傳的 Task 只含 ID、ContextID、Status、Output，無別名。AgentStatus 無 alias。上游範例 checkHistory 硬編碼 alias=需求名。
- 真實重現（Corgi 3d126ef 的 integration fixture 之拷貝，隔離庫）：需求 `writer` 配給發布別名 `alternate`，送件成功後：

| 動作 | 路徑別名 | 結果 |
| --- | --- | --- |
| GET task | /agents/writer（SDK 依需求名建的路徑） | 404 |
| GET task | /agents/alternate | 200 |
| POST :cancel | /agents/writer | 404 TASK_NOT_FOUND |
| POST :cancel | /agents/alternate | 200 TASK_STATE_CANCELED |

  探針：[aa04_alias_test.go.txt](../../../scripts/test/corgi-sp6/upstream-probes/aa04_alias_test.go.txt)，置於 Corgi 原始碼拷貝 integration/ 後以 `GATEWAY_TEST_DATABASE_URL` 執行 `-run TestAA04AliasTaskAccess`。
- 子案消費端無法列別名（child 的 `/agents` 目錄回 404），別名僅管理端預覽可見。Whippet 不得推算別名或手寫 HTTP 旁路。
- 重啟：SDK 的 `p.tasks` 釘選只在記憶體，且終態即刪；重啟後以 taskId 補件回 versionConflict（程式閱讀，未跑）。
- 回應遺失：上游 TestSubprojectTransferLateResponses（模擬）涵蓋 SDK 行為；Whippet 側需以穩定 messageId 重播原鍵，未實跑。
- **阻擋**：AA-13 的查詢、取消、重啟對帳（需求名≠別名時）。**需補 SDK**：`Subproject.GetTask(ctx, requirement, taskID)`、`CancelTask(...)`，或 `Task`/`AgentStatus` 回傳 alias/publicationId 與配給 bindingId/revision，並以需求名解析路徑。責任：Corgi SDK。
- 最小拒絕案例（Whippet 側）：任務無可信別名對應時，查詢／取消回「不可判定」，保持 attempt 為待對帳，不猜別名。

### 2.3 子案工具核銷與資源租約 — 拒絕端已證；放行端確認為缺口 G3
- 真實／單元：`go test -run TestChildRuntime ./internal/gateway`（Corgi，無 DB）PASS：child 路徑 allow 僅 availability、messages:send/stream、mcp、agents/*、artifacts/download；`/tool-grants/*/consume`、`/resources/leases`、`/agents`（目錄）、`/registrations`、`/workflow-runs`、`/subprojects` 皆拒絕。
- 結論：子案任務目前**無合法工具核銷與資源租約通路**。需 Corgi grant 的工具必須在 AA-13 阻擋，不得假造核銷。受管瀏覽器由 Whippet 自管不受影響。責任：Corgi Gateway（需提供子案合法核銷）。

### 2.4 執行 Agent 身分與委派能力 — 未提供可信映射（G4）
- 契約有 node_id、attempt_id、lease_version、`output_required`、resources loaded 回條（worker-mcp-v1、agent-resource-runtime-v2），但消費端 SDK 的 Task 不含執行節點／個體；無對接 Whippet Bridge 個體的秘密通道或可驗證綁定。未啟動真實 Worker，未驗。
- 處置：AA-13 只開放「受管」與已證明能力；Corgi 路徑的 agent_tool/agent_direct 帳密交付一律拒絕（與 contracts/agent-access-v1.md 一致：Corgi 未能綁定同一實際收件者時禁止交付）。需補：Task 回傳實際 node/attempt 識別與可驗證回條。

## 3. Manifest 離線 Validate（真實 SDK）
- namespace `whippet`；八份技能 whippet.{workspace-author, usecase-planner, catalog-reuse, test-author, playwright-authoring, module-authoring, usecase-healer, acceptance-summary} version 1.0.0；需求 workspace-setup（必要 workspace-author）、qa-author（必要 usecase-planner/test-author/module-authoring/acceptance-summary/playwright-authoring；選用 catalog-reuse/usecase-healer），對應 spec 角色表。
- Validate 通過；manifestHash `sha256:5d362472e23a14293747da0b71535dd5c5efd45f2525cc4b51cbf70c022fc553`（重算一致）。
- 反例皆被拒：無 namespace、正文 >32 KiB、重複技能、保留命名空間 corgi、file 路徑逸出。
- 注意：未知引用離線 Validate **不報錯**（缺件在 Plan／Register 由 Gateway 阻擋，未驗）。Plan/Register/Connect 未對真實 母案 Gateway 執行。
- 輸入／輸出 Schema 為占位（task 字串／proposal、candidate 物件），AA-12 須依 agent-access 契約定稿，改動即改 hash。

## 4. 真實 Gateway 實跑（隔離）
在 whippet-aa-testdb 以上游 testdb 建立／丟棄 `corgi_tpl_*`、`corgi_test_*` 庫（未連 cowyao-*、未寫共用庫）。PASS：TestSubprojectAC06Execution、AC07Inheritance、TestSP4ExecutionReturn、TestSP4HistoryAC15Access，加上 §2.2 探針。未跑：Java/Node 變體、瀏覽器案例、真實 Worker 節點、SP6 預算案例（budget 錯誤 409/403 僅讀文件，未驗）。

## 5. AA-12/13 實作建議
1. 依賴：services/server 加 replace→固定 SHA 的 sdks/go（CI 簽出 3d126ef，不提交個人路徑，參考 run.sh 的 -modfile 作法）；go 指令維持 1.23.0，測 Dockerfile 1.23.12 可編譯。
2. 序列：Validate → Plan → Register（Connect auto）→ Subprojects().CreateSubproject（外部 ID `whippet-<workspaceUUID>`，持久化冪等鍵，201 新建／200 重播；結果未知先 `Subproject()` 精查）→ 管理端核准當地配給 → `Open`（context 綁服務生命週期）→ `Status` 檢查需求可用 → `Invoke(name, 穩定 messageId, 物件)`；結束 `Close`。
3. 錯誤：403 無權、404 不可見、409 衝突/超限不盲重送；429 沿用原鍵依 Retry-After；Invoke 不自動重送，結果未知用相同 messageId 與原版本重播，不換版。task_budget_exhausted(409)/task_price_unavailable(403) 依 reason 分流，保留 traceId。
4. 冪等：建立用 requestId→Idempotency-Key；送件用 attempt 固定 messageId；Task ID 與來源身分、配給版本入庫。
5. 查詢/取消在 G1 解決前保持受阻（待對帳），禁止旁路；工具核銷（G3）與委派帳密（G4）同樣受阻。
6. fixture 的 TestGapSubprojectSurface 作護欄，上游補能力時會失敗並提示重評。

## 6. 缺口彙整
| ID | 缺口 | 重現 SHA | 阻擋 | 責任 |
| --- | --- | --- | --- | --- |
| G1 | Subproject 無 GetTask/CancelTask，且無需求名→別名映射 | 3d126ef | AA-13 查詢／取消／重啟對帳 | Corgi SDK |
| G2 | Manifest 技能無附件，references 只能內嵌 | 3d126ef | 獨立 references 語意 | 設計取捨，或走管理端套件 |
| G3 | 子案無工具核銷／資源租約路徑 | 3d126ef | AA-13 需 Corgi grant 的工具 | Corgi Gateway |
| G4 | 無可信執行個體映射與秘密通道 | 3d126ef | Corgi 路徑帳密交付、委派證明 | Corgi SDK/Gateway |
未驗：節點端技能載入（2.1）、Plan/Register 真實握手、重啟對帳、預算錯誤碼、Go 1.23 實編。T05：2.1 部分、2.2–2.4 為逐項缺口，未標通過。
