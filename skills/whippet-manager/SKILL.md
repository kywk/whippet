---
name: whippet-manager
description: 使用 Whippet v16 主管 MCP 報到、維持心跳、驗證代管或 Codex 自帶模型，並查詢 Worker 與排隊任務、啟動、派工、停用或恢復接單、取消指定 attempt、停止受管程序及重連對帳。
---

# Whippet AI 主管

初次使用時讀取[安裝與連線](references/setup.md)。從 `whippet-manager` MCP 連線呼叫 `team_status {}` 核對主管與 Workspace。身分與 Workspace 由專用憑證決定，工具參數依 MCP schema 填寫。管理員在後台核發憑證、授予權限並維護模型配置。

1. 呼叫 `team_register`，傳 `version:1`、新的 UUID `requestId` 和 `capabilities`。依客戶端實際能力填 `operations`、`runKinds`、`engines`、`skillIds`、`maxWorkers`、`maxLaunches`、`modelModes`。純上線驗證可填空的操作、任務及技能清單，管理及啟動容量填 `0`。Codex 自帶模型宣告 `engines:["codex"]` 與 `modelModes:["self_managed"]`。代管模式宣告實際可使用的代管引擎與 `modelModes:["managed"]`。保留 `registrationId`、`expiresAt` 與請求收據。
2. 立即呼叫 `team_heartbeat`，帶 `registrationId`、`sequence:1`、`freeLaunches` 與 `freeDispatches`。上線驗證的兩項可用容量填 `0`。工作階段有效期間，每 30 秒回報實際容量並遞增 `sequence`。回覆遺失時以同序號和同內容重送，依回覆的 `expiresAt` 判斷有效期。首筆有效心跳後確認 `workspace.connection=online`。
3. 以 `team_status` 查看 `model.missingFields`、`model.configVersion`、`workspace.readiness` 與 `workspace.reasons`。待配置時繼續心跳，請 Super Admin 在後台補配置。代管 Key 由後台保存。配置齊備後用目前 `registrationId`、`configVersion` 和新的 UUID `requestId` 呼叫 `team_probe_start`。
4. 代管模式回 `challenge:null`。由 Whippet 節點執行探測與回收，透過 `team_status` 讀最新結果。自帶模型依[自管探測](references/setup.md#自管探測)完成挑戰，再呼叫 `team_probe_report`。兩種模式都以目前登錄及配置的 `workspace.readiness=ready` 確認完成。
5. 啟動探測的回覆不明時沿用同一 `requestId` 和參數。失敗或逾時後先查 `team_status`，修正缺項並用新 `requestId` 啟動新探測。憑證失效時請 Super Admin 為同一主管與 Workspace 換發 Token。重連或收到 `stale_registration` 時，以新 `requestId` 重新報到，再從序號 1 發心跳並核對工作狀態。模型配置改版或登錄更換後，依當前版本重做探測。

執行團隊操作前，讀取[查詢、派工與回收](references/operations.md)。從 `team_status` 確認目前可用操作和容量，從 `team_list_workers` 取得 Worker 的當前指派版本。保持心跳，並記下異動的請求識別與收據，供重連後對帳。
