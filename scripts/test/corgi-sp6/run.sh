#!/usr/bin/env bash
# AA-04 SP6 fixture。CORGI_SRC 指向已簽出且 SHA 已核對的 Corgi 原始碼；不提交個人路徑。
# 以暫存 -modfile 注入 replace，不動本目錄 go.mod，也不改 services/server/go.mod。
set -euo pipefail
: "${CORGI_SRC:?set CORGI_SRC to the Corgi checkout}"
GO="${GO:-/opt/homebrew/bin/go}"
here="$(cd "$(dirname "$0")" && pwd)"
tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
echo "corgi HEAD: $(git -C "$CORGI_SRC" rev-parse HEAD)"
cp "$here/go.mod" "$tmp/go.mod"
printf '\nreplace github.com/whippet/corgi/sdks/go => %s/sdks/go\n' "$CORGI_SRC" >> "$tmp/go.mod"
cp "$CORGI_SRC/sdks/go/go.sum" "$tmp/go.sum"
cd "$here"
GOFLAGS=-mod=mod GOPROXY="${GOPROXY:-off}" "$GO" mod tidy -modfile="$tmp/go.mod" >/dev/null
WHIPPET_ROOT="$(cd "$here/../../.." && pwd)" "$GO" test -modfile="$tmp/go.mod" -count=1 -v "$@" ./...
