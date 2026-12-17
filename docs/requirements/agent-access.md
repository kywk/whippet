# 工作區 Agent 接入與 Corgi SP6 訪談紀錄

[定案規格](agent-access/spec.md) · [架構與流程](../architecture/agent-access.md) · [第一批開工](agent-access/pm-prompt.md)

2026-12-17 設計訪談，基準為 Whippet `9f455f7` 與 Corgi `3d126ef`。[決策](../adr/0003-optional-corgi.md) · [術語](../../GLOSSARY.md) · [進度](../tracking/implementation.md)

本輪目標為 Whippet 可獨立調用 Agent，並更新 Corgi 串接。保留[先前盤點](corgi-consumer-sdk/refactor.md)的技能分工與缺陷紀錄。資料結構直接寫入單一 Flyway V1，LDAP 與其他產品調整另行排程。本頁保留訪談決策與查核依據，開工請依定案規格及目標契約。

## 已確認的設計

| 決策 | 產品行為 |
| --- | --- |
| Q1 來源並存 | 同一部署可同時啟用直連模型、外部接單與 Corgi。沒有 Corgi 也能完成工作區設定、撰稿、驗證與發佈。 |
| Q2 兩層管理 | 全站管理員管理共用 Agent、端點、憑證及使用授權，可限制工作區自行新增來源。工作區管理員可指派已授權的共用 Agent，獲准後也可新增工作區專屬 Agent。 |
| Q3 按角色指派 | 每個工作區分別指派工作區設定與 QA 兩個角色，可混用不同來源。八個 Skill 沿用既有任務分工，第一版不提供逐 Skill 改派。 |
| Q4 直連協定 | 支援 OpenAI 相容的 `/v1/responses` 和 `/v1/chat/completions`。設定時明選協定，分別測試模型連線與工具呼叫。 |
| Q5 接單與互動 | 外部 Agent Bridge 常駐並主動連入 Whippet，自動承接指派工作。保留使用者主動操作的 MCP 互動模式。 |
| Q6 外部介面 | 正式支援 A2A，也允許 MCP 接單及本機 CLI 轉接。由外部 Bridge 處理協定差異。 |
| Q7 執行責任 | 支援 Whippet 受管執行與 Agent 委派執行。委派前須取得管理員授權，由 Whippet 確認 Agent 具備 Playwright Skill、實際執行能力，以及該工作區所需的目錄與站台存取能力。見 [ADR-0005](../adr/0005-delegated-playwright.md)。 |
| Q8 預設指派 | 全站可為兩個角色設定預設 Agent。建工作區時複製當時的指派，以後變更不追溯。無預設仍可建立。 |
| Q9 來源管理 | 全站可分別限制各來源。預設允許工作區在核准端點範圍內新增直連模型及配對外部 Agent。Corgi 僅使用全站連線。專屬設定與金鑰限該工作區。 |
| Q10 配對 | 管理員指定名稱、工作區與角色，產生一次性配對碼及安裝指令。Bridge 配對後持專屬憑證自動重連，支援輪替與撤銷。後臺顯示在線狀態、能力、容量與任務。 |
| Q11 不自動改派 | 尚未領取的外部任務可限時等待。執行中斷先對帳及確認租約，使用者可手動取消或重新指派。Corgi 未配置、拒絕及額度不足須顯示原因。 |
| Q12 Corgi 範圍 | 第一版一組 Gateway、一個母案。資料結構保留擴充空間，先不提供多組管理。 |
| Q13 子案時機 | 任一角色首次選用 Corgi 時建立該工作區專屬子案。等待配給不影響其他來源。移除所有 Corgi 指派仍保留子案，再選時沿用。 |
| Q14 任務資料 | 依任務提供需求、技能、相關腳本、模組、報告及遮蔽敏感內容的網頁資料。管理員在後臺評估委派執行環境是否安全，明確允許時可向該 Agent 交付必要測試帳密及登入資訊。一般接單不取得帳密，禁止交付平台或模型金鑰、其他工作區資料及直接發佈權。 |
| Q15 目錄 | 逐工作區、逐執行個體設定既有或隔離目錄，分開核准讀寫。 |
| Q16 能力檢查 | 連線回報能力，配對及環境異動實啟瀏覽器，指派時驗目錄與網站，執行前重驗站台及授權。 |
| Q17 帳密交付 | 預設 Whippet 代登入，可按工作區、Agent、帳號選用 Agent 端登入工具或經明確授權直接取得。 |
| Q18 委派階段 | 探索、登入驗證、腳本試跑、Module 試跑、Use Case 整合、修復、正式驗證、已發佈 Run 皆可分別授權。 |
| Q19 證據 | 指定 Agent 可交正式驗證證據，核對通過可免重跑，工作區可強制受管複驗。保留人工發佈。 |
| Q20 能力與來源 | 接入方式與執行資格獨立。外部與 Corgi 個體都能依實證取得資格，純模型端點不可自行執行。 |

## Playwright 執行位置與授權

