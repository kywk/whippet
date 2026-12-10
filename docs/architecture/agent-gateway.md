# Agent Gateway 抽取與相容邊界

[需求與驗收](../requirements/agent-gateway/spec.md) · [實作進度](../tracking/implementation.md#agent-gateway-拆分)

## 舊資料與切換

| Whippet 既有資料 | 切換時的處理 |
| --- | --- |
| Workspace、成員、測試帳號 | 宿主保留原 ID 與角色。以 Whippet 專屬 Project 綁定 Workspace；每一次代理呼叫都帶經宿主驗證的使用者身分。測試帳號憑證由宿主保管。 |
| Test、DraftRevision、TestVersion、Artifact | 主鍵與歷史留在原資料庫。候選稿寫回由宿主核對 revision；下載報告與人工發佈走原入口。 |
| author Run 與 attempt | 為每個新 Run 固定派工來源。Gateway 模式使用穩定的宿主 Run 識別作為冪等鍵，保存對應 task／attempt；舊來源繼續處理原租約直到回收。服務逾時重送沿用相同識別。 |
| AI Manager、Worker、團隊、模型與配額 | 依 Project 綁定的能力與資源池啟用新服務。原節點與憑證在舊 attempt 排空前維持有效；啟用新的節點身分與額度前先確認同一實體席位只有一個配置者。 |
| 瀏覽器租約與 MCP Token | Whippet 繼續核對網站、角色、租約及工具來源。舊互動與接單憑證沿用原範圍；不可將它們當作 Project key 或節點憑證。 |

## 需要一起檢查的入口

- 內建、Vercel、Pi 撰稿共享 Worker 工具迴圈；比對執行前的政策檢查、模型預算與結果寫回。原始碼入口見 [Worker 引擎](../../runtimes/worker/src/author/engine.ts)。
- Managed Manager claim、外部 MCP claim 與主管團隊 dispatch 都能挑選工作。三者根據 Run 建立時的派工來源核對資格，防止跨路徑重領。[Manager claim](../../services/server/internal/server/postgres.go) · [MCP claim](../../services/server/internal/server/external_author.go) · [團隊派工](../../services/server/internal/server/team_dispatch.go)
- MCP 互動可獨立取得瀏覽器。這條路徑與任務綁定的瀏覽器共用實體席位，兩者的回收都須由宿主確認。[瀏覽器租約](../../services/server/internal/server/browser_leases.go)
- Recruitment 現有 assistant/dispatch 會依目錄、角色與頁面處理問題。應徵資料 PoC 使用 Recruitment 既有的業務資料授權入口，Gateway 只接觸該任務獲准傳入的資料。原有目錄問答另行保有其正常入口。

## 接單預約復原

一般 MCP 接單會先在 Whippet 保存預約。若 Server 在取得遠端結果前重啟，同一 Token 可用新的 requestId 恢復未回覆的預約。Whippet 向 Gateway 重送原冪等鍵，取得任務後記錄回覆所用的 requestId；重播指向同一個 Run、attempt 與租約。已收件但仍排隊的任務也依最後查核時間分批對帳，使 Gateway 端取消能回寫 Whippet。

## 公司 Agent 撰稿快照

Whippet 核對 Corgi Assignment 的任務、Workspace、身分及租約後，在首次綁定撰稿 attempt 時保存公司設定及來源摘要。重送與重連沿用同一份快照。相同租約若回傳不同來源，Whippet 拒絕該次操作並對帳回收。升級前已綁定的 attempt 沿用原先的 author 資料。瀏覽器驗證與互動瀏覽器租約使用各自既有的設定。

- 受管撰稿沿 `Assignment.Author` 傳送 `companyAgent`，包含 `id`、`harness`、`domainInstructions`。內建、Vercel、Pi 共用 Whippet 的提示與工具守衛。公司指引須遵守 Whippet 規則、已固定的 Skill 與當前授權意圖。
- Skill ID 逐字對應 Whippet 已打包的 Skill。明確清單須包含當次主 Skill 與必備輔助 Skill，例如 `test-author` 搭配 `playwright-authoring`。已核准的 `usecase-healer` 可用於 Test、Module 撰稿，`catalog-reuse` 可用於 Use Case 規劃。其他已知 ID 保留給其對應工作，未知 ID 及缺少必備項目以 `skill_unavailable` 拒絕。新增輔助 Skill 沿用既有工具、預算及模型限制，並按 ID 排序後固定內容雜湊。
- Corgi `9e28b36` 的 `nodes.go` 及 `runtime/client.go` 使用 `json:"skills,omitempty"`。Workspace 明確選擇空集合與公司預設空集合都會省略 Assignment 欄位，Whippet 視同沿用既有必備 Skill。若收到明確的 `skills: []`，則按缺少必備 Skill 拒絕。Corgi 消費端的 Agent 清單僅提供 ID 與名稱，Task 查詢也沒有有效 Skill 清單。
- 自管 MCP 的 `task_claim` 和 `author_start` 回傳相同 `author.companyAgent` 與 Skill pins。存在打包內容時，`contextBundle.skillContents` 提供各 Skill 的 `main` 與 `references`，可比對 pins 的 SHA-256。已連接工具取 Whippet 允許項目與 Corgi 指派工具的交集，呼叫仍須核對 Token、範圍、租約、額度與 Gateway 核銷。回覆採用各入口既有的大小上限，候選仍走獨立驗證與人工發佈。

[合成驗收](../../scripts/test/gateway-whippet-smoke.py)可加上 `--company-snapshot`，在原流程核對模型系統指引、MCP 內容雜湊及重送結果。

## 回切判準

先停止向目標 Workspace 的 Gateway 路徑建立新任務，依固定來源等待或取消在途工作，逐一對帳 attempt、候選稿寫回與席位回收。已送到 Gateway 而回應不確定的請求先依原冪等鍵查回。完成對帳後才讓後續新 Run 使用原有派工路徑。回切演練應同時保留一筆舊歷史報告與一筆在途任務，核對報告識別、結果次數與回收後可用容量。

## 單軌升級與相容邊界（對齊 Corgi 7f273b2）

Corgi 完成單軌重建（`Workspace ⊃ Project`）後，Whippet 由全站單一 Project Key 升級為「每 Whippet Workspace 對應獨立 Corgi Project 與加密 Project Key」，並同步移除 `node_direct` 與遷移 Outbound Session。完整規格、契約與維運步驟見：

- [Corgi 單軌串接與消費端治理規格](../requirements/corgi-single-track/spec.md)
- [Corgi 單軌串接介面契約 v1](../../contracts/corgi-single-track-v1.md)
- [維運團隊 Corgi 配置與維運作業手冊](../guides/corgi-operations-runbook.md)
- [給 Corgi 專案的消費服務端調整建議](../tracking/handoff/corgi-consumer-feedback.md)
