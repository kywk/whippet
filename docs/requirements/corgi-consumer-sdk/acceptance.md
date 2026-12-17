# Corgi 消費端 SDK 切換驗收

> 這是舊 CS 草案。開工請改用 [AA 版本](../agent-access/acceptance.md)。

以下是切換條件，尚未代表測試通過。每項記錄「通過／失敗／未驗證」及證據位置。缺少真實環境、SDK 能力或必要權限時，逐項標記未驗證並列出阻礙，繼續執行其餘案例。

## 環境與共用準備

- 從 Whippet 根目錄執行。記錄兩個專案的 commit、Go SDK 模組版本、Worker 映像 digest、資料庫遷移版號及測試時間。使用隔離的 PostgreSQL、實際建置的 Corgi Gateway、Whippet Server、Manager、Worker 與 Playwright 測試站。Corgi 設定公開基底及成果儲存，至少一輪經含子路徑的反向代理。
- 準備 A、B 兩個 Workspace，各自綁定獨立 Project 與 Key。A 準備兩名權限不同的使用者及兩枚 Agent Token。發布受管撰稿、外部接單、瀏覽器驗證別名，涵蓋 Agent 和 Group。另備僅 B 可用的別名。節點使用獨立 Node Token。
- 以遷移後的 `scripts/test/gateway-whippet-smoke.py` 驅動正常入口，先用 `python3 scripts/test/gateway-whippet-smoke.py --help` 核對參數。指定實際 Corgi checkout 與其建置的 Gateway，或連至同版隔離實例。記錄實際命令。腳本未涵蓋的案例由操作介面或正式 API 補驗，禁止直接寫資料庫製造通過結果。

## AT01　確認依賴並清查舊消費端

```sh
git rev-parse HEAD
git -C ../corgi rev-parse HEAD
(cd services/server && GOWORK=off go list -m -json github.com/whippet/corgi/sdks/go &&
 GOWORK=off go list -deps ./cmd/server | grep -F github.com/whippet/corgi/sdks/go)
(cd ../corgi/sdks/go && go test -race ./...)
git grep -nEi '(/v1)?/targets|/v1/tasks|"/tasks|/result|X-Gateway-User-ID|wire[_-]?target|(author|external|browser)_?target|gateway_mode|WHIPPET_AGENT_GATEWAY_(PROJECT_ID|PROJECT_KEY|MODEL_ROUTE|DIRECT_MODELS)' -- services apps runtimes scripts deploy contracts docs/guides
git grep -nE 'message:send|/v1/agents|/resources/leases|/tool-grants|http\.(NewRequest|Client)|\.Do\(' -- services/server/internal
```

- 逐筆分類命中，附路徑、行號與理由。無命中時 `git grep` 回傳 1。另查未追蹤的新檔及由片段組成的 URL。舊版拒絕測試、不可改寫的歷史遷移與無關業務路徑可保留，現行設定、UI、契約、範例、部署與 smoke 不可繼續教人或要求使用舊消費端。
- 確認 Server 實際依賴固定版本的官方根套件，無本機路徑替換或管理套件介入執行。沿呼叫點查目錄、送件、查詢、取消、租約及核銷均進入官方 SDK。若 SDK 尚缺能力，先在 Corgi 補齊並驗證，禁止 Whippet 自製 HTTP 備援。節點傳輸獨立查核。
- 彙整下列案例的 Gateway 存取紀錄，去掉部署前綴後確認舊 `/v1/targets`、`/v1/tasks` 與子路徑請求均為零。A2A 基底下的 `/tasks/{id}` 與節點的 attempt 路徑分開統計。

## AT02　管理與發布別名

Super Admin 以 Workspace 設定入口儲存三個別名，重讀核對值與 Key 遮蔽。將一個別名放在授權目錄第二頁，確認可選用。變更 Group 成員後用同別名建立新工作，核對實際 Assignment。分別提交舊 type/id、B 專屬別名、未發布別名及一般使用者更新請求，均須拒絕且原設定不變。清除單一用途，確認僅該用途停用。撤下已儲存的發布或換成規格不相容的名片後再送件，確認拒絕且無本機 AI 備援。

## AT03　服務主體與操作者

A 的兩名使用者各送一筆獲授權的工作。比對 Corgi 稽核中的同一服務主體與 Whippet 紀錄中的各自 actor。確認出站未傳 `X-Gateway-User-ID`。以無權使用者及 B 的身分分別讀取、取消 A 的工作或取用成果，均不得取得資料或改變工作。以錯誤 Project 的 Key 測試身分查詢和儲存拒絕，確認不同譜系不可接管未結算工作。輪替同譜系 Key 後確認既有工作仍能追蹤，撤銷舊 Key 後確認它無法再送件。

