# Agent Gateway 拆分規格

公司可用單一 Gateway 調度多個產品的 AI Manager 與 Worker。開源使用者也可把同一套核心放進自己的產品，自行部署、管理與客製。首批消費端為 Whippet 與 Recruitment。[實作計畫](../../tracking/implementation.md#agent-gateway-拆分) · [分工任務](../../tracking/delegation.md#agent-gateway-拆分)

開發及驗證使用 Whippet repo 的 `agent-gateway/`。2026-11-29 完成整合後已搬至同層的獨立 Git repo `../corgi/`，Whippet 以 HTTP v1 與版本化 UI 套件接入。

## 部署與所有權

| 模式 | 啟用方式 | 管理邊界 |
| --- | --- | --- |
| 獨立服務 | 管理者建立 Project，填寫背景、使用範圍與政策，核發 Project API key。消費端後端持 key 呼叫版本化 HTTP API。 | 本服務維護所有 Project、節點、模型、機密、配額與排程。可單獨啟動管理 UI、資料庫與執行節點。 |
| 自治內嵌 | 宿主可從原始碼引入 Gateway 核心與管理 UI，使用宿主身分轉接器及本地初始化流程建立 Project。隨附可獨立建置的範例宿主。 | 宿主擁有資料、管理權、模型憑證、資源池與版本。安裝、執行、升級均無須上游帳號、註冊或連線；本地 Gateway 核心執行同一套授權與排程規則。 |

Project 位於 Workspace 之上。一個 Project 可有多個 Workspace；既有 Whippet Workspace 歸入 Whippet Project。每次任務固定單一 Project、Workspace 與終端使用者。共用實體節點可服務多個 Project，由管理者明確授權。不同自治安裝各自管理自己的節點池。

## 服務責任

| 所有者 | 資料與行為 |
| --- | --- |
| Gateway | Project、Workspace 綁定與政策版本、AI Manager／Worker 身分、能力、心跳、模型就緒、憑證參照與輪替、模型用量與額度、併行名額、排隊、派工、租約、取消、稽核及任務狀態。 |
| Whippet | 測試案例、草稿、版本、Playwright、瀏覽器與網站租約、測試帳號、腳本驗證、人工發佈與報告。領域 adapter 將任務轉為通用請求，執行獲授權的測試工具並接回候選稿。 |
| Recruitment | 應徵資料、使用者權限、欄位可見性及資料讀取工具。PoC 由已登入且有權的使用者指定一筆應徵資料，經助手讀取允許欄位；寫入工具不列入授權。 |

Gateway 使用不透明的工具與能力識別碼。其原始碼、資料表、公開協定、映像及預設管理介面均可在沒有 Whippet、Playwright 或瀏覽器的環境中建置與執行。Whippet 若讓瀏覽器與 Agent 共用主機最後一席，須透過通用資源租約向 Gateway 保留席位，領域程序回收由 Whippet 確認。普通測試執行與報告仍由 Whippet 管理。

## Project Harness 與任務生命週期

1. Project 背景提供給模型作為資料。另以結構化政策限制 Workspace、能力、工具、資源池、模型、預算與併行數。平台管理者分配上限，Project 管理者只能在獲配範圍內設定。API key 僅顯示一次，可輪替、撤銷；平台以驗證摘要辨識 key，模型憑證獨立保存。
2. Gateway 從服務憑證或本地可信身分取得 Project；宿主後端提供經驗證的使用者及 Workspace。提交時保存政策與意圖快照。派工、工具呼叫與結果提交均核對授權及租約；撤權後禁止後續受限操作。消費端每次讀寫業務資料時再驗證使用者權限。工具輸出與應徵資料均視為資料。
3. Gateway 依能力、模型就緒、Project 額度與有效心跳挑選節點。合格任務依入列順序派發；暫無合格席位的任務保留排隊且不阻塞其他可派任務。原子保留席位與模型預算，依 attempt 結算一次。自管 Worker 僅能接符合其可執行限制的任務；需硬性模型額度時，只能選可強制計量的路徑。
4. 任務由 queued 進入 running，可進入 waiting_input 並由同一授權範圍續行。終態為 succeeded、failed 或 cancelled。取消執行中任務先進入 cancelling，回收確認後才歸還席位。重連以 attempt 與租約版本對帳，拒絕過期結果。Gateway 成功代表 Agent 完成本次工作；消費端自行判定領域驗證與發佈。
5. 一般消費端只能看獲授權範圍的可用能力與任務。平台管理者可查跨 Project 資源與稽核。稽核保留 Project、Workspace、使用者、任務、attempt、工具、政策版本及結果代碼，排除模型金鑰與應徵資料內容。

## MVP 介面

以下路徑相對於 /v1。內嵌呼叫沿用相同的身分上下文與行為契約。正式欄位及正反例由 GW-0 固定。

| 操作 | 必要行為 |
| --- | --- |
| 管理 Project、Workspace、政策與 key | 管理入口提供建立、檢視、調整政策、核發及撤銷 key；另可配置 Manager、Worker、模型憑證與配額。一般 Project key 無權執行管理操作。 |
| POST /tasks | 以原使用者送入 workspace_id、agent_id、input 與 idempotency_key，回 202 與 task_id。同 Project 的相同鍵與內容重送回原任務，內容衝突回 409。 |
| GET /tasks/{id} | 回狀態、更新時間、attempt、等待或失敗原因及授權結果參照。有效身分查詢範圍外資料回 404，失效 key 回 401。 |
| POST /tasks/{id}/cancel、POST /tasks/{id}/resume | 取消重送可安全重試；續行檢查任務狀態與使用者授權。 |
| GET /agents?workspace_id=… | 回該 Workspace 已分配且可用的公司 Agent 清單，每筆含 id、name。平台管理者配置模型、計價及節點。 |

## 前台樣板

從 Whippet 的 DESIGN.md、版面與共用元件抽出可獨立引用的 React UI 套件與最小應用樣板。提供主題變數、導覽外框、表單、清單、狀態及空白／錯誤畫面。另提供 Agent 任務與進度元件，由宿主注入 API client、身分、路由與品牌。樣板可單獨使用，Gateway 管理台與 Whippet 都以套件渲染實際頁面。專案 key 只在宿主後端使用。

## 驗收情境

| 編號 | 從正常入口驗收 |
| --- | --- |
| A1 獨立與隔離 | 空資料庫啟動 Gateway，管理 UI 建兩個 Project；各核發 key 並提交任務。同名 Workspace 不混用，跨 Project 與同 Project 跨授權 Workspace 的查詢、取消及工具呼叫均遭拒。輪替後撤銷舊 key，舊 key 回 401。 |
| A2 自治與客製 | 封鎖上游網域，用範例宿主初始化本地管理者、設定自己的模型與 Worker、註冊自訂工具並完成任務。本地重啟可查歷史，無上游依賴。 |
| A3 共用調度 | 兩個 Project 爭最後一席，僅一筆執行，另一筆可查排隊原因。測缺模型憑證、配額耗盡、節點離線、取消重連、重送與過期結果。回收後下一筆可執行，無重複扣額。 |
| A4 Whippet 相容 | 內建、Vercel、Pi、MCP 互動及接單各走正常入口，各驗授權成功與跨界拒絕。核對撰稿、驗證、人工發佈、舊版本報告及共用席位。保留各入口實際結果與缺口。 |
| A5 Recruitment PoC | 由 Recruitment 後端使用自己的 Project key 提交任務；授權者可讀指定合成應徵資料的允許欄位。無權者、其他 Workspace、要求未授權欄位或寫入均遭拒，稽核與錯誤不含應徵內容。 |
| A6 共用前台 | 以同一版本 UI 套件建置 Gateway 管理台、Whippet 與空白樣板。替換品牌及導覽後仍可顯示排隊、執行與錯誤；樣板無 Whippet API 或路由依賴。 |
