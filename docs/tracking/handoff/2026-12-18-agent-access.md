# Agent 接入 — 驗收與交接（AA-15）

候選 SHA：`a0e032c`（分支 aa/15-acceptance，基於 AA-14a/14b 合併後的 feature/agent-access）。模型：本機無真實對話模型，受管直連用假 OpenAI 相容服務（標「模擬」）。

## 部署步驟
見 `deploy/README.md`（獨立／混合）與 `runtimes/agent-bridge/README.md`（Agent 主機）。Manager：`WHIPPET_MANAGED_AUTHOR`、`WHIPPET_MANAGED_BROWSER`（受管瀏覽器席位需此旗標）。Server 需 `WHIPPET_SECRET_MASTER_KEY(_FILE)`。Corgi 為選用（混合部署由管理 API 設母案）。

## 重跑
`GO=/opt/homebrew/bin/go IMAGE_TAG=aa15-clean sh scripts/test/agent-access/acceptance.sh`（run.sh → bridge-run.sh → drill → 定向整合測試；僅用隔離庫 25499）。

## 逐案結果（本輪實跑；未實跑者標明來源）
| 案 | 真實 | 模擬 | 未驗／部分 | 失敗／上游受阻 |
| --- | --- | --- | --- | --- |
| T01 | drill 6 項（空庫 migrate/validate、錯庫、改 checksum、舊史拒啟、還原）、run.sh 重啟前後 | | 授權使用者建區的 Web 路徑 | |
| T02 | A7、E2（B 讀不到 A 來源／指派） | | 預設複製與覆寫、並發更新、撤共用後新件拒（僅 AA-03 單元／整合，本輪未重跑） | |
| T03 | Responses＋Chat 兩協定各一、未准端點 probe 拒、零 Corgi 設定／資料列／連線、Worker 無金鑰 | 模型（假服務）；訪談／撰稿／摘要 | 重導、錯配協定、無工具能力、逾時可區分性；封包層零 Corgi 抓取 | |
| T04 | 驗證成功／斷言失敗各一、正式 Run 零模型請求、容量 1＋取消回收、失敗版不可發佈 | | 重測、inspection、客製報告（未重跑） | |
| T05 | | | 2.1 部分 | G1–G4（AA-04：無 GetTask/CancelTask、無附件、無工具核銷、無個體映射），上游受阻，不宣稱通過 |
| T06 | 配對、報到、領件、同碼 8 併發僅 1 成、假冒憑證拒、輪替、重連 | | 展示能力與容量 UI | |
| T07 | 領前離線恢復、丟失 tool／submit 回應重送僅一次、取消後遲到提交 409、撤銷後退出 | | 期限過後不可領、失聯席位隔離 | |
| T08 | MCP 接單（真實參考客戶端）、CLI＝真實 Claude Code 2.1.351 一次呼叫、MCP 互動（既有整合測試） | A2A（本地假宿主） | 五個主 Skill 僅 workspace-author／test-author／acceptance-summary 走過；OpenClaw 未安裝；Claude Code 當 MCP 宿主未測 | |
| T09 | P2 探測：真實 Chromium、目錄檢查 | | B 不可達／唯讀／穿越／連結／重導／重配拒絕僅 AA-08 測試，本輪未重跑 | |
| T10 | `TestT10CrossStackThreeModesAndRefusals` 通過（跨堆疊三模式與拒絕） | | **agent_tool 登入端到端未跑**（僅 Bridge 單元）；日誌秘密掃描未在整堆疊做 | |
| T11 | 單項已有（P3 受管瀏覽器、AA-10 執行器測試） | | 六階段以真實 Agent 主機＋Go Server＋Bridge 串接端到端：未驗 | |
| T12 | 委派證據門檻整合測試（Delegated/Bundle）通過 | | 重放 nonce、錯雜湊等逐項未重跑 | |
| T13 | 人工發佈、無證據拒、需複驗拒、Use Case 批次閘通過（整合測試） | | **Plan 批次（Use Case＋新 Module）整批發佈未驗**（AA-11b 已列缺口） | |
| T14 | Corgi 整合測試通過（fixture／隔離 Gateway 層級） | | 真實 Gateway 多狀態與重啟查回未重跑 | G1 阻擋查詢／取消 |
| T15 | `TestT15*` 通過（fixture） | | 真實節點、重送／收費對帳 | G1/G3/G4 受阻（交拒絕證據，不宣稱通過） |
| T16 | 乾淨建置（AA-14b）、drill、compose 設定測試 | | Linux、跨主機、WebRTC／備援、窄畫面、鍵盤、復原演練、compose 全堆疊起 | |

Harness 橫向（builtin/Vercel/Pi/MCP 互動/MCP 接單/A2A/CLI 各正常＋五種拒絕）：**未以同一候選版逐入口系統化跑完**。本輪只實跑：受管直連（假模型）、外部 Bridge＋CLI（真實 Claude Code 一次）、MCP 接單、A2A（模擬）的正常路徑，以及撤權／越區／取消後遲到提交／假冒憑證拒絕。builtin 與 Vercel 與 Pi 的差異、工具超額、偽裝人工來源的逐入口計數不變驗證：未驗。

## 證據位置
`scripts/test/agent-access/.local/last/`（result.json、fake-model-trace.jsonl、bridge 輸出；gitignore，不入版控）。原始輸出：本輪 scratchpad 內 run1/run2/run3.log。

## 剩餘缺口與責任人（建議，需 t2ky 確認）
1. 全入口矩陣與 Plan 批次（新 Module）整批發佈、agent_tool 登入端到端：補測試腳本（QA 後續批）。
2. T05/T14/T15：Corgi G1–G4 為 Corgi 上游（SP6）。
3. T16 Linux／跨主機／WebRTC／窄畫面／鍵盤：真人與自動化分列，另排。
4. 其餘 AA-11b／AA-10 報告所列風險。

## 復原
`node scripts/test/agent-access/stack.mjs down` 停堆疊並 DROP 自建庫；drill 結束自行 DROP；映像 `whippet-server:aa15-clean`、`aa-qa-worker:w1` 可 `docker rmi`。

## 下一步
補上述缺口後以 acceptance.sh 重跑；上游 G1–G4 解除後重做 T05/T14/T15 真實驗收。
