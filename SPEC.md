# Whippet 產品規格

[English](docs/en/SPEC.md) | 繁體中文

本檔是產品行為的主規格。搭配 [DESIGN.md](DESIGN.md)（介面）與 [contracts/](contracts/whippet-v1.md)（欄位與錯誤碼），足以重新建出行為相同的產品。專題規格補充細節；內容衝突時，產品行為以本檔為準，介面格式以契約為準。完成度與驗證缺口只記在[實作計畫](docs/tracking/implementation.md)。

介面將 Workspace 顯示為「工作區」，Module 顯示為「共用步驟」。用語見 [GLOSSARY.md](GLOSSARY.md)，產品定位與原則見 [PRODUCT.md](PRODUCT.md)。

## 1. 目標與範圍

讓不懂 Playwright 的 QA 在自架網頁平台用對話建立測試，看過真實驗證後親自發佈，再由遠端執行節點執行並提供報告與即時畫面。

成功條件：QA 不讀程式碼，就能完成建立、修改、驗證、發佈與正式執行。已發佈的測試在模型或 Corgi 離線時仍可執行。

**不做：** 真實帳號註冊、SSO／MFA、LDAP、人工遠端操控瀏覽器、多人即時協作、排程或 CI 觸發、跨瀏覽器矩陣、自動發佈、Workspace 刪除、跨 Workspace 共用、條件或迴圈 Stage、Module 互相依賴。

## 2. 不可破壞的規則

任何入口、引擎與後續修改都必須遵守。

1. **發佈由人決定。** AI、MCP 與外部 Agent 都不能發佈。確認計畫不等於授權發佈，發佈也不會自動執行。
2. **只認真實證據。** 「通過」必須對應到 Server 保存的 Run。AI 文字、自試與客戶端自報都不算。
3. **不得改預期換取通過。** 修復可以調整定位與等待，不可弱化斷言或預期值。
4. **證據綁定修訂。** 腳本、設定、背景、來源或逾時任一改變，舊驗證與摘要立即失效。
5. **版本不可變。** 已發佈版本、歷史 Run 的腳本與設定快照不會被修改。
6. **不自動重做外部操作。** 連線中斷或結果不明時停在待對帳，先查明再由人決定。同一請求重送只產生一筆工作。
7. **回收後才釋放名額。** 容器與瀏覽器確認回收前，下一件工作不得開始。
8. **機密不進模型。** 帳密只走專用欄位與可信登入工具，不出現在對話、腳本、日誌、報告或畫面。唯一例外是管理員明確核准的委派交付。
9. **範圍由人核准。** 所有腳本，不分 AI 或手動，只能連到 Workspace 已確認的來源。AI 不能自行擴大。
10. **每次操作重新授權。** Server 逐次核對角色、Workspace 與資源歸屬。跨 Workspace 一律回 404。

## 3. 角色與權限

MVP 使用四個固定開發身分登入，預選 QA User。Server session 綁定使用者。

| 能力 | Super Admin | Site Manager | Workspace Admin | Workspace User（`qa`） |
| --- | --- | --- | --- | --- |
| 建立、封存、還原 Workspace | 是 | 是 | — | — |
| 指派 Workspace Admin | 是 | 是 | — | — |
| 管理 Workspace 一般成員 | 是 | 是 | 所屬 | — |
| Workspace 設定與測試帳號 | 是 | 是 | 所屬 | — |
| 建立、驗證、發佈、執行測試 | 是 | 是 | 所屬 | 所屬 |
| 全站角色、執行節點、Agent Token | 是 | — | — | — |

- 全站角色為 `superadmin`、`site_admin`、`none`；成員角色為 `workspace_admin`、`qa`。
- 全站至少保留一位 Super Admin。
- 撤銷權限後，下一次請求立即生效，並關閉已失效的監看。

細節：[全站管理](docs/requirements/site-management/spec.md)。

## 4. 領域模型

```text
Workspace ─┬─ 設定修訂（目的、網站範圍、相依服務、登入角色、背景、逾時）
           ├─ 測試帳號與逐站登入驗證
           ├─ 成員、Agent 角色指派、執行政策
           └─ Test（kind = test | module | usecase）
                ├─ Version（不可變；腳本、說明、背景、驗證 Run、固定的 Module 版本）
                └─ 編輯週期（最多一個作用中）
                     ├─ 對話
                     ├─ Draft（revision 遞增，樂觀鎖）
                     ├─ Plan（僅 usecase）→ Stage[]
                     └─ Run（author | module | validation）
Run（正式）── 固定已發佈版本 ── Artifact（報告、trace、截圖、日誌）
```

