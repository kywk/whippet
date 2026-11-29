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

## 回切判準

先停止向目標 Workspace 的 Gateway 路徑建立新任務，依固定來源等待或取消在途工作，逐一對帳 attempt、候選稿寫回與席位回收。已送到 Gateway 而回應不確定的請求先依原冪等鍵查回。完成對帳後才讓後續新 Run 使用原有派工路徑。回切演練應同時保留一筆舊歷史報告與一筆在途任務，核對報告識別、結果次數與回收後可用容量。
