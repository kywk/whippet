#!/bin/sh
# AA-14b deployment drill on the isolated test DB container (whippet-aa-testdb). Creates and drops only its own
# random databases. Usage: IMAGE_TAG=aa14b-clean sh scripts/test/deploy/drill.sh
#  1 empty DB: Flyway migrate + validate (V1 + V2 + V3)   2 server starts, healthy on the right DB
#  3 wrong DB (empty) refused  4 tampered checksum refused (validate fails, server refuses)  5 old-checksum history refused
#  6 stop intake -> snapshot -> restore into a fresh DB -> new server healthy, old server stopped (no dual claim)
set -eu
TAG=${IMAGE_TAG:-aa14b-clean}
PG=${TEST_PG_CONTAINER:-whippet-aa-testdb}
ID=$(openssl rand -hex 4); A=aa14b_a_$ID; B=aa14b_b_$ID; E=aa14b_empty_$ID
HOSTDB=host.docker.internal:25499
ROOT=$(CDPATH= cd "$(dirname "$0")/../../.." && pwd -P)
SQL=$ROOT/services/server/db/migration
pass=0; fail=0
ok() { printf 'PASS %s\n' "$1"; pass=$((pass+1)); }
bad() { printf 'FAIL %s\n' "$1"; fail=$((fail+1)); }
psqlc() { docker exec "$PG" psql -U whippet -d "$1" -tAc "$2"; }
cleanup() { docker rm -f aa14b-srv-$ID aa14b-srv2-$ID >/dev/null 2>&1 || true
  for d in $A $B $E; do docker exec "$PG" psql -U whippet -d postgres -qc "DROP DATABASE IF EXISTS $d WITH (FORCE)" >/dev/null 2>&1 || true; done; }
trap cleanup EXIT HUP INT TERM
for d in $A $B $E; do docker exec "$PG" psql -U whippet -d postgres -qc "CREATE DATABASE $d"; done
flyway() { db=$1; shift; docker run --rm --add-host host.docker.internal:host-gateway -v "$SQL:/flyway/sql:ro" \
  -e FLYWAY_URL=jdbc:postgresql://$HOSTDB/$db -e FLYWAY_USER=whippet -e FLYWAY_PASSWORD=whippet flyway/flyway:13.13.0 "$@"; }
server() { name=$1; db=$2; docker run -d --name "$name" --add-host host.docker.internal:host-gateway \
  -e DATABASE_URL="postgres://whippet:whippet@$HOSTDB/$db?sslmode=disable" -e MANAGER_TOKEN=drill-token \
  whippet-server:$TAG >/dev/null; }
wait_state() { # name want(healthy|exited) seconds
  i=0; while [ $i -lt $3 ]; do
    if [ "$2" = healthy ] && docker exec "$1" /app/whippet-server healthcheck >/dev/null 2>&1; then return 0; fi
    [ "$(docker inspect -f '{{.State.Running}}' "$1")" = false ] && [ "$2" = exited ] && return 0
    [ "$(docker inspect -f '{{.State.Running}}' "$1")" = false ] && [ "$2" = healthy ] && return 1
    sleep 1; i=$((i+1)); done; return 1; }

# 1
flyway $A migrate >/dev/null 2>&1 && flyway $A validate >/dev/null 2>&1 && [ "$(psqlc $A "select string_agg(version, ',' order by installed_rank) from flyway_schema_history where success")" = "1,2,3" ] \
  && ok "1 empty DB migrate+validate, history = V1 + V2 + V3" || bad "1 migrate/validate"
# 2
server aa14b-srv-$ID $A; wait_state aa14b-srv-$ID healthy 40 && ok "2 server healthy on V3 DB" || { bad "2 server healthy"; docker logs aa14b-srv-$ID 2>&1 | tail -3; }
# 3 wrong DB: no schema at all
server aa14b-srv-wrong-$ID $E; if wait_state aa14b-srv-wrong-$ID exited 30; then ok "3 server refuses empty/wrong DB (exit $(docker inspect -f '{{.State.ExitCode}}' aa14b-srv-wrong-$ID))"; else bad "3 wrong DB not refused"; fi
docker logs aa14b-srv-wrong-$ID 2>&1 | tail -2; docker rm -f aa14b-srv-wrong-$ID >/dev/null
# 4 upgrade a populated V1 before checking that V1 tampering is still detected
flyway $B -target=1 migrate >/dev/null 2>&1
psqlc $B "insert into platform_users(id,display_name,site_role) values ('upgrade-probe','upgrade','none')" >/dev/null
flyway $B migrate >/dev/null 2>&1 && flyway $B validate >/dev/null 2>&1 \
  && [ "$(psqlc $B "select count(*) from platform_users where id='upgrade-probe'")" = 1 ] \
  && [ "$(psqlc $B "select count(*) from interactive_policy")" = 0 ] \
  && [ "$(psqlc $B "select count(*) from interactive_approval")" = 0 ] \
  && ok "V1 upgrade preserves users without granting MCP access" || bad "V1 upgrade"
psqlc $B "update flyway_schema_history set checksum=checksum+1 where version='1'" >/dev/null
flyway $B validate >/dev/null 2>&1 && bad "4a flyway validate accepted tampered checksum" || ok "4a flyway validate rejects tampered checksum"
server aa14b-srv-tamper-$ID $B; if wait_state aa14b-srv-tamper-$ID exited 30; then ok "4b server refuses tampered checksum"; else bad "4b server accepted tampered checksum"; fi
docker logs aa14b-srv-tamper-$ID 2>&1 | tail -2; docker rm -f aa14b-srv-tamper-$ID >/dev/null
# 5 old baseline: history lists a different version
psqlc $B "update flyway_schema_history set version='0', checksum=1 where version='1'" >/dev/null
server aa14b-srv-old-$ID $B; if wait_state aa14b-srv-old-$ID exited 30; then ok "5 server refuses old-version history"; else bad "5 old history accepted"; fi
docker rm -f aa14b-srv-old-$ID >/dev/null
# 6 stop intake, snapshot, restore to fresh DB, no dual server
psqlc $A "create table drill_marker(v text); insert into drill_marker values ('before-stop')" >/dev/null
docker stop aa14b-srv-$ID >/dev/null && [ "$(docker inspect -f '{{.State.Running}}' aa14b-srv-$ID)" = false ] && ok "6a old server stopped before restore (intake closed)" || bad "6a stop"
docker exec "$PG" pg_dump -U whippet -d $A -Fc -f /tmp/$A.dump && docker exec "$PG" createdb -U whippet aa14b_r_$ID \
  && docker exec "$PG" pg_restore -U whippet -d aa14b_r_$ID /tmp/$A.dump && docker exec "$PG" rm -f /tmp/$A.dump
flyway aa14b_r_$ID validate >/dev/null 2>&1 && [ "$(psqlc aa14b_r_$ID 'select v from drill_marker')" = before-stop ] \
  && ok "6b snapshot restored into a NEW database and validates (no clean/repair on the original)" || bad "6b restore"
server aa14b-srv2-$ID aa14b_r_$ID; wait_state aa14b-srv2-$ID healthy 40 && ok "6c restored-side server healthy" || bad "6c restored server"
[ "$(docker ps -q --filter name=aa14b-srv-$ID | wc -l | tr -d ' ')" = 0 ] && ok "6d only one server claims work" || bad "6d dual server"
docker exec "$PG" psql -U whippet -d postgres -qc "DROP DATABASE IF EXISTS aa14b_r_$ID WITH (FORCE)" >/dev/null 2>&1 || true
printf '\n%s passed, %s failed\n' $pass $fail; [ $fail = 0 ]
