# Offline identity export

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
a read transaction. Use UTC deletion timestamps in `YYYY-MM-DD HH:MM:SS` format.

```sh
php tools/export-identity.php --offline-copy \
  'sqlite:/private/restore/identity.sqlite' rehearsal-01 /private/restore/identity.json
```

## MySQL

Use an isolated local InnoDB restore with its own Unix socket. Provision the
dedicated account `mandal_export` with SELECT access only to the five required
tables on this restore. Supply the password on one line via redirected stdin
from a protected file or secret provider. Hostnames, TCP ports, additional
DSN options and interactive password input are rejected. The exporter sets
the connection timezone to UTC and starts a read-only, repeatable-read
consistent snapshot. It does not change server settings.

```sh
php tools/export-identity.php --offline-copy \
  'mysql:unix_socket=/private/restore/mysql.sock;dbname=mandal_copy' \
  rehearsal-02 /private/restore/mysql.json < /private/restore/reader-password
```

For an isolated, empty PostgreSQL rehearsal target, set `MANDAL_DATABASE_URL`
securely in the importer environment, run `go run ./cmd/migrate`, then run
`go run ./cmd/import < /private/restore/identity.json`. The importer reports
counts and rejects unresolved references or conflicting login identifiers.

## Scope and limits

- The export includes the allowed columns of `users`, `mandals`,
  `mandal_members` and `festivals`. It retains deleted records, inactive
  memberships and nullable registration dates. It requires the yearly
  registration and soft-delete migrations. Deletion instants are UTC.
- Registration and festival dates must be valid calendar dates in
  `YYYY-MM-DD` or Laravel's SQLite `YYYY-MM-DD 00:00:00` form. The exporter
  emits `YYYY-MM-DD` without timezone conversion. Only registration may be null.
- A missing `final_hisab_audits` row means unlocked. An existing row must
  contain 0 or 1. Only the current flag is exported. Signed reports, audit
  history, registration transactions, financial records, attachments,
  sessions, tokens and other application data are excluded. **This subset
  cannot restore financial balances or serve as a full migration.**
- Hashes must be bcrypt with cost 04–16. Decimal fields are text in the JSON.
  SQLite's numeric storage may have already lost precision. Verify money
  against the original MySQL DECIMAL values before relying on it.
- This milestone builds the snapshot in memory. Use a bounded rehearsal
  dataset. Production schema compatibility, volume and reconciliation still
  require verification. On failure, inspect the indicated stage and row on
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
