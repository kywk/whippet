# Corgi 子專案、Agent 與平台登入改版

> 2026-12-17 更新。以下為先前草案，子案建立與 SDK 已於 Corgi SP6 實作。請依[三種 Agent 接入方式與 SP6 盤點](../agent-access.md)重新核對範圍。

2026-12-16 設計訪談。查核 Whippet `9f455f7` 與本地草案、Corgi `dcb3ba5`。以下把已指定的方向、現行能力和待決提案分開。[術語](../../../GLOSSARY.md) · [新庫決策](../../adr/0002-whippet-fresh-baseline.md) · [進度](../../tracking/implementation.md)

## 已指定的方向

- Whippet 先連線至 Corgi 既有母專案。每個新 Whippet 工作區從該母專案衍生不同的子專案。Whippet 提供技能並在握手流程申請註冊。
- 本輪直接建立一份最終 Flyway 初始結構。取消舊設定轉換、舊庫升級、雙軌與舊版排空演練。舊 CS-03、06、07、08 與 R6 不能照原稿開工。
- 平台使用 LDAP 帳密及指定群組准入，環境設定 Superadmin，登入後分派 RBAC。受測網站憑證、Manager、MCP 與 Corgi 服務身分各有不同用途。

## SDK 與伺服器核對

下列 Corgi 路徑相對於 `~/workspace/corgi`。原 CS 草案以 `06fd495` 為準，需重新核對接單、取消、成果與租約協定。

| 項目 | 查核結果 | 對 Whippet 的影響 |
| --- | --- | --- |
| 握手 | `sdks/go/README.md`、`registration.go`。Validate 離線檢查，Plan 只比對，Register 重新握手並補送缺件。Connect 在背景握手與心跳 | 保存正式 Workspace ID、Project ID、Access Client。連線物件已建立、HTTP 成功、配給已啟用、可送件、可立即執行分別呈現 |
| 註冊 | `contracts/http-v1.md:59–103`。Manifest 1.0 列具名需求與資源摘要，auto 送缺件或未配給需求。申請受理仍可待審，內容改變須重新審查 | 每個 Project 比對實際核准版本。拒絕不重送洗單，待審不擋其他已可用需求。審核、試跑與啟用留在 Corgi |
| 子專案 | `docs/requirements/project-availability/spec.md` B5 描述一層複製、獨立維護。現行 HTTP 契約第 79 行明載無建立路由。`internal/gateway/key_grants.go:39` 拒絕建立權，`sdks/go/registration.go:253–257` 拒絕非空母 ID 或建立權 | 跨專案前置工作。須同步處理 Gateway、Key 及 Access Client 授權、握手與 SDK，不能用名字相近的一般 Project 代替 |
| 派工 | `sdks/go/native.go` 使用具名需求、配給 ID、版號、訊息 ID。連線內記住未完成任務，換連線不保留續行資訊。GetTask、CancelTask 仍使用 A2A 路徑 | 建議改為原生送件。實測需求名不同於發布別名時的查詢、取消、重啟對帳。工具核銷與瀏覽器租約在 HTTP 契約存在，Go SDK 未找到對應操作，列為上游缺口 |
| 身分 | `docs/guides/consumer-integration.md`。Workspace API Key 與 Access Client 按專案共同限制權限，另發的 Key 不保證可接管原任務 | 取代逐工作區手填 Project Key。確認節點收到的主體如何可信對應，Service 身分不可充當 LDAP 操作者。測同一 Key 下不同人、Token、工作區的隔離 |

## Agent 提案

建議 **2 個業務 Agent、5 種主要任務、3 個輔助 Skill**。依設定權與測試權分開，保留各任務既有工具限制。若未來驗收需要獨立裁決，再拆第三個角色。現有摘要只整理證據，發佈仍由人決定。

| Agent 需求（暫名） | 任務與主 Skill | 輔助 Skill | 操作邊界 |
| --- | --- | --- | --- |
| 工作區設定 `workspace-setup` | 設定訪談 `workspace-author` | 無 | 產生網站、範圍、角色與登入方式提案，經管理員確認。不得授權、讀取密碼或自行啟用配給 |
| QA `qa-author` | 規劃 `usecase-planner` | `catalog-reuse` | 查詢可重用模組、提出計畫 |
| QA | 測試撰寫 `test-author` | 必帶 `playwright-authoring`，修復可用 `usecase-healer` | 探索、寫草稿、請求驗證，保留原斷言意圖 |
| QA | 模組撰寫 `module-authoring` | 修復可用 `usecase-healer` | 只寫模組候選稿並驗證 |
| QA | 驗收摘要 `acceptance-summary` | 無 | 零工具，只讀已提供證據，不能改結果或發佈 |

