# 第一批開工指令

你是 Whippet 整合負責人。先交付可在沒有 Corgi 時運作的第一條流程。同時查核 Corgi SP6，避免上游問題阻塞本地功能。驗收通過後按批次繼續。每批都交付可重現的建置、操作步驟、測試結果和限制。

[AGENTS](../../../AGENTS.md) · [規格](spec.md) · [架構](../../architecture/agent-access.md) · [契約](../../../contracts/agent-access-v1.md) · [進度](../../tracking/implementation.md#agent-接入與委派執行) · [分工](../../tracking/delegation.md#agent-接入與委派執行) · [任務索引](tickets/README.md)

## 開工前

1. 設計依 Whippet 9f455f7 加本地文件及 Corgi 3d126ef。先核對兩側版本、未提交內容與索引。保留使用者變更。文件未提交時先確保接手工作區能讀取完整文件。僅對有 .codegraph 的專案先使用 CodeGraph。
2. 以 [Harness](../usecase-agent-platform.md#agent-harness) 為準。共同介面由總指揮持有，按[分工](../../tracking/delegation.md#agent-接入與委派執行)分配實際檔案。具名 owner 與進度只填實作計畫。每輪回報真實結果，不以文件、mock 或未進入測試的成功退出碼代替通過。
3. 準備[隔離環境](operations.md)與[測試資料](acceptance.md)。檢查專用 TEST_DATABASE_URL 指向可用的隔離庫，不能使用現有 Lab 或正式環境。只用假帳密及獲准的模型、測試站和 Agent。

```sh
git status -sb
git log -1 --oneline
git worktree list
if test -d ~/workspace/corgi; then git -C ~/workspace/corgi log -1 --oneline; fi
docker version
docker compose version
go -C services/server version
node --version
if test -d .codegraph; then codegraph explore "AdmitAuthor QueuedLocalRun startExternalAttempt GatewayAuthorTransport"; fi
```

## 第一批分工與整合

- [AA-01](tickets/aa-01.md) 先固定資料表、角色、來源、錯誤、路由與版本快照。以空庫建立工作區並驗證未授權拒絕。不在現有庫修補 V1。
- [AA-04](tickets/aa-04.md) 可立即並行，以 [SP6 清單](corgi.md) 驗上游。缺少實機環境先完成離線 Manifest、SDK 測試與差異清單，列出未通過項。
- AA-01 鎖定介面後 [AA-02](tickets/aa-02.md) 和 [AA-03](tickets/aa-03.md) 可並行。前者交付受管執行，後者交付來源、指派與測試 UI。整合者負責共用 assembly、路由註冊及契約樣本。
- 展示路徑為未設定 Corgi → 建立直連來源並測工具 → 指派工作區兩角色 → 訪談確認站台 → 產生腳本 → 驗一次成功、一次斷言失敗 → 檢查報告 → 只對成功版本人工發佈 → 執行正式 Run。再驗一次取消回收與跨區拒絕。

## 必要檢查

依鎖檔準備依賴。先建 Worker 再驗 Manager。下列為從 repo 根目錄執行的基準，按各批修改模組選取。SDK 請在 Go 1.25 以上的 shell 跑並核對 TestSubproject 名稱。Bridge 需 Node 22.12 以上。涉及產品入口須另跑矩陣，單元測試不能代替。

```sh
npm --prefix runtimes/worker run build
go -C services/server build ./...
go -C services/server test ./...
go -C services/server test -tags=integration -race -count=1 -p 1 ./...
go -C services/manager test ./...
npm --prefix apps/web run build
npm --prefix runtimes/agent-bridge run build
npm --prefix runtimes/agent-bridge test
if test -d ~/workspace/corgi/sdks/go; then
  go -C ~/workspace/corgi/sdks/go version
  go -C ~/workspace/corgi/sdks/go test -count=1 -v ./...
fi
git diff --check
```

若本機沒有 Corgi，AA-04 記錄缺少上游同版 SDK，不能將條件略過標記為通過。

## 交付格式

填批次與版本、任務、變更檔、介面差異、實測入口、正反案例、去識別證據位置、未驗原因、回復結果及下一個可開工項目。每批留存通過與失敗證據。若有上游缺口，繼續不受影響的工作，未符合放行門檻的路徑不得宣稱完成。
