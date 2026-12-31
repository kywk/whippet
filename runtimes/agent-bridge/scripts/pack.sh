#!/bin/sh
# Package the resident Bridge for an Agent host: <out>/whippet-agent-bridge-<rev>.tar.gz
# Layout inside the archive keeps the relative path the Bridge imports from:
#   runtimes/worker/{dist,node_modules(prod),package.json,skills}  runtimes/agent-bridge/{dist,package.json}
# Run from a clean checkout; needs Node >=22.12 and npm. No sibling directories or credentials are read.
set -eu
here=$(CDPATH= cd "$(dirname "$0")/.." && pwd -P)
repo=$(CDPATH= cd "$here/../.." && pwd -P)
out=${1:-$repo/runtimes/agent-bridge/.pack}
rev=$(git -C "$repo" rev-parse --short=12 HEAD 2>/dev/null || echo unknown)
node -e 'const [a,b]=process.versions.node.split(".").map(Number); if(a<22||(a===22&&b<12)){console.error("Node >=22.12 required");process.exit(1)}'

npm ci --prefix "$repo/runtimes/worker" --ignore-scripts --no-audit --no-fund
npm run build --prefix "$here"
npm test --prefix "$here"

stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT HUP INT TERM
mkdir -p "$stage/runtimes/worker" "$stage/runtimes/agent-bridge"
cp -R "$repo/runtimes/worker/dist" "$repo/runtimes/worker/skills" "$repo/runtimes/worker/package.json" "$repo/runtimes/worker/package-lock.json" "$stage/runtimes/worker/"
cp -R "$here/dist" "$here/package.json" "$stage/runtimes/agent-bridge/"
cp "$here/README.md" "$here/README.zh-TW.md" "$repo/LICENSE" "$repo/NOTICE" "$stage/runtimes/agent-bridge/"
(cd "$stage/runtimes/worker" && npm ci --omit=dev --ignore-scripts --no-audit --no-fund)
mkdir -p "$out"
# Test files are not shipped.
find "$stage" -name '*.test.js' -o -name '*.test.d.ts' | xargs rm -f
tar -C "$stage" -czf "$out/whippet-agent-bridge-$rev.tar.gz" runtimes
(cd "$out" && shasum -a 256 "whippet-agent-bridge-$rev.tar.gz" | tee "whippet-agent-bridge-$rev.tar.gz.sha256")