來源為 `runtimes/worker/skills/`、`internal/author/skills.go:217–224` 與 `gateway_author_snapshot.go:24–32`（Go 路徑相對於 services/server）。8 份主文各 1,354–5,653 bytes。另有 MCP 接單說明 `skills/whippet-worker`，不混入任務技能。註冊限定審查過的文字，檢查範例、references、版本與雜湊，禁止傳整包程式、機密或工作區內容。

業務 Agent 數量不等於 Corgi 實體 Agent、配給或節點數。受管撰稿、MCP 外部接單與瀏覽器驗證有不同能力契約，需另驗各自路由。builtin、Vercel、Pi 為執行引擎。全站 Admin 的連線、建專案與 RBAC 建議交由確定性操作完成，工作區設定對話在專屬子專案內開始。

## 重構工作與驗收草案

下表為靜態檢查結果與待測風險。未跑過的情境列為驗收條件。

| 順序 | 程式與缺口 | 最小驗收 |
| --- | --- | --- |
| 1 上游 | 對齊 B5 建立、查詢、授權、母子關係、資源與配給複製規則。補齊 SDK 操作及可鎖定版本，乾淨建置不依賴相鄰原始碼 | 同一請求回應遺失後重送只建一個。兩個工作區不可共用子 ID。拒絕越權、孫專案、超額與錯母專案 |
| 2 空庫 | 重寫 `services/server/db/migration/V1__schema.sql`。現有 `db/schema.go` 啟動只驗版本與失敗紀錄，需核對 checksum。移除 `workspace_store.go:243` 與 `access/store.go:119` 固定加入開發帳號，外鍵依賴本機種子 | 無 seed 跑 migrate、validate、再次啟動，拒絕同版異內容舊庫。首登、建工作區、指派 QA 均成功，整合測試不得預載開發使用者掩蓋問題 |
| 3 身分 | `httpapi/access_http.go:125–137,294–336` 有管理金鑰虛擬身分與指定 userId 登入。移除兩條人員入口及開發選單，拆開 MCP 啟用與部署腳本依賴。以目錄穩定識別綁帳號 | 驗證空密碼、錯密碼、非群組、目錄中斷、改名與帳號重用。登入與稽核不留密碼。群組退出後檢查 Session、LiveView、待派工與工具權限 |
| 4 授權 | 沿用 `access/identity.go` 全站及成員矩陣，統一 `access/service.go`、DB、派工與 UI 的有效權限。避免僅在登入回應覆寫 Superadmin | 新人無預設成員資格。驗證越權、自行提權、管理員異動、撤權後重連，以及跨工作區的 API、報告與附件拒絕 |
| 5 連線 | 全站設定主專案與憑證，核對 Access Client、權限和心跳。從產品技能產生 Manifest，映射本地 ID 與命名空間，固定執行快照 | 測空專案、缺件、部分核准、異版、拒絕、輪替、停用及心跳過期。變更一個技能不可使其他已核准任務越權 |
| 6 建立 | `workspace/workspace_store.go:221` 目前僅本地交易。保存穩定建立請求與工作區 ID，交易外建子專案並驗證歸屬，回寫唯一綁定 | 雙擊、斷線、遠端成功本地失敗、重啟皆沿用原請求。子專案未就緒不得借用母專案或別人的配給。改名不重建 |
| 7 派工 | `corgi/gateway_routing.go:253–295` 按三種用途選目標，受管缺設定可轉外部，未按主技能選角色。`gateway_dispatch.go` 沿用舊 task 欄位。改為明確授權的角色與通道，固定版本、操作者、訊息與回條 | 同訊息不重跑，跨人或跨 Token 不可查、取消或核銷。斷線、換版、逾時、取消、遲到結果、重複完成與回收前容量都須驗證 |
| 8 UI | `App.tsx` 換 LDAP 登入與待授權畫面。`UserAccess.tsx` 呈現角色來源。全站頁補握手、缺件、待審與重試；工作區顯示子專案和各角色可用性。修正 `WorkspaceAgentRuntime.tsx` 過時引擎提示 | 管理員能區分連線失敗、待審、額滿與忙碌。QA 只看可操作項目。鍵盤、窄畫面、刷新及權限撤回均走查 |
| 9 清理與整合 | 同步更新契約、操作手冊、部署樣板、測試資料與既有 CS 卡。移除舊 client、遷移工具與相容分支，保留仍使用的節點協定 | 從內建、Vercel、Pi、MCP 互動及接單各驗放行與拒絕。跑成功、斷言失敗、修復、人工發佈、正式 Run、重測、客製報告。承接 W3 未完成真實驗收，隔離證據另列 |

## 訪談順序

先決定上游交付責任、工作區建立失敗時的使用體驗、Agent 分工、LDAP 群組與 Superadmin 權限來源。再依答案確認子專案審核與生命週期、憑證分工、任務路由、群組移除時效及管理員復原方式。確認後才改寫實作契約與啟動開發。
