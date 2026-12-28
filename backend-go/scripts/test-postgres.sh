#!/usr/bin/env bash
# Always use an isolated, short-lived cluster. Never read the user's application database.
set -euo pipefail
cd "$(dirname "$0")/.."
# PostgreSQL on macOS refuses to start without a valid locale.
export LC_ALL="${LC_ALL:-en_US.UTF-8}"
tmp=$(mktemp -d /tmp/mandal-test.XXXXXXXX)
cleanup() {
  if [[ -f "$tmp/data/postmaster.pid" ]]; then
    pg_ctl -D "$tmp/data" -m fast -w stop >/dev/null
  fi
  rm -rf -- "$tmp"
}
trap cleanup EXIT
initdb -D "$tmp/data" -U tester -A trust --no-locale -E UTF8 >/dev/null
pg_ctl -D "$tmp/data" -l "$tmp/log" -o "-h '' -k $tmp" -w start >/dev/null
export MANDAL_TEST_URL="postgresql://tester@/postgres?host=$tmp&sslmode=disable"
export MANDAL_DATABASE_URL="$MANDAL_TEST_URL"
if [[ $# == 0 ]]; then
  go test -count=1 ./...
else
  "$@"
fi
