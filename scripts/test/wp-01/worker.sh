#!/bin/bash
set -euo pipefail
export TMPDIR="$HOME/workspace/tests/whippet/ai-perf-w0"
test "$(realpath "$TMPDIR")" = "$TMPDIR"
root=$(pwd)
dir=$(mktemp -d "$TMPDIR/worker.XXXXXXXX")
trap 'rm -rf "$dir"' EXIT
mkdir "$dir/runtimes"
cp -R runtimes/worker "$dir/runtimes/"
cp -R contracts "$dir/"
cd "$dir/runtimes/worker"
export npm_config_cache="$dir/cache"
# Seed only locked tarballs from the read-only local cache.
python3 -B - <<'PY'
import base64, json, os, pathlib, shutil
for package in json.load(open("package-lock.json"))["packages"].values():
    if "integrity" not in package:
        continue
    alg, digest = package["integrity"].split("-", 1)
    h = base64.b64decode(digest).hex()
    path = pathlib.Path("_cacache/content-v2") / alg / h[:2] / h[2:4] / h[4:]
    target = pathlib.Path(os.environ["npm_config_cache"]) / path
    target.parent.mkdir(parents=True, exist_ok=True)
    shutil.copyfile(pathlib.Path.home() / ".npm" / path, target)
PY
npm ci --offline --ignore-scripts --no-audit --no-fund >&2
npm run build >&2
node --test dist/author/managed-route.test.js >&2
sed '/^test(/,$d' dist/author/managed-route.test.js > dist/author/seed.js
echo 'export { managedTask };' >> dist/author/seed.js
node "$root/scripts/test/wp-01/worker.mjs"