接入方式、業務角色與執行位置分開。內網模型可以負責撰稿，瀏覽器由受管 Worker 操作。外部 Agent 也可只負責撰稿。即使 QA Agent 通過執行檢查，驗收摘要仍然沒有工具權限。

| 情境 | 必要行為 |
| --- | --- |
| Agent 宣告有 Skill，但無法啟動瀏覽器 | 顯示缺少實際執行能力，禁止委派及交付帳密 |
| 同一 Agent 可到達工作區 A 的站台，無法到達 B 的站台或存取 B 的目錄 | A 的檢查不得用來放行 B。逐項列出缺少的條件 |
| 管理員只允許訪客測試 | 可在通過檢查的範圍內直接探索。不得取得測試密碼 |
| 已核准登入測試 | Agent 能取得該次任務所需的登入資料，在當地完成多步操作，不需每個動作往返 Whippet |
| Agent 中斷或已失去授權 | 停止新派工與新的憑證交付，核對已執行的操作，避免重複執行。已交付外部的密碼無法靠撤銷連線收回 |

管理員負責判斷外部環境能否安全處理帳密。Whippet 核對實際執行身分與授權範圍，不能保證外部環境如何保存已交付的資料。Corgi 要求的工具授權繼續生效。詳細機制見[接入契約](../../contracts/agent-access-v1.md)。

## 三種接入方式

| 接入方式 | 誰執行模型迴圈 | 連線與權限 | 最小驗收 |
| --- | --- | --- | --- |
| 直連 OpenAI 相容端點 | Whippet 受管 Worker | 建議沿用 Manager 通道，由 Server 代送核准的模型請求並保管金鑰。各端點明列支援的 Responses 或 Chat Completions 格式 | 無 Corgi 設定，以內網端點完成設定訪談、撰稿與驗證。工具參數不符、模型逾時或無權使用端點均停止 |
| 外部 Agent 主動接單 | 個人 Agent 或其宿主 | 外部端主動連 Whippet，管理者授予工作區及可接角色。Whippet 只向符合指派的連線提供工作，不需對個人電腦發起連線 | 封鎖 Whippet 對外部 Agent 的新出站連線，驗領件、工具、心跳、取消、斷線、遲到提交、撤權與相同提交去重 |
| Corgi | 依子案當地配給執行 | Whippet 使用官方 SDK 及母案授權，在指定子案送件。Corgi 管理員負責當地配給 | 同一母案下兩個工作區指派不同 Agent，驗部分可用、改版、失權、額度用盡與跨案拒絕 |

### 外部接單與協定轉接

