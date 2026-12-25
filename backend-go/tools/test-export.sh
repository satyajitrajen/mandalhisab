#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
umask 077
work=$(mktemp -d /tmp/mandal-export.XXXXXXXX)
trap 'rm -rf -- "$work"' EXIT
php tools/test-export.php "$work"
scripts/test-postgres.sh bash -euo pipefail -c '
    go run ./cmd/migrate
    go run ./cmd/import < "$1/identity.json" | grep -F "\"AlreadyApplied\":false"
    go run ./cmd/import < "$1/repeat.json" | grep -F "\"AlreadyApplied\":true"
' test-import "$work"