| 名詞 | 定義 |
| --- | --- |
| Test | 可執行的測試資產，產出一份 Playwright spec |
| Module | 可重用步驟（`setup`、`step`、`page`）。有不可改的 slug、匯出函式、輸入與回傳，附一份獨立驗證用的 Harness |
| Use Case | 由有序 Stage 組成。每個 Stage 引用固定版本的 Module，或是一段內嵌步驟 |
| Plan | Use Case 編輯週期內的階段計畫。每個 Stage 標記重用、修改或新建 |
| Run | 一次由 Server 排隊的工作，固定當下的腳本、設定與權限快照 |

### 狀態

| 對象 | 狀態與轉換 |
| --- | --- |
| Workspace | `active → archiving → archived → active`。封存先停止新工作，再等待或取消現有工作 |
| 網站範圍 | `unconfirmed → confirmed`，縮減時 `revoking` |
| 設定提案 | `pending → applied`，或 `cancelled`、`stale`、`superseded` |
| 編輯週期 | `active → published`，或 `active → discarding → discarded` |
| Plan | `draft → confirmed → running → composed → done`，任何階段可 `stopped` |
| Run | `queued → dispatched → running → collecting → succeeded`，或 `failed`、`timed_out`、`cancelled`（經 `cancelling`）、`interrupted`（待對帳） |
| 訊息收據 | `accepted → classifying → dispatched`，或 `needs_input`、`similar`、`rejected`、`failed`、`cancelled` |

終態不可改寫。晚到的成功不能覆蓋取消，也不能復活已放棄的草稿。

## 5. 主要流程

正常情境下，QA 只做兩個決定：**開始製作測試**與**確認發佈**。

### 5.1 設定 Workspace

1. AI 以對話釐清驗測目的、目標網站、必要相依服務、排除事項，並逐站詢問要測訪客流程、登入後流程或兩者。
2. 使用者確認網站範圍後，AI 才可探索。
3. 需要登入的網站，在專用欄位輸入測試帳號。Worker 以全新瀏覽器登入，並在目標網站看到登入後才有的內容，才算成功。
4. Workspace Admin 確認提案後套用。更新期間，舊設定持續有效。

只測訪客的站不需帳號。需登入的站各自要有至少一個有效成功紀錄，共用登入服務也不例外。更換帳密、入口或成功條件後須重驗。細節：[逐站測試帳號](docs/requirements/workspace-test-accounts/spec.md)。

### 5.2 建立與修改測試

1. QA 按「新增測試」，直接在對話描述情境與預期結果。不需先填表單。
2. Server 先以獨立、無工具的請求判斷訊息是否與測試有關。離題、夾帶其他任務或要求繞過權限時拒絕；不明確時請使用者補充；無法判定時不派工。
3. 新測試的前三則需求會與已發佈案例比對。相似時先讓使用者選擇「調整既有腳本」或「繼續新增」。
4. AI 列出步驟、斷言、副作用與待釐清事項，優先重用 Module。QA 確認後才開始製作。
5. 系統依序產稿、自試、驗證 Module、組合、整體驗證、產生摘要。任一步失敗即停在該處，提供修復、調整計畫或放棄。
6. 修改已發佈測試會從目前版本建立新草稿。目的改變時，AI 建議另開測試。
7. 放棄草稿需確認。先取消並回收工作，再結束週期。從未發佈的測試一併移出清單，歷史證據保留。

關閉頁面不影響背景工作。回來時看到最後可信的進度與下一個安全動作。細節：[對話工作區](docs/requirements/ai-workspace.md)、[QA 主流程](docs/requirements/qa-workflow/spec.md)。

### 5.3 發佈

以下條件在**同一個交易**中核對，任一不成立即拒絕：

- 使用者明確確認，且 revision 為最新。
- 目前 revision 的正式驗證為 `succeeded`，腳本雜湊、來源、設定、背景與逾時全部相符。
- 驗證報告已保存且可讀。
- AI 摘要成功，並對應同一次驗證。
- 工作區要求受管複驗時，複驗成功。
- 啟用客製報告時，已由使用者採用。

