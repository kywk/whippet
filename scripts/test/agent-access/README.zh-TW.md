# Agent Access 第一批整合 E2E（QA W1）

[English](README.md) | 繁體中文

**模擬模型、真實其餘堆疊。** 對話模型是 `fake-model.mjs`（OpenAI 相容：Responses 與 Chat Completions，含 tool calls，依 `brain.mjs` 腳本化回應）。Server、PostgreSQL、Flyway V1、Web bundle、Manager（`WHIPPET_MANAGED_AUTHOR=true`）、Worker 映像（`aa-qa-worker:w1`，本分支建置）、Playwright 與晴日小舖 fixture（`scripts/test/qa-workflow/site.mjs`，兩個新容器：正確價 E01、故意錯價 E10）皆為真實。完全不設 Corgi/AgentGateway 變數。

## 一鍵執行
```sh
sh scripts/test/agent-access/run.sh            # 建置(有快取) → 起堆疊 → 跑 E2E → 清理
sh scripts/test/agent-access/run.sh --keep     # 結束後保留堆疊供手動檢視（Web: $WHIPPET_AA_LOCAL/state.json 的 webOrigin，預設 ~/workspace/tests/whippet/agent-access/state.json）
sh scripts/test/agent-access/run.sh --rebuild  # 重建 server/manager/web/worker 映像
```
結果：`$WHIPPET_AA_LOCAL/last/result.json`（各步驟 ok/kind/Run ID）、`$WHIPPET_AA_LOCAL/last/fake-model-trace.jsonl`（模型端每次請求）。約 2–3 分鐘。狀態與產物預設在 repo 外的 `~/workspace/tests/whippet/agent-access/`，不得寫回專案目錄。

## 前置
Docker（OrbStack）、Node 22、Go（`GO=/opt/homebrew/bin/go` 可覆寫）、openssl、`whippet-aa-testdb`（127.0.0.1:25499，帳密 whippet）。每次在其中新建庫 `aa_qa_w1_<id>`，結束時只 DROP 自己的庫，不碰其他資料庫或容器。使用者為隔離 fixture（`aa-super`、`aa-a-admin/qa`、`aa-b-admin/qa`），不依賴 dev-*。

## 檔案
`stack.mjs` 起/停堆疊（自簽 CA、Server HTTPS、Manager、`web-proxy.mjs` 供瀏覽器使用）、`e2e.mjs`＋`e2e-flow.mjs` 流程、`fake-model.mjs`＋`brain.mjs` 模擬模型、`shop-relay.mjs` 晴日小舖容器轉接。

## 清理（異常中斷時）
```sh
node scripts/test/agent-access/stack.mjs down   # 停程序、移除自己的 shop/Worker 容器、DROP 自己的資料庫
```
`WORKER` 映像 `aa-qa-worker:w1` 與狀態目錄（預設 `~/workspace/tests/whippet/agent-access/`）保留作快取，可手動 `docker rmi aa-qa-worker:w1; rm -rf ~/workspace/tests/whippet/agent-access`。

## 流程對應
A 來源/探測/授權/指派 → B 訪談與提案確認 → C 撰稿與驗證（成功／斷言失敗）→ D 失敗版不可發佈、成功版人工發佈、正式 Run（零模型請求）→ E 容量 1＋取消回收、B 區隔離、撤權 → F 零 Corgi 與 Worker 無金鑰紀錄。`QA_W1_WORKAROUND=d1` 為已過時的 D1 佔位列（修正後不需要）。
