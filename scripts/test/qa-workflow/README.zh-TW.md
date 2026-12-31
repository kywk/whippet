# W1-06 晴日小舖基準

[English](README.md) | 繁體中文

依 [E01、E10–E12](../../../docs/requirements/qa-workflow/acceptance.md) 重建訪客購物車。未取用 Lab 網頁、帳號或歷史 Run。以 Whippet `dc85b4d`、Corgi `cad6d7e` 為對照版本。原始需求、合成 QA 權限、六個預期值、頁面 SHA-256 與整合前置條件固定於 [baseline.json](baseline.json)。後續擴充另建版本，保留 v1。

## 隔離重跑

在 repo 根目錄使用 Node 22、Worker 鎖檔指定的 Playwright 與 Chromium、兩個 Go 模組指定的工具鏈。已建置 Worker 時直接跑以下兩行。

```sh
node scripts/test/qa-workflow/run.mjs
sh scripts/test/qa-workflow/faults.sh
```

若要限制建置寫入範圍，在本目錄準備獨立 Worker。下列命令只適用於首次建立，重跑請使用新目錄。已有相符的依賴時可將 `npm ci` 改成唯讀使用該份 node_modules 的符號連結。

```sh
cd scripts/test/qa-workflow
QA_LOCAL="${WHIPPET_QA_LOCAL:-$HOME/workspace/tests/whippet/qa-workflow}"
mkdir -p "$QA_LOCAL/worker"
cp -R ../../../runtimes/worker/{src,package.json,package-lock.json,tsconfig.json} "$QA_LOCAL/worker/"
(cd "$QA_LOCAL/worker" && npm ci && npm run build)
node run.mjs "$QA_LOCAL/worker"
```

- `node site.mjs E01` 或 `node site.mjs E10` 可單獨啟動站點，印出隨機 loopback origin 和內容摘要，Ctrl-C 關閉。程式入口為 `startSite(scenario, onAction?)`，回傳 origin、sha256、actions 與 close。重載重設購物車，重啟清空觀測計數。瀏覽器無切換價格或中斷連線的管理端點。
- `run.mjs` 自行起站，將相同的 [瀏覽器操作](cart.spec.ts) 和固定步驟交給本機 Worker 的 manual 入口，僅授權該站。每輪目錄為 `$WHIPPET_QA_LOCAL/round-*/{E01,E10}/`（預設 `~/workspace/tests/whippet/qa-workflow/round-*/`，不寫回 repo）。保留 input.json、evidence.json、output 下的 result.json、results.json、report.html 與附件。以 Chromium 點開報告檢查六個步驟，另開分頁核對重設。workerActions 是兩次點擊的站端觀測時間，另列含重設檢查的總紀錄。
- E01 要求 succeeded。E10 只讓兩罐合計顯示 NT$100，Worker 必須 failed 且錯誤與 HTML 均顯示預期 NT$120、實際 NT$100。檢查程式退出 0 代表兩筆符合基準，E10 原始失敗照留。任何其他錯誤退出非零。
- `faults.sh` 透過 Go overlay 將測試掛入對應 package，使用 `-race -count=1`。go vet 無法開啟虛擬新增檔，覆疊測試停用 vet。每輪 `$WHIPPET_QA_LOCAL/faults-*/` 保存環境與兩份測試日誌。只連本程序建立的 httptest 端點。

| 案例 | 中斷點與控制 | 可核對的證據 |
| --- | --- | --- |
| E11 | Manager 容量 1，首筆 ACK 後擋住啟動、合成動作落檔後、接收結果尚未保存時，分別關閉 WebSocket | 第二筆在回收前被拒，回收後可執行。重連比對 run、attempt、result message ID，兩筆各一次，峰值 1 |
| E12 | 送件前拒絕撥號、接單後丟棄回應、收到成功 finish 未結算即斷線、租約過期回 409、使用者取消 | 現行 Gateway client 以相同鍵重取 task，查原 attempt。未結算仍 running，過期與取消為 cancelled。日誌分列送件、結算、取消次數 |

## 正式整合與證據

上述入口只驗本機 Worker、Manager 搭配替身 runtime，以及 Gateway 用戶端搭配替身 HTTP 端點。Run 和 attempt 為本機識別。沒有模型、Docker、平台發佈或正式計數。E11 第二筆由測試持有，E12 同鍵重送由測試驅動，尚需在真實佇列及 Corgi 驗證對帳和去重。

1. 依 baseline.json 清單在獨立環境凍結版本與預算，管理員預先核對合成帳號、專屬 Workspace、站點授權與 Worker 實際取回的內容摘要。Docker 需另備隔離轉送，不能直接使用主機 loopback。缺項記 BLOCKED，不連共用 Lab。
2. 另開一般 QA 工作階段，從 Web 送出固定需求、確認計畫。E01 記錄是否自動摘要，人工確認發佈後另跑正式版，開啟兩份報告逐項核對。E10 使用原預期，保留失敗、核對禁止發佈。不得手動補稿或寫入資料庫。
3. E11、E12 逐點另開一輪，比對原案例、任務、回收與副作用。未知先對帳，取消不續跑，拒絕過期操作並保留原取消紀錄。

每輪從下列欄位另存一列到新目錄。缺值寫原因，僅留去識別化結果，排除金鑰、Cookie、模型輸入及敏感畫面。失敗另列重測輪次，清理限該輪資源。

```text
任務卡,案例,入口,輪次,台北時間,執行者,來源commit,映像digest,Corgi版本,模型,預算,資料版本,站點摘要
身分,Workspace,範圍,操作或故障時點,預期,實際,判定,受理ms,全程ms,決策數,重整結果,副作用數
request,Test,revision,Run,attempt,task,回收,對帳,正式版本,驗證報告,正式報告,證據路徑,缺陷,重測輪次,清理
```
