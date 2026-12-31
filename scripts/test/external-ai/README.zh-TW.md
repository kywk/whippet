# XA-03 原生基線與 XA-06 成本比較

[English](README.md) | 繁體中文

依[驗收量測](../../../docs/requirements/external-ai/acceptance.md#量測)整理既有證據。Python 3.9+，只讀標準輸入，不連資料庫、租戶或模型。空表沒有實測值。

```sh
cd scripts/test/external-ai
python3 -B -m unittest -v test_cost
umask 077
work="$HOME/workspace/tests/whippet/xa-03/03b-baseline"
mkdir -p "$work"
(set -C; python3 -B cost.py --template > "$work/batch.json")
# 在本機填妥後執行
python3 -B cost.py < "$work/batch.json"
```

## 採集與對帳

1. 將測資版本、模組版本、起始狀態與驗收條件寫入同一份本機清單，用 `shasum -a 256` 的小寫摘要填 `fixtureHash`。每個入口從相同快照開始。先填陣列首項 `native`（原生對話），XA-06 再附加 `copilot`、`second` 各一項。各入口須有相同的案例正整數代號、情境、摘要及三碼大寫幣別。固定授權 `fixedLicense` 填同期間金額，未知填 null。
2. 逐次填 `attempts`，保留失敗，同案例重做沿用代號。`report` 對照已知報告核對結果與失敗階段，判讀正確填 `success: true`，不計發佈。`reuse` 全複用且跳過撰稿、`missing_module` 補齊指定缺件、`failure_repair` 修正預設失敗並保留斷言，這三類須符合條件且查到正式驗證、摘要及人工發佈才填 true，失敗填 false。未跑的情境移除，勿補零。
3. 按要求 ID 串起入口、派工、Worker、模型端與帳單。只填去敏代號，`requestId` 用本機一對一 UUID，對照表分開保管。每要求每階段一列，重試併入該列，跨嘗試重用要求或重複列會拒收。階段有查詢 query、提交 plan_propose、原生規劃 planning、撰稿 authoring、摘要 summary、修復 repair、正式驗證 validation、發佈 publish。只列實際經過的階段，缺計量仍保留該列。
4. 整數填新增平台模型呼叫 modelCalls、輸入加輸出 tokens、Corgi 子案數 corgiSubcases、工具次數 toolCalls、重試數 retries。另填 workerSeconds、latencyMs、可歸屬 credits 與同幣別 incrementalCost。費用以對帳後的增量合計填一次，Credits 已折入時不再加算，Corgi 轉送和模型端同筆只認一次。缺欄或 null 表未知，僅確認無用量才填 0。禁止放入原始文字、憑證或日誌。

## 解讀

輸出按入口列出逐筆明細（要求改為入口內流水號）、階段加總、各情境與整批統計。延遲為各列累計，成功率為成功嘗試占比。每成功發佈成本用該組全部嘗試增量費用除以成功發佈的不重複案例數，固定授權另列。零發佈或任何用量缺漏時單位成本為 null。小數用十進位字串輸出。未取得帳單不能宣稱免費。

結束碼 2 表示格式或基線不符，1 表示外部查詢或提交計畫的模型呼叫非零或未知。0 僅表示已輸入的列未觸發上述問題。檢查 missingEntries、missingScenarios、各階段與帳單完整性後再由負責人驗收。工具無法驗證漏列或原始證據真偽。

加上 `--require-complete` 可檢查放量前的量測表。三個入口、四個情境、費用、用量、各外部入口的查詢與計畫提交都要有紀錄。各入口至少有一個成功發佈案例，成功發佈的每次嘗試須列出正式驗證、摘要與發佈。缺漏時回傳 1，查看 missingEntries、missingScenarios 與 measurementGaps。仍須人工核對帳單、驗收與授權。

## 本機整合驗收

在 `~/workspace/` 下使用隔離的完整原始碼副本與一次性 PostgreSQL，設定 TEST_DATABASE_URL，先套用同版 Flyway 全部遷移並 validate。TMPDIR、GOCACHE、GOPATH、GOMODCACHE 均指定該工作區下的絕對路徑。使用專案指定的 Node、Go 和 Python。完整驗收另須在副本建置 Agent Bridge 並設定工作區內的 PLAYWRIGHT_BROWSERS_PATH 與 Chromium。

從副本根目錄執行 `python3 -B scripts/test/external-ai/verify.py --browser`，依序執行用戶端、量測單元與 Server 組裝案例。省略 --browser 只驗非瀏覽器範圍。已有 Go 隔離執行器時，以 `--browser --pattern` 取得 -run 參數，將 assembly 套件 `go test -json -count=1 -tags integration` 的輸出交給 `--browser --stdin`，另驗用戶端與量測。管線兩端都須成功。任何指定案例缺少、略過、失敗或套件未完成都拒收。只輸出組裝統計及缺少的測試名稱，失敗時在隔離環境查原因。完成後清除專用資料與快取。

此檢查不涵蓋 Web 互動、實際租戶登入、網路部署與帳單。各項仍依[驗收表](../../../docs/requirements/external-ai/acceptance.md)另行記錄。
