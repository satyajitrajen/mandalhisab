#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d /tmp/mandal-load.XXXXXXXX)
api=
cleanup(){ [[ -n "$api" ]] && { kill "$api" 2>/dev/null || true; wait "$api" 2>/dev/null || true; }; [[ -f "$tmp/data/postmaster.pid" ]] && pg_ctl -D "$tmp/data" -m fast -w stop >/dev/null; rm -rf "$tmp"; }
trap cleanup EXIT
initdb -D "$tmp/data" -U tester -A trust --no-locale -E UTF8 >/dev/null
pg_ctl -D "$tmp/data" -l "$tmp/pg.log" -o "-h ' ' -k $tmp" -w start >/dev/null
export MANDAL_DATABASE_URL="postgresql://tester@/postgres?host=$tmp&sslmode=disable"
go run ./cmd/migrate; go run ./cmd/import <testdata/identity.json; go build -o "$tmp/api" ./cmd/api
MANDAL_ADDR=127.0.0.1:0 "$tmp/api" >"$tmp/api.log" 2>&1 & api=$!
for i in {1..100}; do addr=$(awk '/listening on 127[.]0[.]0[.]1:/{print $NF;exit}' "$tmp/api.log"); [[ -n "${addr:-}" ]] && break; sleep .05; done
MANDAL_LOAD_BASE="http://$addr" python3 scripts/load-test.py