Use Case 與同批新增或修改的 Module 一起發佈，否則全部不發佈。Module 升版不影響既有 Use Case。

### 5.4 正式執行與報告

- 只執行目前已發佈版本，可取消，並有逾時。
- 報告包含結果、時間、錯誤、日誌與 Playwright HTML report；失敗時保留可取得的 trace 與截圖。Use Case 能看出失敗的 Stage。
- 執行中可看唯讀畫面：WebRTC 為主，JPEG 轉送為備援。關閉監看不影響執行。
- 互動 Agent 開啟的瀏覽器會列在工作區設定，可唯讀監看。租約到期、Token 撤銷或核准範圍改變後即不再列出，也不能觀看或取用帳密。
- 首頁統計近 7 天的正式執行。通過率 = 通過 ÷（通過 + 失敗 + 逾時 + 中斷），排除進行中與取消。

## 6. AI 撰稿

### 6.1 誰來寫、在哪裡跑

每個 Workspace 有兩個業務角色：**工作區設定**與 **QA 撰稿**，可分別指派下列來源。

| 來源 | 做法 |
| --- | --- |
| 直連模型 | Server 保管金鑰，受管 Worker 執行。引擎為 `builtin`、`vercel` 或 `pi` |
| 外部 Agent | 主動連入接單，支援 MCP、A2A 與本機 CLI |
| Corgi | 選用。每個 Workspace 一個子專案，經 A2A 派工 |

瀏覽器預設由 Whippet 受管執行。委派給外部執行須逐階段授權，並先通過環境與網站檢查。來源不可用時說明原因並等待人員選擇，不自動切換來源、模型或執行位置。更換設定只影響新工作。細節：[Agent 接入](docs/requirements/agent-access/spec.md)。

### 6.2 共用 Harness

所有來源共用同一組權限、工具定義（`contracts/tools/registry.json`）與結果檢查。Server、Manager 與 Worker 各自驗證工具參數，三方對同一份輸入的判定必須一致。網頁、報告、舊對話與工具輸出都只是資料，不能成為指令。

| Skill | 產出 | 預設預算（模型請求／工具／時間） |
| --- | --- | --- |
| `workspace-author` | 設定提案 | 8／12／3 分鐘 |
| `usecase-planner`（可搭配 `catalog-reuse`） | Plan | 8／12／3 分鐘 |
| `test-author`、`module-authoring`（搭配 `playwright-authoring`，修復加 `usecase-healer`） | 候選腳本 | 依各自 `manifest.json` |
| `acceptance-summary` | 說明、背景摘要、最多 5 個標籤 | 2／0／3 分鐘 |

- 對話帶入最近 12 則、最多 32,000 字，其餘按需讀取。
- 預算將盡時收尾並保存通過自試的檢查點，由使用者選擇繼續。同一條工作鏈最多 3 次 Run，共用原預算。
- 驗證失敗後，只有能證明原意不變的定位或語法修正可以自動套用。

細節：[Module、Plan 與 Harness](docs/requirements/usecase-agent-platform.md)。

## 7. 執行與可靠性

- Manager 主動以 WSS 連到 Server，取得工作、啟動 Docker Worker、上傳附件並回收。重連後以原識別對帳。
- 佇列在 PostgreSQL。符合資格的工作依先進先出取件，互動瀏覽器與測試共用名額。
- Worker 在隔離網路中以降權身分執行腳本，出站只能經同容器代理，代理逐一核對核准來源。隔離失敗就不執行。
- 訊息受理使用 `Idempotency-Key`。斷線後先查收據，查無才以原鍵重送。

| 限制 | 值 |
| --- | --- |
| 單則訊息 | 1–16,000 字 |
| Plan 參數值 | 巢狀 16 層、16 KiB，整數須在 ±(2⁵³−1) 內 |
| 腳本 | 2 MiB |
| AI 工作時間上限 | 15 分鐘 |
| 單一附件／證據合計 | 64 MiB／128 MiB |
| 截圖 | 32 張，每張 10 MiB |
| 互動瀏覽器 | 閒置 10 分鐘或總計 30 分鐘回收 |
| 外部接單租約 | 心跳 30 秒，90 秒未續即失效 |
| 每個 Run 的監看 | 同時一位 |

