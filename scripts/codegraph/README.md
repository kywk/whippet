# CodeGraph index

English | [繁體中文](README.zh-TW.md)

[CodeGraph](https://github.com/colbymchenry/codegraph) builds a knowledge graph of the code on your machine, so agents can use one query instead of a grep and Read loop. The index stays in `.codegraph/` and is not committed to Git.

## Install

```sh
# 1. Install the CLI (needs Node.js, or use the official install.sh)
npm install -g @colbymchenry/codegraph

# 2. Set up the MCP server for your agent. --init also creates the index of this project
codegraph install --yes --init
```

If your agent is already set up, only create the index of this project:

```sh
codegraph init --local-only --yes
```

## Git hook

```sh
sh scripts/codegraph/install-hooks.sh
```

After installation, `core.hooksPath` points to the versioned `.githooks/`. `post-commit` only acts on the `main` branch:

1. It rebuilds the full index in the background with `scripts/codegraph/reindex.sh` and does not block the commit.
2. Concurrent triggers are merged into at most one extra rebuild, so a series of commits does not pile up rebuilds.
3. The log is `.codegraph/reindex.log`. Hook startup errors are in `.codegraph/hook.log`.

The CodeGraph background service still updates the index when files change. This hook adds a full rebuild after each commit on `main`, so that the index matches the commit.

## Verify

```sh
codegraph status
tail -n 20 .codegraph/reindex.log
```

## Remove

```sh
git config --unset core.hooksPath   # removes only the hook setting
codegraph uninit                    # removes the index of this project
```
