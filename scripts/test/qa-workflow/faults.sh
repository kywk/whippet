#!/bin/sh
set -eu
cd "$(dirname "$0")"
umask 077
QA_LOCAL="${WHIPPET_QA_LOCAL:-$HOME/workspace/tests/whippet/qa-workflow}"
mkdir -p "$QA_LOCAL"
out=$(mktemp -d "$QA_LOCAL/faults-XXXXXX")
echo "$out"
{
  git rev-parse HEAD
  TZ=Asia/Taipei date '+%FT%T%z'
  echo 'W1-06 local fixture / live BLOCKED'
  go -C ../../../services/manager version
  go -C ../../../services/server version
} > "$out/environment.txt"
run() {
  module="$PWD/../../../services/$1"
  overlay="$out/$3.json"
  node -e 'const {resolve}=require("node:path"); console.log(JSON.stringify({Replace:{[resolve(process.argv[1],"w106_test.go")]:resolve(process.argv[2])}}))' \
    "$module/internal/$2" "$3_test.go" > "$overlay"
  go -C "$module" test -vet=off -overlay="$overlay" -race -count=1 -timeout=30s -v -run "^TestW106$3$" "./internal/$2" > "$out/$3.log" 2>&1 || status=1
  cat "$out/$3.log"
  grep -q "^--- PASS: TestW106$3 " "$out/$3.log" || status=1
}
status=0
run manager manager E11
run server agentgateway E12
exit "$status"
