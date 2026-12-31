# WP-01 離線重播

[English](README.md) | 繁體中文

從 Whippet 根目錄同一個乾淨版本執行。需要 macOS、Python 3.10+、Go 1.27.5、Node 22.19+、Docker，預先備好 Go 模組、~/.npm 內 Worker lockfile 的套件、postgres:16-alpine 與 flyway/flyway:13.15.0。使用本機 Docker，勿連共用資料庫。重跑會覆寫同名證據，先確認可替換。

```bash
set -eu
umask 077
export TMPDIR="$HOME/workspace/tests/whippet/ai-perf-w0"
mkdir -p "$TMPDIR"
test "$(realpath "$TMPDIR")" = "$TMPDIR"
wp=scripts/test/wp-01
python3 -B "$wp/test_report.py"
python3 -B "$wp/replay.py" > "$TMPDIR/r07.txt"
bash "$wp/worker.sh" > "$TMPDIR/worker.txt"
python3 -B "$wp/report.py" > "$TMPDIR/summary.json"
```

- 種子沿用 RF-07 的合成標題檢查。每組暖機一批，三輪各四批並行，各批獨立資料庫，保留原循序 Tick。A 區十筆，首送觸發 B 區取消，另有到期查詢與中斷復原。instant、slow（每件 3 秒）、429、silent（300 ms）、dual（競爭 Tick）各自匯入。dual 不是 HA 接手驗證。未啟用池化試驗。
- 現有 drive 會取代原 Tick 且無入列時間。只在暫存 Go overlay 加入觀測並調整批數，錨點漂移即中止。原始 WP 行依序為從 CreateAuthor 呼叫起至返回、首次送出、替身返回、第二次 Tick 後讀取狀態的相對奈秒及成功旗標。CONTROL 行為兩次 Tick、取消、查詢、復原的耗時奈秒及重送、失敗、逾時計數。時間來源為單機單調時鐘。
- queueMs 從 CreateAuthor 返回算到送出，含同批剩餘建單。readUpperMs 含其他任務和兩秒等待。elapsedMs 是到測試讀回的上界。429 與 silent 分別按送件錯誤與逾時計，不能據此推論最終任務狀態。B 區各 12 筆，保留原值，不估 P95。分位數採升序第 ceil(pN) 筆。
- Worker 使用 managed-route.test 的 builtin 合成任務，逐次啟動真實 author/main.js，經標準輸入回覆固定離線答案。firstRequestMs 從建立程序前算到收到首個模型請求。elapsedMs 到程序結束。firstPass 只計單次請求即產出預期訊息的比例。各段為序列化 UTF-8 位元組，分別計算，非 token。
- 前臺擷取 ConversationPlan 的 readPlan 和 poll，搭配真實 planControls、即時 API 替身與虛擬計時器。前五分鐘 draft，後五分鐘 running，無 validationRunId。只算該元件 getPlan，首次載入另扣，無事件或重連。不可套到任一後端任務或全站。
- summary.json 保留分段及未知清單。六份 JSONL 僅匯出 G00 v1，trace 前兩碼按上述五組及 Worker 從 01 編號，後六碼為組內序號。未觀測完整關鍵路徑，spans 為 null，不扣整段替身耗時。三條路徑獨立，未量到點擊至繪製、模型用量、真實品質與 Manager 冷啟。不能據此宣告 P01 或 SLA 通過。
