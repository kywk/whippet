# Whippet MCP setup

English | [繁體中文](../../../../../skills/whippet-worker/references/setup.md)

## Add an external AI Worker

With Node.js 22.20 or later, run the command below in the project directory where you use your agent. If the CLI shows a list of clients, choose your agent. The command installs `whippet-worker` from GitHub, so the environment needs read access to `kywk/whippet`.

```sh
npx skills add kywk/whippet --skill whippet-worker
```

Use `--agent` to name a client, for example `--agent cursor`. `--agent '*'` installs it for every client supported by the `skills` CLI. By default it is installed only in the current project. Add `--global` to use it across projects. [skills CLI commands and supported agents](https://github.com/vercel-labs/skills/blob/main/docs/commands.md#skills-add)

If you have the source on your machine, replace `kywk/whippet` with its path, for example `npx skills add /path/to/whippet --skill whippet-worker`. After installing, run `npx skills list` to confirm it in the current project, then open a new agent session.

## Get the details from your administrator

1. The full MCP URL. A regular deployment uses `/mcp`. With a reverse proxy prefix, use the full path, for example `/whippet/mcp`. Remote connections use HTTPS. If the deployment uses a private CA, set your client to trust the CA from your administrator.
2. A Super Admin creates a dedicated Agent Token in the external Agent access section of the target Workspace. The plain text is shown only once. From your secret storage, put it in `WHIPPET_AGENT_TOKEN` in the environment of the process that starts the client. The settings file only contains the variable name, and the credential stays in secret storage.
3. A Workspace administrator assigns an external agent to QA authoring in the Agent sources and role assignment section, and confirms that MCP tasks are open for this workspace. This applies to Runs created afterwards. A user with permission then creates an external author task in Whippet. Browser tools need a confirmed test scope in that Workspace.

## Set up the MCP client

Set `WHIPPET_MCP_URL` to the full URL from your administrator. Start the client and the connection check with the same environment variables. Whippet uses MCP Streamable HTTP with `Authorization: Bearer` and the Workspace Agent Token. Choose one of the setups below.

In Bash or Zsh you can set them temporarily as follows. Replace the example URL with your endpoint and enter the Token when asked. The input is not shown.

```sh
export WHIPPET_MCP_URL='https://whippet.example/whippet/mcp'
printf 'Workspace Agent Token: '
read -rs WHIPPET_AGENT_TOKEN
printf '\n'
export WHIPPET_AGENT_TOKEN
```

### Codex

```sh
codex mcp add whippet-worker --url "$WHIPPET_MCP_URL" --bearer-token-env-var WHIPPET_AGENT_TOKEN
```

Open a new Codex session from the same environment and use `/mcp` to see the tools. If an entry with this name exists, check `codex mcp get whippet-worker` first, then update your settings as needed. [Codex MCP documentation](https://developers.openai.com/codex/mcp)

### Claude Code

Merge the entry below into `.mcp.json` in your work directory and keep `${…}` for Claude Code to expand. Open a new session, trust the MCP settings of this project when asked, and use `/mcp` to see the connection. [Claude Code MCP documentation](https://code.claude.com/docs/en/mcp#environment-variable-expansion-in-mcpjson)

```json
{
  "mcpServers": {
    "whippet-worker": {
      "type": "http",
      "url": "${WHIPPET_MCP_URL}",
      "headers": { "Authorization": "Bearer ${WHIPPET_AGENT_TOKEN}" }
    }
  }
}
```

### OpenCode v2

Merge the entry below into `opencode.json` or `opencode.jsonc`. Make sure the OpenCode background service also has both environment variables, then run `opencode mcp list` from the project directory. If the list is empty at the first start, wait until the service is ready and check again. `codemode: false` shows the task tools directly. [OpenCode MCP documentation](https://opencode.ai/docs/mcp-servers/)

```json
{
  "mcp": {
    "servers": {
      "whippet-worker": {
        "type": "remote",
        "url": "{env:WHIPPET_MCP_URL}",
        "headers": { "Authorization": "Bearer {env:WHIPPET_AGENT_TOKEN}" },
        "oauth": false,
        "codemode": false
      }
    }
  }
}
```

For other clients, use the full URL, Streamable HTTP and a Bearer header from your secret storage, and confirm that the client can call tools and read resources. [MCP Streamable HTTP specification](https://modelcontextprotocol.io/specification/2025-11-25/basic/transports)

## Check the connection and take tasks

Run from the directory with `SKILL.md` of the installed Skill (Node.js 22 or later). With a private CA, set `NODE_EXTRA_CA_CERTS` to the path of the trusted PEM file before starting Node.js.

```sh
node scripts/mcp.mjs check
```

`ready` means that MCP was initialized with the Agent Token and the four task tools and Skill resources were found. This check only lists tools and resources. For HTTP 401, check the Token and the environment of the process. For 403, ask your administrator to check the Origin or access settings. For 429, wait for `Retry-After`. If it returns HTTP 503 `MCP is disabled`, the deployment administrator must set a separate `WHIPPET_ADMIN_TOKEN` to turn on MCP and Web admin authentication, then a Super Admin creates a Workspace Agent Token.

Then tell your agent "Use `whippet-worker` to take one external authoring task from the configured Workspace." The agent claims tasks itself, one at a time. The Whippet Manager and Workers provide browser actions and formal Playwright validation.

### Check the task Skill

Use MCP `resources/read` to get `contextBundle.skillUri` and `contextBundle.externalReferenceUri`, and calculate the SHA-256 of the raw `text` of each resource. If your client only offers tools or formatted resource content, run the command below from the Skill directory. Replace both URIs and hashes with the values from the current claim, then use the verified Markdown.

```sh
node scripts/mcp.mjs read-skill "$SKILL_URI" "$SKILL_SHA256" \
  "$EXTERNAL_REFERENCE_URI" "$EXTERNAL_REFERENCE_SHA256"
```

To keep heartbeats automatically with Vercel or Pi, handle `test-author` tasks of normal Tests and save submissions that can be sent again, use the Whippet [reference MCP Worker](https://github.com/kywk/whippet/blob/main/runtimes/agent-bridge/README.md). Use the reference Worker only in a Workspace dedicated to normal Tests, because the queue may also contain tasks for other Skills.
