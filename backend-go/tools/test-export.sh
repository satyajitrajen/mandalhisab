#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
umask 077
work=$(mktemp -d /tmp/mandal-export.XXXXXXXX)
trap 'rm -rf -- "$work"' EXIT
php tools/test-export.php "$work"
scripts/test-postgres.sh bash -euo pipefail -c '
    go run ./cmd/migrate
    first=$(go run ./cmd/import < "$1/identity.json")
    grep -F "\"AlreadyApplied\":false" <<< "$first"
    # f1 starts below zero. f2 and f3 match their old balances.
    grep -F "\"Reconciled\":2" <<< "$first" | grep -F "\"Festival\":\"f1\""
    grep -F "\"SelfHandoversClosed\":1" <<< "$first" >/dev/null
    go run ./cmd/import < "$1/repeat.json" | grep -F "\"AlreadyApplied\":true"
' test-import "$work"
