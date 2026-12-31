# Connect an MCP agent

English | [繁體中文](../../guides/mcp-agent.md)

A Workspace administrator issues an Agent Token limited to that Workspace. Set the MCP URL of the Server and the Token in your client. After connecting, check the available tools with tools/list. [Client setup](../skills/whippet-worker/references/setup.md)

In interactive mode, first get a browser lease and release it at the end. To take tasks, use task_claim to get a task and attempt, keep the lease, and submit a candidate with task_submit. Operations in another Workspace or with another Token are rejected. After validation passes, a user confirms publishing. [Whippet contract](../contracts/whippet-v1.md)
