#!/bin/sh
# One-click: build (cached) -> isolated stack -> E2E -> teardown. Usage: sh run.sh [--rebuild] [--keep]
cd "$(dirname "$0")" || exit 2
REBUILD=""; KEEP=0
for a in "$@"; do case "$a" in --rebuild) REBUILD="--rebuild";; --keep) KEEP=1;; esac; done
node stack.mjs down >/dev/null 2>&1
node stack.mjs up $REBUILD || { node stack.mjs down; exit 1; }
node e2e.mjs; rc=$?
D=$(node -e "console.log(require('./.local/state.json').dir)")
mkdir -p .local/last && cp "$D/result.json" "$D/fake-model-trace.jsonl" .local/last/ 2>/dev/null
[ "$KEEP" = 1 ] || node stack.mjs down
echo "exit=$rc (result: scripts/test/agent-access/.local/last/result.json)"
exit $rc
