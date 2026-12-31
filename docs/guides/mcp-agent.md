# MCP Agent 接入

[English](../en/guides/mcp-agent.md) | 繁體中文

由 Workspace 管理員核發限該 Workspace 的 Agent Token。將 Server 的 MCP URL 與 Token 設在客戶端，連線後以 tools/list 核對可用能力。[客戶端設定](../../skills/whippet-worker/references/setup.md)

互動模式先取得瀏覽器租約，結束後釋放。接單模式以 task_claim 取得任務與 attempt，保持租約並透過 task_submit 提交候選。跨 Workspace 或 Token 操作會遭拒；驗證成功後由使用者確認發佈。[Whippet 契約](../../contracts/whippet-v1.md)
