#!/usr/bin/env bash
# mkdir -p ~/workspace/tests/whippet/ai-perf-w6
# bash scripts/test/wp-11.sh   # local Docker images, cached Go modules, Node
# WP11_VIDEO=1 NODE_PATH=/absolute/path/to/node_modules bash scripts/test/wp-11.sh
# Video mode needs Playwright with Chromium + ffmpeg. It also runs both search
# mutations. Only the synthetic event monitor WebM survives cleanup.
# Two dispatchers in one process, separate DB pools, simulated Gateway.
# No production UI, model, Worker or release/rollback coverage.
set -euo pipefail
umask 077
cd "$(dirname "$0")/../.."
root="$HOME/workspace/tests/whippet/ai-perf-w6"
[[ "$(realpath "$root")" == "$root" && -d "$root" ]]
[[ "$(docker context inspect --format '{{.Endpoints.docker.Host}}')" == unix://* && -z ${DOCKER_HOST:-} ]]
work=$(mktemp -d "$root/run.XXXXXXXX")
pg=
cleanup() {
  if [[ -n "$pg" ]]; then docker rm -f "$pg" >/dev/null || return 1; fi
  rm -rf -- "$work"
}
trap cleanup EXIT
export TMPDIR="$work" GOCACHE="$work/cache" GOPROXY=off GOTOOLCHAIN=local GOWORK=off GOTELEMETRY=off
mkdir -p "$work"/{services,third_party,deploy/db,docker/postgres}
export WHIPPET_SKILLS_PATH="$PWD/runtimes/worker/skills" WHIPPET_TOOL_REGISTRY_PATH="$PWD/contracts/tools/registry.json"
cp -R services/server "$work/services/"
cp -R third_party/corgi-sdk-go "$work/third_party/"
cp -R deploy/db/seed-local "$work/deploy/db/"
cp scripts/test/wp-11*.cjs "$work/"
cd "$work/services/server"
go test -tags integration -c -o "$work/check" ./internal/server/assembly
cd internal/server/assembly
data="$work/docker/postgres"
password=$(openssl rand -hex 16)
pg=$(docker run --pull never -d -p 127.0.0.1::5432 -e POSTGRES_PASSWORD="$password" \
  --mount "type=bind,src=$data,dst=/var/lib/postgresql/data" postgres:16-alpine)
[[ "$(docker inspect -f '{{range .Mounts}}{{.Type}}:{{.Source}}{{end}}' "$pg")" == "bind:$data" ]]
port=$(docker port "$pg" 5432/tcp)
[[ "$port" == 127.0.0.1:* ]]
for i in {1..30}; do
  docker exec "$pg" pg_isready -h 127.0.0.1 -U postgres >/dev/null && break
  sleep 1
done
# Share the disposable DB network so Flyway never needs a public host port.
export WP11_DB="$pg" PATH="$work:$PATH"
cat > "$work/flyway" <<'WRAPPER'
#!/usr/bin/env bash
set -eu
export FLYWAY_URL="jdbc:postgresql://127.0.0.1:5432/${FLYWAY_URL##*/}"
docker run --pull never --rm --network "container:$WP11_DB" \
  -v "$TMPDIR/services/server/db/migration:/flyway/sql:ro" \
  -v "$TMPDIR/deploy/db/seed-local:/flyway/seed:ro" \
  -e FLYWAY_URL -e FLYWAY_USER -e FLYWAY_PASSWORD flyway/flyway:13.13.0 \
  -locations=filesystem:/flyway/sql,filesystem:/flyway/seed migrate validate
WRAPPER
chmod 700 "$work/flyway"
export TEST_DATABASE_URL="postgres://postgres:$password@$port/postgres?sslmode=disable"
node "$work/wp-11.cjs"
