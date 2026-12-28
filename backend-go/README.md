# MandalHisab Go API

See [ROADMAP.md](ROADMAP.md) for the plan and [api/laravel-routes.md](api/laravel-routes.md) for what is ported.

## Settings

`MANDAL_DATABASE_URL` is required. `MANDAL_ADDR` defaults to `127.0.0.1:8080`. The other names match Laravel, so existing values can be reused. Keep secrets out of the repository. A partly configured integration stops the server from starting.

| Integration | Variables | When unset |
|---|---|---|
| Razorpay | `RAZORPAY_KEY_ID`, `RAZORPAY_KEY_SECRET` | Payments answer 503 |
| Price | `RAZORPAY_REGISTRATION_AMOUNT_PAISE`, `RAZORPAY_CURRENCY`, `REGISTRATION_RENEWAL_WINDOW_DAYS` | 10100, INR, 30 |
| App Store | `APPLE_IAP_ENABLED`, `APPLE_IAP_BUNDLE_ID`, `APPLE_IAP_ISSUER_ID`, `APPLE_IAP_KEY_ID`, `APPLE_IAP_PRIVATE_KEY_PATH`, `APPLE_IAP_PRODUCT_ID` | Purchases answer 503 |
| Recovery email | `MAIL_HOST`, `MAIL_FROM_ADDRESS`, `MANDAL_PUBLIC_URL` (https origin), optional `MAIL_PORT`, `MAIL_USERNAME`, `MAIL_PASSWORD`, `MAIL_FROM_NAME` | Recovery answers 503 |
| Notifications | `FIREBASE_ENABLED`, `FIREBASE_CREDENTIALS` (path of the service-account JSON) | Shown in the app only, no push |
| App updates | `APP_LATEST_VERSION`, `APP_LATEST_BUILD_NUMBER`, `APP_MIN_SUPPORTED_VERSION`, `APP_MIN_SUPPORTED_BUILD_NUMBER`, `APP_FORCE_UPDATE`, `APP_APK_SIZE_MB` | No update offered |
| Website | `MANDAL_WEB_ROOT` (folder with `index.html`) | Public pages answer 404 |

Set `MANDAL_PUBLIC_URL` as soon as the app update or email settings are used.

At release, point App Store Server Notifications at `/api/v2/payments/apple/webhook`.

Request limits count client addresses (an IPv6 /64 counts as one). Behind a reverse proxy, set `MANDAL_TRUSTED_PROXIES` to the proxy's addresses or CIDR ranges, for example `127.0.0.1,::1`. Without it every user shares the proxy's limit. The proxy must append to or replace `X-Forwarded-For`. Limits live in memory, so each server process counts separately.

## Commands

- `go run ./cmd/migrate` applies the schema.
- `go run ./cmd/import <export.json` loads a Laravel export once. Set `MANDAL_IMPORT_FILES` to a copy of Laravel's `storage/app`. See [tools/README.md](tools/README.md).
- `go run ./cmd/broadcast` messages every device. It only reports the audience until `-send` is given.
- `cmd/api` also delivers pushes, erases accounts seven days after a deletion request and removes old notifications.

The import rebuilds each festival's ledger and compares it with Laravel's stored balances. A festival that differs is listed under `Unreconciled` and stays read-only until someone settles the difference.

## Tests

- `scripts/test-postgres.sh go test -race -count=1 ./...` uses a temporary PostgreSQL cluster.
- `scripts/test-postgres.sh scripts/test-flutter.sh` runs the app's API code against a real server. Add the id of a booted simulator to run the app itself.
- `tools/test-export.sh` checks the Laravel export.
