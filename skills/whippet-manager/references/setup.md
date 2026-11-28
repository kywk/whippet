# 安裝與連線

將完整 `skills/whippet-manager` 資料夾複製到 Codex 專案的 `.agents/skills/` 或個人的 `~/.agents/skills/`。保留 `references/`，讓安裝後的 `SKILL.md` 可以讀取本頁。

請 Super Admin 在全站後台建立或選用主管、授權目標 Workspace，再核發該主管於此 Workspace 的專用 Token。使用核發回應的完整 MCP Streamable HTTP URL。將 URL 設為 `WHIPPET_MCP_URL`，透過秘密儲存把 Token 注入 Codex 啟動環境的 `WHIPPET_SUPERVISOR_TOKEN`。遠端使用 HTTPS，部署採用私有 CA 時請依客戶端設定信任該 CA。

```sh
codex mcp add whippet-manager --url "$WHIPPET_MCP_URL" --bearer-token-env-var WHIPPET_SUPERVISOR_TOKEN
```

若已設定同名連線，先用 `codex mcp get whippet-manager` 核對目標。從同一環境啟動 Codex，使用 `/mcp` 確認 `team_status`、`team_register`、`team_heartbeat`、`team_probe_start`、`team_probe_report`，再執行 `$whippet-manager` 報到。團隊操作所需工具見[查詢、派工與回收](operations.md)。HTTP 401 時核對環境中的 Token 與有效性。若工具未列出或回 `tool_unavailable`，確認連線使用主管 Token 且 Server 已接上 v16。Worker Token 用於外部 Worker 報到與接單，節點 Bearer 用於 WSS 與 Manager HTTP。

## 自管探測

1. 核對 `team_status.model` 的 `mode=self_managed`、`engine=codex`、`provider` 及 `model` 對應目前 Codex 工作階段實際使用的設定。模型憑證由本機配置提供。
2. 對 `team_probe_start` 回覆的 `challenge.prompt` 執行一次獨立模型請求。只送「原樣輸出下列挑戰字串」的指示與該挑戰字串，空工具清單，最多 128 output tokens，在 `challenge.expiresAt` 前完成。使用同一模型配置下可設定這些限制的本機推論入口。若客戶端無法執行這種請求，回報目前的限制。
3. 模型輸出去除首尾空白後完全等於 `WHIPPET_PROBE:<probeId>` 才取得 `passed`。模型服務回 401 或 403 用 `provider_auth_failed`，連線或其他服務錯誤用 `provider_unavailable`，輸出無效用 `probe_failed`。呼叫 `team_probe_report` 傳 `registrationId`、`configVersion`、`probeId`、`status`，只回報固定分類。保留收據，期限前只重送相同結果。收到 `probe_stale` 時重讀設定及目前探測，使用當前版本取得新挑戰。