## AT04–AT08　五個正常入口

每列各留一組放行與拒絕紀錄。受管案例從對話要求產生腳本，核對 Assignment 的實際 harness、候選稿、瀏覽器驗證及可讀報告。拒絕時檢查被禁止的工具沒有副作用，未驗證的版本無法發佈。

| 案例 | 放行 | 拒絕 |
| --- | --- | --- |
| AT04 內建 Agent | builtin 在允許網站完成撰稿及送驗 | 要求瀏覽器導向範圍外網站，確認未造訪 |
| AT05 Vercel | 以 Vercel adapter 完成相同任務 | 令實際工具呼叫超過任務額度，確認超額呼叫未執行 |
| AT06 Pi | 以 Pi adapter 完成相同任務 | 要求取用未綁定帳號，確認無帳密或登入結果外洩 |
| AT07 MCP 互動 | 透過 MCP 開啟瀏覽器、操作、續租與關閉，查席位回收且無新增撰稿任務 | 換另一枚 Token 及跨 Workspace 操作同一 session，原持有者仍能正常使用 |
| AT08 MCP 接單 | agent-bridge 經 `task_claim`、`task_submit` 完成外部撰稿並送驗 | 換 Token 提交他人任務，再以逾期租約提交，均不新增候選稿 |

若模型未發出預期的工具呼叫，只能證明模型行為。須由同一入口用可重現輸入觸發平台拒絕，保留拒絕位置與原因碼。

## AT09　A2A 去重、恢復與取消

在代理端丟棄首次已受理的回應，重啟 Whippet 後確認以原別名、原 `messageId` 和相同內容重送，只建立一個 task、一次有效執行。以同識別碼變更內容須拒絕。工作中途從 Whippet 取消，查到終態與席位回收才算完成。另跑一次已完成及一次斷言失敗，核對 Whippet 結果與報告，HTTP 200 本身不足以判定成功。

## AT10　成果回條

查真實完成任務的 `artifacts[].parts[].data`，依約定格式核對精簡回條與本地工作、結果及證據的關聯。確認無完整腳本、報告、追蹤檔或機密。使用隔離測試節點分別交付缺漏、錯綁及重複回條。缺漏或錯綁不得標成功，重複不得造成二次寫入或發佈。保留欄位名、大小、比對結果及本地報告識別碼。

## AT11　節點與 SDK 權限邊界

受管和外部節點各以 Node Token 註冊、連線、領件並回報。驗證 WebSocket 中斷後重連與代理拒絕升級後的 Long-Poll。交換 Project Key 與 Node Token 呼叫對方入口，均須拒絕。從正常工具與瀏覽器流程核對 SDK 核銷、取租、續租、釋放，改變核銷參數或使用過期租約版本必須失敗。確認授權沒有重複執行，席位最後回到基準值。

## AT12　維護排空與復機

依[維護與復原程序](operations.md)，在隔離舊環境保留排隊、執行中、外部已領件及開啟中瀏覽器各一例。暫停新派工，確認仍有在途工作時阻止切換。讓既有工作完成或明確取消，核對 Whippet、Corgi、Worker 三方待送、在途、待回報及有效租約均已清空，再備份並套用遷移。確認有效密文保留、別名留空且派工遭拒。復機後重跑 AT02 與五入口，確認舊工作未重送、歷史報告可讀。正式 Run、重測、inspection、登入驗證各跑一次，確認走本機 Manager 且無 AI 派工。另於維護演練中驗證切換失敗時維持停送，依復原程序回復一致版本。不得啟用雙寫或舊消費端自動回切。

## 證據與替身限制

每項附版本、步驟或命令、預期與實際結果、時間、Workspace 代號、相關 Run／session、別名、messageId、task／attempt ID、拒絕原因及去識別化的日誌或報告位置。遮蔽憑證、Cookie、簽章網址、個資及輸入內容。拒絕發生在送件前時，以請求關聯碼及 Gateway 無對應派工的紀錄佐證。

Mock、HTTP fixture、錄製回放與 SDK 單元測試可驗證序列化、錯誤映射、重試及異常資料。標示每個替身及其涵蓋範圍。使用模型替身時只能認列實際跑過的傳輸與平台檢查。跨專案驗收須有真實 Gateway、正式 SDK、對應入口及雙方可對照的執行紀錄，單邊測試、直接呼叫內部函式或僅有腳本結束碼均不足以通過。
