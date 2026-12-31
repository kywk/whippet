# 外部 AI 互動架構

[English](../en/architecture/external-ai.md) | 繁體中文

[需求](../requirements/external-ai/spec.md) · [介面](../../contracts/external-ai-v1.md) · [驗收](../requirements/external-ai/acceptance.md) · [任務](../requirements/external-ai/tickets/README.md)

以下為目標設計。沿用 [Agent Harness](../requirements/usecase-agent-platform.md#agent-harness) 與 [ADR 0003](../adr/0003-optional-corgi.md)、[0005](../adr/0005-delegated-playwright.md)、[0006](../adr/0006-delegated-validation.md)。入口、推論來源、執行資格分別決定。

## 整合邊界

```mermaid
flowchart TB
  M["M365 Declarative Agent + Entra"] --> G["核准的 HTTPS 入口"]
  E["其他企業 MCP 用戶端 + 企業 IdP"] --> G
  G --> X["Go Server /mcp/interactive/v1"]
  X --> A["驗證使用者、入口及工作區政策"]
  A --> T["高階工具與欄位投影"]
  R["未來 OpenAPI adapter"] -.-> A
  T --> H["共用 Harness 與領域服務"]
  W["Web 人工確認"] --> H
  L["既有 /mcp 與 Agent Token"] --> H
  H --> D[("PostgreSQL 與證據儲存")]
  H --> Q["Run 排程"]
  Q --> B["Manager / Worker 正式驗證"]
  Q --> F["經確認的背景撰稿或摘要"]
  F --> P["工作區指派來源"]
```

- 有使用者委派和 MCP 的企業 AI 可直接接入。只有 REST Actions 的服務將來可加薄轉接，共用同一身分驗證、工具描述、收據與投影。沒有可信使用者身分就拒絕。只有文字推論端點的服務走[既有來源](agent-gateway.md)。無人值守工作走原 Bridge、Corgi 或受管排程。
- 初版在 Server 內以 internal/interactive 負責傳輸及工具組裝，internal/identity 負責身分，server/assembly 注入既有 workspace、testcase、plan、author、run。共用工具 schema 沿用 contracts/tools 註冊與版本固定，按入口明列可見性，防止新工具意外流入舊 agent。不要把使用者換成管理員或合成 Agent Token。
- 平台設定維護者透過部署設定登錄 issuer、audience、租戶、允許的 client 與工具上限。管理員透過受管匯入命令套用身分和工作區政策，先 dry-run、檢查現存 ID 與預期版本，異動寫稽核。拒絕未知欄位與重複映射。初版無新增管理 UI。

## 持久化與撤銷

| 新增資料 | 約束與生命週期 |
| --- | --- |
| external_identity | 唯一 issuer、tenant、subject，關聯現有 userId、enabled、revision。Entra 使用 tid、oid，其他 issuer 使用固定租戶與穩定 sub。禁止依 Email 自動合併 |
| interactive_policy | workspaceId、profileId 唯一，enabled、tools、允許欄位、預算、revision。缺設定拒絕，停用保留歷史 |
| interactive_receipt | actor、profile、workspace、tool、requestId 唯一，保存輸入摘要、資源引用、狀態、時間。與寫入及派工意圖同交易，保留至資源清除，清除後保留防重送墓碑 |
| interactive_execution | 每個 Plan 一筆，記錄入口、使用者、政策及計畫版本、目前階段、期限、輸入快照雜湊與收件狀態 |
| interactive_approval | 綁定操作者、工作區、入口、操作、目標與快照，記錄到期與消耗時間 |
| interactive_execution_receipt | 按操作者、工作區、入口、工具及 requestId 防重送，只存輸入雜湊和結果引用 |
| interactive_event | 操作者、入口、工具版本、資源及版本、政策版次、關聯 ID、耗時、結果與拒絕碼。沿用稽核保存期限，無原文、憑證或完整工具參數 |

採專案 Flyway 規則新增結構與唯一索引，預設無授權。驗證 access token 的簽章、時間、issuer、audience、租戶、授權用戶端及 delegated scope，僅從預設可信金鑰來源取鑰。未知金鑰更新失敗即拒絕。以可信 claims 決定 profile，不能由模型指定。工具清單依入口篩選，每次呼叫包含讀回收據都重驗目前成員資格、資源歸屬及政策。寫入交易鎖定有效關聯，沿用既有領域鎖序。撤權後禁止新送件與讀取，排隊工作派送前複驗，執行中依現有取消與回收機制處理，結果未知不重派。已由 Web 獨立核准的 Run 維持其授權邊界。

## 從需求到發佈

```mermaid
sequenceDiagram
  actor U as QA
  participant C as 企業 AI
  participant S as Whippet
  participant W as Manager 與 Worker
  U->>C: 描述目的及斷言
  C->>S: 搜尋案例、固定版本模組
  C->>S: draft_create 與 plan_propose
  S-->>C: 草稿版本與 Web 審查連結
  U->>S: 核對差異、副作用及來源，確認 Plan
  alt 全部複用
    S->>S: 固定版本並組合
  else 有缺口
    S->>S: 等候外部候選或使用已確認的背景來源
    S->>W: 驗證 Module Harness，成功後組合
  end
  S->>W: 正式 E2E
  W-->>S: 結果與報告
  C->>S: 查狀態與去敏報告
  alt 成功且摘要就緒
    U->>S: 核對整批版本並人工發佈
  else 失敗或缺件
    S-->>U: 停在原階段，修復後重新驗證
  end
```

XA 第二批沿用既有背景來源處理新建、修改與 acceptance-summary。Web 確認前顯示所需來源及可能費用，缺來源就指明缺件，允許先存計畫。全複用仍需正式驗證及發佈摘要。外部對話只保存必要結構與來源，不依賴模型記憶。相似案例命中先回選擇連結，Web 處理沿用或繼續，外部路徑不得連帶啟動 planner。

第三批由本人在 Web 明選外部撰稿與摘要模式，預設關閉。確認時固定操作者、入口、Plan 版本、目標 Stage、工具版本、期限及輸入快照。待稿 → 已收件 → 驗證中 → 完成或停止。一次只接受當前 Stage，過期、取消或改版關閉收件。等待不占用 Worker。外部稿走 AI 來源檢查及既有獨立驗證，失敗保留原斷言。摘要綁成功證據與整包候選雜湊，經共用摘要驗收建立可追蹤的 summary Run，不能偽造完成狀態。切回背景來源須由 Web 明確重選並作廢舊收件資格。

V3 將等待狀態、單次核准與收據分開保存。Web 本人核准綁定當前候選稿或已發佈版本，MCP 只可消耗核准。核准消耗、Run 入列與收據在同一交易完成，逾時重送先查權限再讀原引用。期限與欄位見[第三批契約](../../contracts/external-ai-v1.md#第三批收件與核准13)。

## 部署與回復

M365 使用[宣告式 Agent 的 MCP 外掛](https://learn.microsoft.com/en-us/microsoft-365/copilot/extensibility/build-mcp-plugins)及[委派驗證設定](https://learn.microsoft.com/en-us/plugins/plugin-authentication)。套件只提供工具白名單、指令、範例與登入參照。實際端點、識別碼及機密由部署端注入。只放行核准的 TLS 路徑，禁止代理記錄本文，內網 Worker 與受測站不公開。無核准網路路徑時僅執行隔離合成測試。依[計量規則](https://learn.microsoft.com/en-us/microsoft-copilot-studio/requirements-messages-management)核對帳單。

由測試群組逐工作區啟用，先讀後寫。異常時依序關閉寫入、停用 profile、撤回套件及閘道路由，清點待稿與已派 Run，對帳後才恢復。保留收據、草稿及稽核，舊入口照常服務。
