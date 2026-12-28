# Offline Laravel export

Run from `backend-go` with PHP CLI 8.2+ and the matching PDO driver. The
exporter reads a **separate, protected restore** of the Laravel schema. It
does not load Laravel, Composer, or any environment file. Never point it at a
running application database. Only the operator can verify the copy's origin
and isolation.

Use a private directory outside the repository on encrypted storage. The new
JSON file contains personal data and existing bcrypt password and PIN hashes.
Keep it out of logs, source control and shared directories. The exporter
requires an absolute output path, uses exclusive creation with mode 0600 and
prints no data on success. Discard any partial file after interruption.
Choose a non-sensitive source key unique to this export (1–128 ASCII letters,
digits, dots, underscores or hyphens). Retain the exact bytes for a retry.
The importer rejects a changed snapshot under the same key.

## SQLite

Use a closed, standalone backup in rollback journal mode with no WAL, shared
memory or journal sidecars. The input must be a regular file with all write
bits removed. Even a checkpointed WAL-mode copy without sidecars is rejected
before SQLite opens it, because a read-only connection can create sidecars.
The exporter opens accepted files read-only, sets query-only mode and starts
a read transaction. Timestamps must be in `YYYY-MM-DD HH:MM:SS` format.

```sh
php tools/export-identity.php --offline-copy \
  'sqlite:/private/restore/identity.sqlite' rehearsal-01 /private/restore/identity.json Asia/Kolkata
```

## MySQL

Use an isolated local InnoDB restore with its own Unix socket. Provision the
dedicated account `mandal_export` with SELECT access only to the tables named in `QUERIES`
 on this restore. Supply the password on one line via redirected stdin
from a protected file or secret provider. Hostnames, TCP ports, additional
DSN options and interactive password input are rejected. The exporter sets
the connection time zone you give it and starts a read-only, repeatable-read
consistent snapshot. It does not change server settings.

```sh
php tools/export-identity.php --offline-copy \
  'mysql:unix_socket=/private/restore/mysql.sock;dbname=mandal_copy' \
  rehearsal-02 /private/restore/mysql.json Asia/Kolkata +00:00 < /private/restore/reader-password
```

MariaDB dumps restore into this MySQL unchanged when they use a `utf8mb4_0900`
or `utf8mb4_bin` collation, as the live server's do.

## Bank account numbers

Laravel encrypts bank account numbers with the live server's `APP_KEY`. Put that
value in `MANDAL_EXPORT_APP_KEY` for the export. The key in a local `.env` may
be a different one. The export stops at `bank_accounts` if the key is missing or
wrong. The JSON file then holds the plain account numbers.

## Time zones

Laravel stores local wall-clock text without a zone. The export needs two facts:

- The fifth argument is the live server's `APP_TIMEZONE`, for example `Asia/Kolkata`.
- For MySQL, the last argument is the zone of Laravel's own database sessions,
  as an offset. On the live server run `SELECT @@session.time_zone, @@system_time_zone;`.
  `SYSTEM` with `UTC` means `+00:00`.

Then compare one known payment or receipt with the app before the final import.

## Import

Set `MANDAL_DATABASE_URL` for an empty PostgreSQL database. To carry over
bills, signatures and logos, copy Laravel's `storage/app` folder and name the
copy in `MANDAL_IMPORT_FILES`. Then run:

```sh
go run ./cmd/migrate
go run ./cmd/import < /private/restore/identity.json
```

The importer rebuilds each festival's ledger from its receipts, expenses,
handovers, other income and transfers. It compares the result with the balance
Laravel stored, to the paisa:

- **Equal:** the festival is open for new entries. Its opening balance, which
  Laravel left out of every balance, is added to the treasurer's cash.
- **Different:** the festival is listed under `Unreconciled` with both sets of
  amounts in paise (collectors, treasurer, bank, UPI). Its records can be read
  and exported. Totals, new entries and signing answer `NOT_RECONCILED`.
  Correct the restored copy, then import it again into an empty database.

Laravel let people hand cash to themselves. A pending one never moved money. It
is imported as rejected and counted under `SelfHandoversClosed`.

The report also counts bills and images that were missing or not accepted.

## Scope and limits

- The export includes accounts, mandals, members, areas, festivals, receipt
  books, donations, expenses, handovers, other income, bank accounts,
  transfers, stored balances, final hisab signatures, registration payments
  and scheduled account deletions. Deleted records and inactive memberships
  are kept. It requires the yearly registration and soft-delete migrations.
- It also requires Laravel's `2026_12_28_000001_add_managed_login_to_mandal_members`
  migration, which records whether a mandal created each member's login. Only
  those logins can be reset by the mandal's administrators. If the live server
  did not have it when the copy was taken, run that one migration on the copy.
  Without it the export stops at `mandal_members`, and the importer refuses a
  file that leaves the answer out.
- Not exported: typed bank balances, money trail text, handover notes and
  photos, old notifications, devices, sign-in sessions, website deletion
  requests and stored report PDFs. Everyone signs in again after the move.
- Registration and festival dates must be valid calendar dates in
  `YYYY-MM-DD` or Laravel's SQLite `YYYY-MM-DD 00:00:00` form. The exporter
  emits `YYYY-MM-DD` without timezone conversion. Only registration may be null.
- A missing `final_hisab_audits` row means unlocked. An existing row must
  contain 0 or 1. Signatures of a locked festival are kept only when two
  different people signed. Otherwise it stays locked and is counted under
  `LockedWithoutSignatures`.
- Registration payments include Razorpay order and payment IDs and App Store
  transaction IDs. Paid and refunded rows keep their state. The import does not
  change any paid-through date. Payments from before yearly registration keep
  an empty period.
- Laravel can mark an order `FAILED` although the payer was charged. `CREATED`
  and `FAILED` orders are imported as `UNCONFIRMED`. Go asks Razorpay about
  them the next time an administrator opens a payment, credits a captured one
  and never offers the old order again. Use the same Razorpay account in Go.
- Each App Store subscription is linked to its mandal, so renewals continue
  without anyone opening the app. The import stops if one subscription paid
  for two mandals.
- Soft-deleted payments are exported but not imported. The report counts them
  as `DeletedPayments`, and unresolved orders as `UnconfirmedPayments`.
- Hashes must be bcrypt with cost 04–16. Decimal fields are text in the JSON.
  SQLite's numeric storage may have already lost precision. Verify money
  against the original MySQL DECIMAL values before relying on it.
- This milestone builds the snapshot in memory. Use a bounded rehearsal
  dataset. On 27 December 2026 a copy of the live database exported and imported,
  with placeholder bank account numbers and without its files. On failure, inspect the indicated stage and row on
  the protected copy. Do not print sensitive rows to diagnose it.

## Repeatable test

```sh
bash tools/test-export.sh
```

Requires PHP with PDO SQLite, Go and PostgreSQL's `initdb` and `pg_ctl` on
PATH. The test creates synthetic SQLite data in a private temporary directory,
checks values, file protections, negative cases and deterministic output, then
uses `scripts/test-postgres.sh` to migrate a fresh local cluster and import
twice. The second import must report `AlreadyApplied`. Both temporary
directories are removed on exit.

To inspect only synthetic output without PostgreSQL, run
`work=$(mktemp -d)` followed by `php tools/test-export.php "$work"`.
The generated `$work/identity.json` is suitable for `cmd/import`.
