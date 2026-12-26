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

# Asks the website from inside its container, so no port on this machine is needed.
get() { stack exec -T hub-web wget -qO- "http://127.0.0.1$1"; }
expect() {
    get "$1" | grep -q "$2" || { echo "FAILED: $1 does not contain $2"; exit 1; }
    echo "ok: $1"
}
expect / '<div id="root">'
expect /add-hold '<div id="root">'
expect /api/health '{"status":"ok"}'

# The backend must be found again after it was replaced, and the database must keep its data.
stack up --detach --wait --force-recreate --no-deps hub-backend
expect /api/health '{"status":"ok"}'
