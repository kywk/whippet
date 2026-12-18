#!/bin/sh
# AA-15: re-run the reusable acceptance chain at the current SHA (isolated DB 25499 only).
# Usage: GO=/opt/homebrew/bin/go IMAGE_TAG=aa15-clean sh acceptance.sh [--rebuild]
# 1) run.sh (T01/T03/T04/T06 basics, E2 isolation, E3 revoke, F1 zero-Corgi)  2) bridge-run.sh (T06/T07/T08/P1-P11, one REAL Claude Code call in P10)
# 3) deploy drill (T01/T16 DB side)  4) targeted integration tests (T10 cross-stack, delegated publish / Plan batch gate, Corgi fixtures)
cd "$(dirname "$0")" || exit 2
root=$(cd ../../.. && pwd); TAG=${IMAGE_TAG:-aa15-clean}; rc=0
export TEST_DATABASE_URL='postgres://whippet:whippet@127.0.0.1:25499/whippet_test?sslmode=disable'
[ -d "$root/runtimes/worker/node_modules" ] || npm ci --prefix "$root/runtimes/worker" --ignore-scripts --no-audit --no-fund || exit 1
sh run.sh "$@" || rc=1
sh bridge-run.sh || rc=1
docker build -q -t whippet-server:$TAG -f "$root/services/server/Dockerfile" "$root" >/dev/null || rc=1
IMAGE_TAG=$TAG sh ../deploy/drill.sh || rc=1
(cd "$root/services/server" && go test -tags=integration -count=1 ./internal/server/assembly -run 'TestPlanBatch|TestT10|Delegated|Bundle|Harness' && go test -tags=integration -count=1 ./internal/corgi/...) || rc=1
echo "acceptance exit=$rc"; exit $rc
