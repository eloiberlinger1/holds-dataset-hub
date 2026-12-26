#!/bin/sh
# Builds and starts docker-compose.prod.yml under its own project name, checks it, and removes it again.
set -eu
cd "$(dirname "$0")/.."

export POSTGRES_PASSWORD="test-$$"
stack() { docker compose -p holds-hub-check -f docker-compose.prod.yml "$@"; }
cleanup() {
    status=$?
    [ "$status" -eq 0 ] || stack logs --tail 50
    stack down -v --rmi local >/dev/null 2>&1
    exit "$status"
}
trap cleanup EXIT

stack up --build --detach --wait --wait-timeout 180

# Asks the website from inside its container, so no port on this machine is needed. nginx may use the old
# address of a replaced backend for up to 10 seconds, so it tries for 20.
expect() {
    for _ in $(seq 20); do
        if stack exec -T hub-web wget -qO- "http://127.0.0.1$1" 2>/dev/null | grep -q "$2"; then
            echo "ok: $1"
            return
        fi
        sleep 1
    done
    echo "FAILED: $1 does not contain $2"
    exit 1
}
sql() { stack exec -T hub-db psql -U hub -d hub -qtA -v ON_ERROR_STOP=1 -c "$1"; }

expect / '<div id="root">'
expect /add-hold '<div id="root">'
expect /api/health '{"status":"ok"}'

# A new release replaces the containers. The data must survive, and nginx must find the new backend.
sql "INSERT INTO manufacturer (name) VALUES ('Kept after a release')"
stack up --detach --wait --wait-timeout 60 --force-recreate hub-db hub-backend
[ "$(sql "SELECT count(*) FROM manufacturer WHERE name = 'Kept after a release'")" = 1 ] || {
    echo "FAILED: the database lost its data"
    exit 1
}
echo "ok: data kept"
expect /api/health '{"status":"ok"}'
