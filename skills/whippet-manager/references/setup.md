# 安裝與連線

將完整 `skills/whippet-manager` 資料夾複製到 Codex 專案的 `.agents/skills/` 或個人的 `~/.agents/skills/`。保留 `references/`，讓安裝後的 `SKILL.md` 可以讀取本頁。

向 Super Admin 取得本次 Workspace 的主管憑證與完整 MCP Streamable HTTP URL。將 URL 設為 `WHIPPET_MCP_URL`，透過秘密儲存把憑證注入 Codex 啟動環境的 `WHIPPET_SUPERVISOR_TOKEN`。遠端使用 HTTPS，部署採用私有 CA 時請依客戶端設定信任該 CA。

```sh
codex mcp add whippet-manager --url "$WHIPPET_MCP_URL" --bearer-token-env-var WHIPPET_SUPERVISOR_TOKEN
```

若已設定同名連線，先用 `codex mcp get whippet-manager` 核對目標。從同一環境啟動 Codex，使用 `/mcp` 確認連線與工具後，執行 `$whippet-manager` 報到。