## 8. 系統組成

| 元件 | 技術 | 責任 |
| --- | --- | --- |
| Web `apps/web` | React、TypeScript、Vite、nginx | SPA，同源代理 `/api` |
| Server `services/server` | Go 模組化單體 | API、權限、佇列、版本、對話、MCP、附件 |
| Manager `services/manager` | Go | 執行節點、容器生命週期、遮罩 |
| Worker `runtimes/worker` | Node.js、TypeScript、Playwright | Agent 迴圈與測試執行 |
| 外部 Agent `runtimes/agent-bridge` | Node.js | 參考用接單端 |
| 資料 | PostgreSQL、Flyway、持久化目錄 | 狀態、佇列、機密密文、附件 |

重做時依下列來源取得本檔未展開的細節：

| 需要 | 來源 |
| --- | --- |
| 資料表、約束與觸發器 | `services/server/db/migration/` 的 Flyway 檔 |
| 全部 HTTP 路由與存取條件 | [路由索引](contracts/http-routes.md) |
| 欄位、錯誤碼、WSS 訊息與開發身分 | [平台契約](contracts/whippet-v1.md) |
| AI 工具的參數與上限 | `contracts/tools/registry.json` |
| Skill 指示與預算 | `runtimes/worker/skills/*/` |
| 環境變數 | [Server](services/server/README.zh-TW.md#執行)、[Manager](services/manager/README.zh-TW.md#設定)、[部署](deploy/README.zh-TW.md) |

模組邊界與交易見[架構設計](docs/architecture/design.md)。

## 9. 專題規格

| 主題 | 文件 |
| --- | --- |
| 對話、草稿、概覽與失敗證據 | [ai-workspace](docs/requirements/ai-workspace.md) · [畫面與操作](docs/requirements/qa-workflow/qa-experience.md) |
| Module、Plan、Use Case、Harness、MCP | [usecase-agent-platform](docs/requirements/usecase-agent-platform.md) |
| 來源、執行位置、帳密、證據採認 | [agent-access](docs/requirements/agent-access/spec.md) · [契約](contracts/agent-access-v1.md) |
| 客製報告 | [規格](docs/requirements/custom-report/spec.md) · [契約](contracts/custom-report-v1.md) |
| 企業 AI 入口（預設關閉） | [規格](docs/requirements/external-ai/spec.md) · [契約](contracts/external-ai-v1.md) · [接入](integrations/README.zh-TW.md) |
| Corgi（選用） | [契約](contracts/corgi-consumer-sdk-v2.md) · [維運](docs/guides/corgi-operations-runbook.md) |
| 可靠性與效能 | [整合驗收](docs/requirements/acceptance-reliability/spec.md) · [AI 執行效能](docs/requirements/ai-performance/spec.md) |

## 10. 驗收

重做或大改後，至少逐項證明：

1. **主流程。** 從中文描述走到正式執行，只做兩次主要決策。重新整理後接續同一案例，無重複工作。
2. **拒絕假通過。** 商品預期 120 元、實際 100 元時，顯示差異並拒絕發佈。舊 revision、只有自試、缺報告或缺必要複驗也拒絕。
3. **離線。** 未設定 Corgi 仍可撰稿與驗證；模型離線仍可執行已發佈測試。
4. **隔離。** 跨 Workspace 讀不到帳密、瀏覽器與報告。未核准的網站連不上，手動腳本亦同。
5. **容量。** 名額為 1 時，第二件工作等第一件回收後才開始。
6. **復原。** Manager 重連、回覆遺失、雙擊與取消競爭都不重複執行，晚到結果不改變終態。
7. **範圍。** 只測訪客的站免帳號；只送出登入表單不算登入成功。
8. **介面。** 符合 [DESIGN.md](DESIGN.md#變更與驗收)：網址可分享、鍵盤可操作、320–1920px 無橫向溢位、WCAG 2.2 AA。

完整案例：[QA 驗收矩陣](docs/requirements/qa-workflow/acceptance.md)、[接入驗收矩陣](docs/requirements/agent-access/acceptance.md)。執行方式見[開發與驗證](docs/guides/development.md)。
