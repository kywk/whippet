# Whippet MVP 規格

本頁定義產品行為與最低驗收條件。功能細節依下列專題規格，資料與服務邊界見[架構](../architecture/design.md)，既有介面見[平台契約](../../contracts/whippet-v1.md)。[實作計畫](../tracking/implementation.md)記錄完成度與驗證缺口，歷次開工指令與交接快照只供追溯。

[外部 AI 互動入口](external-ai/spec.md)支援企業帳號查詢及提交測試計畫。使用者可在 Web 審查相似案例、預期操作和費用，再決定是否執行。見[用戶端接入](../../integrations/README.md)與[分批任務](external-ai/tickets/README.md)。

## 目標

讓不懂 Playwright 的 QA 在 self-hosted 網頁平台透過對話建立 Playwright 測試，實際驗證、確認發佈後，由遠端執行節點執行並查看報告與即時畫面。

## MVP 範圍

| 功能 | 行為 |
| --- | --- |
| 登入 | 以四個固定開發身分登入，預選 QA User，Server session 綁定使用者 |
| 角色與 Workspace | 全站 Super Admin、Site Manager，工作區 Workspace Admin、Workspace User。依全站角色與 Workspace 成員授權顯示功能及檢查資源，支援建立 Workspace、指派角色與成員 |
| Workspace 設定 | 透過 AI 對話建立驗測目的、網站範圍、登入角色與背景；機密獨立輸入與保存，模型連線與金鑰由獲授權的來源管理員設定 |
| 測試列表 | 顯示名稱、描述、發佈版本及最近執行結果；可建立、編輯與執行。「新增測試」只需描述情境與預期結果，AI 規劃步驟並選用或建立模組 |
| 測試詳情 | 概覽顯示目前正式版本的 Markdown 說明、背景、標籤、執行紀錄、唯讀腳本與版本歷史。QA 可直接編輯說明、背景與標籤，或採用 AI 建議的標籤。每筆版本有簡短變更摘要、上一個發佈版本的腳本差異，以及該版本的驗證報告入口。 |
| 編輯 | 新建／修改時右側為完整對話工作區；AI 修改腳本，驗證、監看、結果與確認操作嵌入對話 |
| 草稿 | 每個 Test 最多一個活躍編輯週期，保留 revision 與專屬對話；可續編或確認放棄 |
| 發佈 | 同一 revision 成功驗證、報告保存、AI 完成版本說明與背景摘要，再由 QA 明確確認發佈 |
| 封存 | 將 Test、Module 或 Use Case 移出一般清單，保留版本、報告與已固定的引用 |
| 執行 | 固定已發佈版本；支援排隊、執行、取消、逾時及失敗 |
| 報告 | 結果摘要、時間、錯誤與日誌；正常完成提供 Playwright HTML report；失敗保留可取得的 trace／截圖 |
| 監看 | 執行期間唯讀畫面；WebRTC 主路徑、JPEG 轉送備援；監看中斷不停止測試 |
| Agent | 工作區設定與 QA 撰稿可分別指派直連模型、外部 Agent 或 Corgi。撰稿、瀏覽器操作與正式驗證分別授權 |
| Manager | 受管節點登錄、心跳、Workspace 指派與共享容量 |
| 通訊 | Manager 主動連 Server WebSocket；支援重連與任務狀態對帳 |
| 部署 | Linux Docker Server；Linux／Mac Docker 執行節點；MVP Chromium |

## 主要流程

1. 登入後選擇獲授權的 Workspace。管理員確認驗測目的、逐站範圍及登入需求。涉及登入後流程的站台須各有成功登入的測試帳號。帳密由專用欄位輸入。
2. QA 描述情境與預期結果。AI 列出步驟、斷言、副作用與待釐清事項。**QA 確認計畫**後才自動製作，優先重用固定版本的模組。
3. 在同一案例查看草稿、自試、正式 E2E 與摘要。中斷後恢復已保存的對話與進度，保留原始斷言。恢復不依賴原瀏覽器記憶體。
4. **QA 確認發佈**時，Server 在同一交易核對最新 revision、有效成功報告及必要摘要，建立不可變版本。Use Case 和本批新增的 Module 一起成功或全部不發佈。
5. QA 另行啟動正式執行，查看排隊、唯讀畫面、歷史與該版本報告。

