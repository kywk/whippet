# Agent Access integration E2E, batch 1 (QA W1)

English | [繁體中文](README.zh-TW.md)

**Simulated model, real everything else.** The chat model is `fake-model.mjs` (OpenAI-compatible Responses and Chat Completions with tool calls, scripted by `brain.mjs`). The Server, PostgreSQL, Flyway V1, Web bundle, Manager (`WHIPPET_MANAGED_AUTHOR=true`), Worker image (`aa-qa-worker:w1`, built from this branch), Playwright and the demo shop fixture (`scripts/test/qa-workflow/site.mjs`, two new containers: the right price for E01 and a wrong price on purpose for E10) are real. No Corgi or AgentGateway variables are set.

## Run with one command
```sh
sh scripts/test/agent-access/run.sh            # build (cached) → start the stack → run E2E → clean up
sh scripts/test/agent-access/run.sh --keep     # keep the stack for manual checks (Web: webOrigin in $WHIPPET_AA_LOCAL/state.json, default ~/workspace/tests/whippet/agent-access/state.json)
sh scripts/test/agent-access/run.sh --rebuild  # rebuild the server, manager, web and worker images
```
Results: `$WHIPPET_AA_LOCAL/last/result.json` (ok, kind and Run ID of each step) and `$WHIPPET_AA_LOCAL/last/fake-model-trace.jsonl` (every request to the model). It takes about 2 to 3 minutes. State and output are stored outside the repo in `~/workspace/tests/whippet/agent-access/` by default. Do not write them to the project directory.

## Requirements
Docker (OrbStack), Node 22, Go (`GO=/opt/homebrew/bin/go` can override it), openssl and `whippet-aa-testdb` (127.0.0.1:25499, username and password whippet). Each run creates a new database `aa_qa_w1_<id>` in it, drops only that database at the end, and does not touch other databases or containers. The users are isolated fixtures (`aa-super`, `aa-a-admin/qa`, `aa-b-admin/qa`) and do not depend on dev-*.

## Files
`stack.mjs` starts and stops the stack (self-signed CA, Server HTTPS, Manager and `web-proxy.mjs` for the browser). `e2e.mjs` and `e2e-flow.mjs` contain the flow, `fake-model.mjs` and `brain.mjs` simulate the model, and `shop-relay.mjs` forwards to the demo shop containers.

## Clean up after an interruption
```sh
node scripts/test/agent-access/stack.mjs down   # stop the processes, remove its own shop and Worker containers, and drop its own database
```
The `WORKER` image `aa-qa-worker:w1` and the state directory (default `~/workspace/tests/whippet/agent-access/`) stay as a cache. Remove them with `docker rmi aa-qa-worker:w1; rm -rf ~/workspace/tests/whippet/agent-access`.

## Flow
A sources, probes, grants and assignment → B interview and proposal confirmation → C authoring and validation (passing and failed assertion) → D a failed version cannot be published, a passing one is published by a person, published Run (zero model requests) → E capacity 1 with cancel and release, isolation of workspace B, revoked access → F zero Corgi and no key records in the Worker. `QA_W1_WORKAROUND=d1` is an outdated D1 placeholder and is no longer needed after the fix.