[MCP 傳輸](https://modelcontextprotocol.io/specification/2025-11-25/basic/transports)提供雙方交換訊息的方式。Whippet 現有的接單工具是應用層約定。接上 MCP 不會自動讓任意客戶端開始背景工作，也不代表它有 [A2A](https://a2a-protocol.org/latest/specification/) 服務端點。

由外部常駐轉接器主動向 Whippet 登記、續約和領取指定工作。外部端有 A2A 服務時，轉接器在外部網路內作為 A2A Client 呼叫該服務，對照 task、context、取消及結果，再透過原有接單介面回報。只支援 MCP 的宿主可由本機工具領單，無人值守另需能啟動該宿主的執行器。兩種情境分開驗收，不把 MCP 領單標成 A2A 已互通。可參考 Corgi `contracts/worker-mcp-v1.md` 的本機轉接器。OpenClaw、Claude Code 實機能力須按所選版本驗證。

## Corgi 新版接法

以下路徑相對於 `~/workspace/corgi`。依 `docs/guides/subproject-consumer.md`、`contracts/http-v1.md`、`sdks/go/README.md` 與 `docs/requirements/subproject/spec.md`。舊 B5 的一次複製設計已變更。

1. 建置鎖定與 Gateway 相同的 SDK 提交與產物摘要。Go 模組為 `github.com/whippet/corgi/sdks/go`，不提交本機絕對路徑。Go 1.25 以上才會編入子案測試。
2. 母專案先以 Manifest 1.0 執行 Validate、Plan，透過 Register 或 Connect 的 auto 流程申請 Agent 需求與 Skill。確認正式母案 ID、來源 Workspace、Access Client、授權與逐項狀態。申請需 requestAgent、registerSkill 及命名空間權限。建立需 discover 和管理員對來源 Access Client 開放母案 createSubproject，預設關閉。
3. 已有母案連線用 `p.Subprojects()`。在工作區第一次選擇 Corgi 時，以 `whippet-<workspace UUID>` 為 externalProjectId，保存原始名稱、冪等鍵及正式母子案 ID。呼叫 CreateSubproject，結果未知先以 Subproject 精查。404 可能代表失權，禁止換 ID 重建。預設每母案 100 個未封存子案，來源 Client 每分鐘最多新增 10 案。
4. 建立後為 PENDING_CONFIGURATION。子案持續繼承建立者母案的已核准需求及必要 Skill。憑證、實際配給和發布 ID 不複製。當地管理員預覽、核准並啟用符合要求的 Agent 發布。子案限 require-online，不能假定 Group 或離線排隊可用。
5. 列表可用 SubprojectStatuses 批查 1–100 案。執行時 `Open(ctx, externalID)` 僅做 discover，子案不能送 Manifest。逐需求查 Status，部分可用只開放符合的角色，配給變更可 Refresh，釋放時 Close。母案暫停影響所有子案，移轉接受後須當地重配，封存不釋放外部 ID。
6. `child.Invoke` 按需求名和當地配給送件。保存業務請求、穩定 messageId、版本、操作者、taskId 和 contextId。建立可安全重送原請求，子案 Invoke 不自動重試。回應未知先對帳，不可換版、改送母案或轉給其他供應商。原生 409 task_budget_exhausted 與 403 task_price_unavailable 分開呈現，不重試或停用整條連線。

### 上線前須實證的三個介面

- **Skill 來源**。本地組合 workspace-setup 與 qa-author，引用 8 份 SKILL.md 可通過離線 Validate。這只涵蓋清單與主文。依 `internal/gateway/subproject_bindings.go:132–178`、`registration_closure.go:157–168`，須證明子案能引用當地同摘要的 whippet.* 資源，包含命名空間授權、缺件拒絕、改版、節點實際載入以及 references 的一致性。不得用直接寫庫代替核准流程。
- **任務查詢與取消**。Subproject 只有 Open 後的 Status、Refresh、Invoke、Close。AgentClient 的 GetTask、CancelTask 走發布別名。用需求名與別名不同的案例驗證原生送件後如何查回、取消、重啟與讀歷史。若無法取得可信映射，提出上游 SDK 契約需求。
- **工具與瀏覽器**。`internal/gateway/child_runtime_test.go:14–18` 明確拒絕子案 /resources/leases、/tool-grants/{id}/consume 與 /agents 目錄。舊 Whippet 的 gateway_callbacks.go 及 gateway_browser.go 流程不能照搬。受管瀏覽器租約由 Whippet 管理，委派執行另驗實際 Agent 環境。若 Corgi 任務要求其工具授權，必須有合法核銷路徑才放行，不能降級為只做本地核對。同步核對節點 output_required、output 與既有 result_ref 差異。

## Whippet 實作拆分建議

以下 Go 路徑相對於 services/server/internal。已依訪談決策拆成[任務卡](agent-access/tickets/README.md)。

| 項目 | 對應現況 | 修改及驗收 |
| --- | --- | --- |
| 工作區指派 | corgi/gateway_routing.go 依受管、外部、驗證選目標，缺受管設定可能改派外部 | 全站管理可用來源與授權，工作區按設定與 QA 角色指派。入列固定角色、來源版本、技能、操作者及任務歸屬。更換設定只影響新件，撤權立即重驗 |
| 本地派工 | run/assignment_store.go 的 QueuedLocalRun 排除一般驗證與撰稿，browser/service.go 與 leases.go 依賴 Gateway | 明確區分本地受管、外部領件、Corgi 工作，防止同一 Run 被兩方領取。受管任務共用 Manager 容量，委派任務核對 Agent 容量，兩者都在回收後才釋放 |
| 直連模型 | runtimes/worker/src/author/main.ts 硬性要求 Gateway。gateway-transport.ts 有 Responses 與 Chat 轉換 | 抽離傳輸與工具授權，保留三引擎共同 Harness。驗工具呼叫、結構化輸出、用量、敏感資訊遮蔽、逾時與禁止跨端點重送 |
| 外部接單 | mcp/task.go 已有 task_claim、task_heartbeat、task_tool_call、task_submit。author/external_claim_store.go 強制依賴 Gateway 紀錄。runtimes/agent-bridge 只支援單筆普通 test-author | 使用本地任務與租約取代隱含依賴。補外部 Agent 名稱、身分、可接角色、在線狀態與容量。分開驗互動及接單，防止未授權 Agent 搶單 |
| Corgi 連線 | 舊版逐工作區手填 Project、Key、目標 | 依上節母案握手、建立、查詢、配給、對帳順序走通一個真實設定任務及一次 QA 驗證。獨立部署不需啟動 Corgi 或配置 Key |
| 管理介面與驗收 | 現有 runtime profile、Agent Token 與 Gateway 管理分散 | 全站顯示來源及連線診斷，工作區顯示有效指派、未配給、離線或額度狀態。內建、Vercel、Pi、MCP 互動與接單各測放行與拒絕，跨來源共用網站範圍、機密、預算、來源、人工發佈與稽核 |

## 委派執行的程式缺口

- [現行 MCP 契約](../../contracts/whippet-v1.md)與 [參考 Bridge](../../runtimes/agent-bridge/README.md) 僅支援既有工具與候選稿提交。補上指定環境的 Playwright 啟動、核准目錄存取及站台連通檢查。現行工具沒有通用目錄存取能力。
- 既有登入由受信 Worker 代操作。委派模式另需管理員設定、授權查核及帳密交付流程。測試涵蓋跨工作區、錯站台、未授權帳號、失效租約、撤權與報告洩漏。
- 現行外部提交不接受自報的驗證結果。委派正式驗證需新增可核對任務、腳本版本及執行環境的證據契約，保留舊候選稿介面的拒絕測試。
