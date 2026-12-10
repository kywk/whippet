#!/bin/sh
set -eu
cd "$(dirname "$0")/../../deploy"
compose() { docker compose --profile local -f compose.server.yml "$@"; }
compose stop server
compose up -d --wait postgres
compose run --rm -e FLYWAY_CLEAN_DISABLED=false migrate clean
compose up -d --force-recreate migrate seed-local server
