#!/bin/sh
# One-click: build (cached) -> isolated stack -> E2E -> teardown. Usage: sh run.sh [--rebuild] [--keep]
cd "$(dirname "$0")" || exit 2
AA_LOCAL="${WHIPPET_AA_LOCAL:-$HOME/workspace/tests/whippet/agent-access}"
export WHIPPET_AA_LOCAL="$AA_LOCAL"
REBUILD=""; KEEP=0
for a in "$@"; do case "$a" in --rebuild) REBUILD="--rebuild";; --keep) KEEP=1;; esac; done
node stack.mjs down >/dev/null 2>&1
node stack.mjs up $REBUILD || { node stack.mjs down; exit 1; }
node e2e.mjs; rc=$?
D=$(node -e "console.log(require(process.argv[1]).dir)" "$AA_LOCAL/state.json")
mkdir -p "$AA_LOCAL/last" && cp "$D/result.json" "$D/fake-model-trace.jsonl" "$AA_LOCAL/last/" 2>/dev/null
[ "$KEEP" = 1 ] || node stack.mjs down
echo "exit=$rc (result: $AA_LOCAL/last/result.json)"
exit $rc