## 業務規則

- Test 是可執行的測試資產，與 Playwright 的 project 設定不同；MVP 可先是一份 spec 加必要支援檔。
- 草稿修改產生新 revision；樂觀鎖避免多人編輯時靜默覆寫。衝突提示重新載入即可，不做協作編輯。
- 驗證綁定 revision、程式內容雜湊、執行設定快照與 Worker 映像版本。相關內容變動後重新驗證。
- 未發佈 Test 可驗證草稿；一般執行按鈕只執行已發佈版本。
- 正式失敗保留原版本；Agent 修復進入草稿，再走驗證與確認。
- 對話等待使用者期間釋放 Worker。受管工具、驗證與正式測試共用節點容量，依 Workspace 指派與執行資格在符合條件的任務間按 FIFO 取件。
- 模型服務失敗時回報可重試錯誤並保留草稿；已發佈的純腳本執行不依賴模型可用性。
- Worker 異常：保存可取得證據、回收程序與容器、確認回收才放行下一個任務。
- 連線中斷不自動重新執行任務；執行結果未知時呈現中斷／待對帳，避免重複操作被測網站。

## MVP 不實作

真實帳號註冊與登入、Polling／HTTP Push adapter、SSO／MFA、人工遠端操控、多人即時協作、排程／CI 觸發、跨瀏覽器矩陣、自動修復後發佈、完整配額與稽核系統。

保留資料欄位或介面即可，不建立完整外掛框架。被測網站的 SSO 與平台登入是不同功能。

## 專題規格

| 決策範圍 | 依據 |
| --- | --- |
| 身分、工作區與登入 | [全站管理](site-management/spec.md) · [逐站測試帳號](workspace-test-accounts/spec.md) |
| 編輯與復原 | [對話工作區](ai-workspace.md) · [QA 主流程](qa-workflow/spec.md) · [畫面與操作](qa-workflow/qa-experience.md) |
| 組合與發佈 | [Module、Plan、Use Case 與 Harness](usecase-agent-platform.md) · [選用客製報告](custom-report/spec.md) |
| 來源、執行位置、帳密與證據採認 | [Agent 接入 R1–R8](agent-access/spec.md)取代舊單軌限制。選用 Corgi 才適用[子案與 A2A 契約](../../contracts/corgi-consumer-sdk-v2.md) |
| 可靠性與效能 | [整合驗收](acceptance-reliability/spec.md) · [系統改善](refactor/spec.md) · [AI 執行效能](ai-performance/spec.md) |

## 最小交付條件

- 依[QA 驗收矩陣](qa-workflow/acceptance.md)從中文描述走到正式執行。確認計畫不授權發佈，發佈也不自動執行。重送同一請求只建立一筆工作。
- 兩件商品預期 120 元、實際 100 元時，顯示差異並拒絕發佈。不得改斷言換取成功。舊 revision、自試、缺報告或未完成必要複驗同樣不得放行。
- 依[接入驗收矩陣](agent-access/acceptance.md)驗證未配置 Corgi 仍可直連撰稿與驗證，模型離線仍可跑已發佈腳本。跨工作區不得讀取帳密、操作瀏覽器或取得報告。
- 併發上限設為 1，第二個任務等待；第一個停止且資源回收後第二個才開始。
- Manager 重連不產生重複執行；可在代表性的 Mac Docker 節點完成一個任務。
- 有可觀看的執行畫面；WebRTC 與備援各自的實際驗證狀態如實記錄。
