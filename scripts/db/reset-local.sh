#!/bin/sh
set -eu
cd "$(dirname "$0")/../../deploy"
compose() {
  docker compose --env-file .env -f compose.server.yml -f compose.server.local.yml --profile local "$@"
}
compose stop web server
compose up -d --no-build --wait postgres
compose run --rm --no-deps -e FLYWAY_CLEAN_DISABLED=false migrate clean
compose up -d --no-build --wait --force-recreate migrate seed-local server web
