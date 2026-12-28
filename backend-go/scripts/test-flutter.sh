#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
if [[ -z "${MANDAL_TEST_URL:-}" || "${MANDAL_DATABASE_URL:-}" != "$MANDAL_TEST_URL" ]]; then
  echo "Run with scripts/test-postgres.sh scripts/test-flutter.sh" >&2
  exit 1
fi
go run ./cmd/migrate
go run ./cmd/import <testdata/identity.json
work=$(mktemp -d /tmp/mandal-api.XXXXXXXX)
api=
cleanup() {
 if [[ -n "$api" ]]; then
   kill "$api" 2>/dev/null || true
   wait "$api" || true
 fi
 rm -rf -- "$work"
}
trap cleanup EXIT
go build -o "$work/api" ./cmd/api
MANDAL_ADDR=127.0.0.1:0 "$work/api" 2>"$work/log" &
api=$!
for i in {1..50}; do
 kill -0 "$api"
 MANDAL_ADDR=$(awk '/listening on 127[.]0[.]0[.]1:/{print $NF;exit}' "$work/log")
 if [[ -n "$MANDAL_ADDR" ]]; then break; fi
 sleep 0.1
done
[[ "$MANDAL_ADDR" =~ ^127\.0\.0\.1:[0-9]+$ ]]
curl -fsS --max-time 3 "http://$MANDAL_ADDR/up" >/dev/null
# Optional on-device pass. The PostgreSQL wrapper creates a private cluster.
if [[ "$#" == 1 ]]; then
  device="$1"
  xcrun simctl list devices booted | grep -F "($device) (Booted)" >/dev/null
  psql -X -v ON_ERROR_STOP=1 "$MANDAL_TEST_URL" <<'SQL'
INSERT INTO accounts(id,full_name,username,password_hash)
SELECT 'usr_inactive','Inactive member','inactive',password_hash FROM accounts WHERE id='usr_admin';
INSERT INTO login_identifiers VALUES ('inactive','usr_inactive');
INSERT INTO memberships VALUES ('inactive_member','mnd_one','usr_inactive','ADMIN',false,false);
INSERT INTO accounts(id,full_name,username,password_hash,pin_hash)
SELECT 'usr_super','Supervisor','superadmin',password_hash,pin_hash FROM accounts WHERE id='usr_t';
INSERT INTO accounts(id,full_name,username,password_hash)
SELECT 'usr_member','Regular member','member',password_hash FROM accounts WHERE id='usr_t';
INSERT INTO login_identifiers VALUES ('superadmin','usr_super'),('member','usr_member');
UPDATE accounts SET pin_hash=(SELECT pin_hash FROM accounts WHERE id='usr_t') WHERE id='usr_admin';
INSERT INTO memberships VALUES ('mm_super','mnd_one','usr_super','SUPER_ADMIN',true,true),
 ('mm_member','mnd_one','usr_member','MEMBER',true,true);
INSERT INTO festivals(id,mandal_id,name,year,start_date,end_date,status,locked)
VALUES ('fest_locked','mnd_one','Closed festival','2025','2025-08-01','2025-08-12','COMPLETED',true);
INSERT INTO balances(festival_id) VALUES ('fest_locked');
SQL
  cd ../mobileapp
  flutter test --no-pub --reporter expanded -d "$device" \
    --dart-define=API_BASE_URL="http://$MANDAL_ADDR/api/v2" \
    '--dart-define=TEST_PASS=TestPass!234' --dart-define=TEST_PIN=1234 --dart-define=TEST_ACCESS_CASES=true \
    integration_test/v2_cash_test.dart
  # Independently verify that the UI actions and rejected attempts agree
  # with persisted records. The imported festival must still have no ledger.
  totals=$(psql -XAt -v ON_ERROR_STOP=1 "$MANDAL_TEST_URL" <<'SQL'
SELECT receipt_count, collection_paise, paid_expenses_paise, closing_paise,
       collector_cash, treasurer_cash, bank, upi,
       (SELECT count(*) FROM ledger l WHERE l.festival_id=f.id),
       (SELECT count(*) FROM cash_handovers h WHERE h.festival_id=f.id AND state='REJECTED'),
       (SELECT count(*) FROM cash_handovers h WHERE h.festival_id=f.id AND state='ACCEPTED'),
       (SELECT count(*) FROM cash_handovers h WHERE h.festival_id=f.id AND state='PENDING'),
       (SELECT count(*) FROM balances WHERE festival_id='fest_one')
FROM festival_totals JOIN balances USING (festival_id) JOIN festivals f ON f.id=festival_id WHERE f.name LIKE 'Simulator %';
SQL
)
  echo "Persisted cash cycle in paise: $totals"
  [[ "$totals" == '1|50000|12000|38000|0|38000|0|0|3|1|1|0|0' ]]
  cycles=$(psql -XAt -v ON_ERROR_STOP=1 "$MANDAL_TEST_URL" <<'SQL'
SELECT count(*) FROM festival_totals t JOIN balances b USING(festival_id)
JOIN festivals f ON f.id=t.festival_id
WHERE f.name LIKE 'Role %' AND receipt_count=1 AND collection_paise=1000
AND paid_expenses_paise=300 AND closing_paise=700 AND collector_cash=200
AND treasurer_cash=500 AND bank=0 AND upi=0
AND (SELECT count(*) FROM ledger l WHERE l.festival_id=f.id)=3
AND (SELECT count(*) FROM cash_handovers h WHERE h.festival_id=f.id AND state='REJECTED')=1
AND (SELECT count(*) FROM cash_handovers h WHERE h.festival_id=f.id AND state='ACCEPTED')=1
AND NOT EXISTS (SELECT 1 FROM cash_handovers WHERE state='PENDING');
SQL
)
  echo "Reconciled manager cycles: $cycles"
  [[ "$cycles" == 3 ]]
  exit
fi
cd ../mobileapp
V2_SMOKE_PASSWORD='TestPass!234' flutter test --no-pub --reporter expanded --dart-define=API_BASE_URL="http://$MANDAL_ADDR/api/v2" test/v2/live_api_test.dart
