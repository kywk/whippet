# Corgi 子專案、Agent 與平台登入改版

> 歷史草案。現行整合見[子案與 A2A](../agent-access/corgi.md)。

2026-12-16 設計訪談。查核 Whippet `9f455f7` 與本地草案、Corgi `dcb3ba5`。以下把已指定的方向、現行能力和待決提案分開。[術語](../../../GLOSSARY.md) · [新庫決策](../../adr/0002-whippet-fresh-baseline.md) · [進度](../../tracking/implementation.md)

## 已指定的方向

- Whippet 先連線至 Corgi 既有母專案。選用 Corgi 的工作區從母專案建立獨立子專案，依發布別名送件。
- 本輪直接建立一份最終 Flyway 初始結構。取消舊設定轉換、舊庫升級、雙軌與舊版排空演練。舊 CS-03、06、07、08 與 R6 不能照原稿開工。
- 平台使用 LDAP 帳密及指定群組准入，環境設定 Superadmin，登入後分派 RBAC。受測網站憑證、Manager、MCP 與 Corgi 服務身分各有不同用途。

## Agent 提案

建議 **2 個業務 Agent、5 種主要任務、3 個輔助 Skill**。依設定權與測試權分開，保留各任務既有工具限制。若未來驗收需要獨立裁決，再拆第三個角色。現有摘要只整理證據，發佈仍由人決定。

| Agent 需求（暫名） | 任務與主 Skill | 輔助 Skill | 操作邊界 |
| --- | --- | --- | --- |
| 工作區設定 `workspace-setup` | 設定訪談 `workspace-author` | 無 | 產生網站、範圍、角色與登入方式提案，經管理員確認。不得授權、讀取密碼或自行發布別名 |
| QA `qa-author` | 規劃 `usecase-planner` | `catalog-reuse` | 查詢可重用模組、提出計畫 |
| QA | 測試撰寫 `test-author` | 必帶 `playwright-authoring`，修復可用 `usecase-healer` | 探索、寫草稿、請求驗證，保留原斷言意圖 |
| QA | 模組撰寫 `module-authoring` | 修復可用 `usecase-healer` | 只寫模組候選稿並驗證 |
| QA | 驗收摘要 `acceptance-summary` | 無 | 零工具，只讀已提供證據，不能改結果或發佈 |

## 訪談順序

先決定上游交付責任、工作區建立失敗時的使用體驗、Agent 分工、LDAP 群組與 Superadmin 權限來源。再依答案確認子專案審核與生命週期、憑證分工、任務路由、群組移除時效及管理員復原方式。確認後才改寫實作契約與啟動開發。
