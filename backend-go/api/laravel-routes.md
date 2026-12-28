# Laravel route inventory

The router lists 89 API and 15 web entries. Methods on the same line share a handler. The middleware column shows route guards only. Controller checks still apply. The last column identifies the first Go operation under `/api/v2` or an absolute web path. A match can cover only part of a legacy operation. Check the OpenAPI contract for fields and limitations. Retired routes state why they were not carried over.

| Methods | Laravel URI | Milestone and module | Middleware | Laravel test | Go operation |
|---|---|---|---|---|---|
| GET / HEAD | `/` | 9 · web | public | web | `GET /{$}` |
| POST | `/api/v1/app/broadcast-update` | 9 · updates | jwt.auth, tenant.scope, rate.limit, registration.paid | DeviceNotificationContractTest | Retired. Any mandal owner could message every device. Now the operator command `cmd/broadcast` |
| GET / HEAD | `/api/v1/app/version` | 9 · updates | public | HealthCheckTest | `GET app/version` |
| PUT | `/api/v1/areas/{area}` | 3 · areas | jwt.auth, tenant.scope, rate.limit, registration.paid | MandalFestivalContractTest | `PATCH mandals/{mandal}/areas/{area}` |
| DELETE | `/api/v1/areas/{area}` | 3 · areas | jwt.auth, tenant.scope, rate.limit, registration.paid | MandalFestivalContractTest | `DELETE mandals/{mandal}/areas/{area}` |
| POST | `/api/v1/auth/forgot-password` | 3 · identity | rate.limit | AuthContractTest | `POST auth/forgot-password` |
| POST | `/api/v1/auth/login` | 3 · identity | rate.limit | AuthTest | `POST auth/login` |
| POST | `/api/v1/auth/logout` | 3 · identity | jwt.auth, tenant.scope, rate.limit, registration.paid | AuthContractTest | `POST auth/logout` |
| GET / HEAD | `/api/v1/auth/me` | 3 · identity | jwt.auth, tenant.scope, rate.limit, registration.paid | AuthContractTest | `GET auth/me` |
| PUT | `/api/v1/auth/me` | 3 · identity | jwt.auth, tenant.scope, rate.limit, registration.paid | AuthContractTest | `PATCH auth/me` |
| DELETE | `/api/v1/auth/me` | 3 · identity | jwt.auth, tenant.scope, rate.limit, registration.paid | AuthTest | `DELETE auth/me` |
| POST | `/api/v1/auth/me/cancel-deletion` | 3 · identity | jwt.auth, tenant.scope, rate.limit, registration.paid | AuthTest | `POST auth/me/cancel-deletion` |
| PUT | `/api/v1/auth/password` | 3 · identity | jwt.auth, tenant.scope, rate.limit, registration.paid | AuthContractTest | `PUT auth/password` |
| POST | `/api/v1/auth/register` | 3 · identity | rate.limit | AuthTest | `POST auth/register` |
| POST | `/api/v1/auth/reset-password` | 3 · identity | rate.limit | AuthContractTest | `POST auth/reset-password` |
| PUT | `/api/v1/auth/security-pin` | 3 · identity | jwt.auth, tenant.scope, rate.limit, registration.paid | AuthContractTest | `PUT auth/security-pin` |
| POST | `/api/v1/auth/token/refresh` | 3 · identity | rate.limit | AuthContractTest | `POST auth/token/refresh` |
| GET / HEAD | `/api/v1/config/app` | 9 · config | public | HealthCheckTest | `GET config/app` |
| PUT | `/api/v1/devices/token` | 9 · notifications | jwt.auth, tenant.scope, rate.limit, registration.paid | DeviceNotificationContractTest | `PUT devices/token` |
| GET / HEAD | `/api/v1/festivals/{festival}` | 3 · festivals | jwt.auth, tenant.scope, rate.limit, registration.paid | MandalFestivalContractTest | `GET festivals/{festival}` |
| PUT / PATCH | `/api/v1/festivals/{festival}` | 3 · festivals | jwt.auth, tenant.scope, rate.limit, registration.paid | MandalFestivalContractTest | `PATCH festivals/{festival}` |
| GET / HEAD | `/api/v1/festivals/{festival}/dashboard/summary` | 7 · reports | jwt.auth, tenant.scope, rate.limit, registration.paid | MandalFestivalContractTest | `GET festivals/{festival}/dashboard` |
| GET / HEAD | `/api/v1/festivals/{festival}/expenses` | 6 · expenses | jwt.auth, tenant.scope, rate.limit, registration.paid | ExpenseContractTest | `GET festivals/{festival}/expenses` |
| POST | `/api/v1/festivals/{festival}/expenses` | 6 · expenses | jwt.auth, tenant.scope, rate.limit, registration.paid, hisab.locked, idempotency | ExpenseContractTest | `POST festivals/{festival}/expenses` |
| GET / HEAD | `/api/v1/festivals/{festival}/expenses/export` | 6 · expenses | jwt.auth, tenant.scope, rate.limit, registration.paid | ExpenseContractTest | `GET festivals/{festival}/expenses/export` |
| GET / HEAD | `/api/v1/festivals/{festival}/expenses/{expense}` | 6 · expenses | jwt.auth, tenant.scope, rate.limit, registration.paid | ExpenseContractTest | `GET festivals/{festival}/expenses/{id}` |
| PATCH | `/api/v1/festivals/{festival}/expenses/{expense}` | 6 · expenses | jwt.auth, tenant.scope, rate.limit, registration.paid, hisab.locked, idempotency | ExpenseContractTest | `PATCH festivals/{festival}/expenses/{id}` |
| POST | `/api/v1/festivals/{festival}/expenses/{expense}/bill` | 6 · expenses | jwt.auth, tenant.scope, rate.limit, registration.paid, hisab.locked, idempotency | ExpenseContractTest | `PUT festivals/{festival}/expenses/{id}/bill` |
| PATCH | `/api/v1/festivals/{festival}/expenses/{expense}/mark-paid` | 6 · expenses | jwt.auth, tenant.scope, rate.limit, registration.paid, hisab.locked, idempotency | ExpenseContractTest | `POST festivals/{festival}/expenses/{id}/pay` |
| GET / HEAD | `/api/v1/festivals/{festival}/funds/bank-accounts` | 6 · funds | jwt.auth, tenant.scope, rate.limit, registration.paid, role:ADMIN,TREASURER | FundContractTest | `GET festivals/{festival}/bank-accounts` |
| POST | `/api/v1/festivals/{festival}/funds/bank-accounts` | 6 · funds | jwt.auth, tenant.scope, rate.limit, registration.paid, hisab.locked, idempotency, role:ADMIN,TREASURER | FundContractTest | `POST festivals/{festival}/bank-accounts` |
| GET / HEAD | `/api/v1/festivals/{festival}/funds/handovers` | 6 · funds | jwt.auth, tenant.scope, rate.limit, registration.paid, role:ADMIN,TREASURER | FundContractTest | `GET festivals/{festival}/handovers` |
| POST | `/api/v1/festivals/{festival}/funds/handovers` | 6 · funds | jwt.auth, tenant.scope, rate.limit, registration.paid, hisab.locked, idempotency | FundFlowTest | `POST festivals/{festival}/handovers` |
| GET / HEAD | `/api/v1/festivals/{festival}/funds/money-trail` | 6 · funds | jwt.auth, tenant.scope, rate.limit, registration.paid, role:ADMIN,TREASURER | FundContractTest | `GET festivals/{festival}/ledger` |
| GET / HEAD | `/api/v1/festivals/{festival}/funds/summary` | 6 · funds | jwt.auth, tenant.scope, rate.limit, registration.paid, role:ADMIN,TREASURER | FundFlowTest | `GET festivals/{festival}/funds` |
| POST | `/api/v1/festivals/{festival}/funds/transfers` | 6 · funds | jwt.auth, tenant.scope, rate.limit, registration.paid, hisab.locked, idempotency, role:ADMIN,TREASURER | FundFlowTest | `POST festivals/{festival}/transfers` |
| GET / HEAD | `/api/v1/festivals/{festival}/other-income` | 6 · funds | jwt.auth, tenant.scope, rate.limit, registration.paid, role:ADMIN,TREASURER | FundContractTest | `GET festivals/{festival}/other-income` |
| POST | `/api/v1/festivals/{festival}/other-income` | 6 · funds | jwt.auth, tenant.scope, rate.limit, registration.paid, hisab.locked, idempotency, role:ADMIN,TREASURER | FundContractTest | `POST festivals/{festival}/other-income` |
| GET / HEAD | `/api/v1/festivals/{festival}/receipt-books` | 5 · books | jwt.auth, tenant.scope, rate.limit, registration.paid | ReceiptBookContractTest | `GET festivals/{festival}/receipt-books` |
| POST | `/api/v1/festivals/{festival}/receipt-books` | 5 · books | jwt.auth, tenant.scope, rate.limit, registration.paid, hisab.locked, idempotency, role:ADMIN,TREASURER | ReceiptBookContractTest | `POST festivals/{festival}/receipt-books` |
| GET / HEAD | `/api/v1/festivals/{festival}/reports/final-hisab` | 7 · reports | jwt.auth, tenant.scope, rate.limit, registration.paid | ReportContractTest | `GET festivals/{festival}/reports/final-hisab` |
| GET / HEAD | `/api/v1/festivals/{festival}/reports/final-hisab/pdf` | 7 · reports | jwt.auth, tenant.scope, rate.limit, registration.paid | ReportContractTest | Retired. The app builds this PDF on the phone from `reports/final-hisab` |
| POST | `/api/v1/festivals/{festival}/reports/final-hisab/sign` | 7 · reports | jwt.auth, tenant.scope, rate.limit, registration.paid | ReportContractTest | `POST festivals/{festival}/reports/final-hisab/sign` |
| POST | `/api/v1/festivals/{festival}/reports/final-hisab/unlock` | 7 · reports | jwt.auth, tenant.scope, rate.limit, registration.paid, role:SUPER_ADMIN | HisabLockedTest | `POST festivals/{festival}/reports/final-hisab/unlock` |
| GET / HEAD | `/api/v1/festivals/{festival}/reports/overview` | 7 · reports | jwt.auth, tenant.scope, rate.limit, registration.paid | ReportContractTest | `GET festivals/{festival}/reports/overview` |
| GET / HEAD | `/api/v1/festivals/{festival}/reports/{reportType}` | 7 · reports | jwt.auth, tenant.scope, rate.limit, registration.paid | ReportContractTest | `GET festivals/{festival}/reports/{type}` |
| GET / HEAD | `/api/v1/festivals/{festival}/vargani` | 5 · collections | jwt.auth, tenant.scope, rate.limit, registration.paid | VarganiContractTest | `GET festivals/{festival}/donations` |
| POST | `/api/v1/festivals/{festival}/vargani` | 5 · collections | jwt.auth, tenant.scope, rate.limit, registration.paid, hisab.locked, idempotency | VarganiTest | `POST festivals/{festival}/donations` |
| GET / HEAD | `/api/v1/festivals/{festival}/vargani/export` | 5 · collections | jwt.auth, tenant.scope, rate.limit, registration.paid | VarganiContractTest | `GET festivals/{festival}/donations/export` |
| GET / HEAD | `/api/v1/festivals/{festival}/vargani/{vargani}` | 5 · collections | jwt.auth, tenant.scope, rate.limit, registration.paid | VarganiContractTest | `GET festivals/{festival}/donations/{id}` |
| POST | `/api/v1/festivals/{festival}/vargani/{vargani}/cancel` | 5 · collections | jwt.auth, tenant.scope, rate.limit, registration.paid, hisab.locked, idempotency | VarganiContractTest | `POST festivals/{festival}/donations/{id}/cancel` |
| GET / HEAD | `/api/v1/festivals/{festival}/vargani/{vargani}/pdf` | 5 · collections | jwt.auth, tenant.scope, rate.limit, registration.paid | VarganiContractTest | Retired. The app builds this PDF on the phone. Donors print `/receipt/{id}`, which shows Marathi correctly |
| POST | `/api/v1/festivals/{festival}/vargani/{vargani}/signature` | 5 · collections | jwt.auth, tenant.scope, rate.limit, registration.paid, hisab.locked, idempotency | VarganiContractTest | `PUT festivals/{festival}/donations/{id}/signature` |
| PATCH | `/api/v1/funds/bank-accounts/{account}` | 6 · funds | jwt.auth, tenant.scope, rate.limit, registration.paid, hisab.locked, idempotency, role:ADMIN,TREASURER | FundContractTest | `PATCH festivals/{festival}/bank-accounts/{id}` |
| GET / HEAD | `/api/v1/funds/handovers/{handover}` | 6 · funds | jwt.auth, tenant.scope, rate.limit, registration.paid, role:ADMIN,TREASURER | FundContractTest | `GET festivals/{festival}/handovers/{id}` |
| POST | `/api/v1/funds/handovers/{handover}/verify` | 6 · funds | jwt.auth, tenant.scope, rate.limit, registration.paid, hisab.locked, idempotency, role:ADMIN,TREASURER | FundFlowTest | `POST festivals/{festival}/handovers/{id}/decision` |
| GET / HEAD | `/api/v1/mandals` | 3 · mandals | jwt.auth, tenant.scope, rate.limit, registration.paid | MandalFestivalContractTest | `GET mandals` |
| POST | `/api/v1/mandals` | 3 · mandals | jwt.auth, tenant.scope, rate.limit, registration.paid | MandalFestivalContractTest | `POST mandals` |
| GET / HEAD | `/api/v1/mandals/{mandal}` | 3 · mandals | jwt.auth, tenant.scope, rate.limit, registration.paid | MandalFestivalContractTest | `GET mandals/{mandal}` |
| PUT / PATCH | `/api/v1/mandals/{mandal}` | 3 · mandals | jwt.auth, tenant.scope, rate.limit, registration.paid | MandalFestivalContractTest | `PATCH mandals/{mandal}` |
| DELETE | `/api/v1/mandals/{mandal}` | 3 · mandals | jwt.auth, tenant.scope, rate.limit, registration.paid | MandalFestivalContractTest | `POST mandals/{mandal}/archive` |
| GET / HEAD | `/api/v1/mandals/{mandal}/areas` | 3 · areas | jwt.auth, tenant.scope, rate.limit, registration.paid | MandalFestivalContractTest | `GET mandals/{mandal}/areas` |
| POST | `/api/v1/mandals/{mandal}/areas` | 3 · areas | jwt.auth, tenant.scope, rate.limit, registration.paid | MandalFestivalContractTest | `POST mandals/{mandal}/areas` |
| GET / HEAD | `/api/v1/mandals/{mandal}/festivals` | 3 · festivals | jwt.auth, tenant.scope, rate.limit, registration.paid | FestivalTest | `GET mandals/{mandal}/festivals` |
| POST | `/api/v1/mandals/{mandal}/festivals` | 3 · festivals | jwt.auth, tenant.scope, rate.limit, registration.paid | FestivalTest | `POST mandals/{mandal}/festivals` |
| GET / HEAD | `/api/v1/mandals/{mandal}/members` | 3 · members | jwt.auth, tenant.scope, rate.limit, registration.paid | MemberContractTest | `GET mandals/{mandal}/members` |
| POST | `/api/v1/mandals/{mandal}/members` | 3 · members | jwt.auth, tenant.scope, rate.limit, registration.paid | MemberContractTest | `POST mandals/{mandal}/members` |
| PUT / PATCH | `/api/v1/mandals/{mandal}/members/{member}` | 3 · members | jwt.auth, tenant.scope, rate.limit, registration.paid | MemberContractTest | `PATCH mandals/{mandal}/members/{member}` |
| POST | `/api/v1/mandals/{mandal}/members/{member}/deactivate` | 3 · members | jwt.auth, tenant.scope, rate.limit, registration.paid, idempotency | MemberContractTest | `POST mandals/{mandal}/members/{member}/deactivate` |
| GET / HEAD | `/api/v1/mandals/{mandal}/members/{member}/financial-summary` | 3 · members | jwt.auth, tenant.scope, rate.limit, registration.paid | MemberContractTest | `GET mandals/{mandal}/members/{member}/financial-summary` |
| POST | `/api/v1/mandals/{mandal}/members/{member}/reactivate` | 3 · members | jwt.auth, tenant.scope, rate.limit, registration.paid, idempotency | MemberContractTest | `POST mandals/{mandal}/members/{member}/reactivate` |
| POST | `/api/v1/mandals/{mandal}/members/{member}/reset-login` | 3 · members | jwt.auth, tenant.scope, rate.limit, registration.paid, idempotency | MemberContractTest | `POST mandals/{mandal}/members/{member}/reset-login` |
| POST | `/api/v1/mandals/{mandal}/select` | 3 · mandals | jwt.auth, tenant.scope, rate.limit, registration.paid | MandalFestivalContractTest | `POST mandals/{mandal}/select` |
| GET / HEAD | `/api/v1/members/{member}` | 3 · members | jwt.auth, tenant.scope, rate.limit, registration.paid | MemberContractTest | `GET mandals/{mandal}/members/{member}` |
| PUT / PATCH | `/api/v1/members/{member}` | 3 · members | jwt.auth, tenant.scope, rate.limit, registration.paid | MemberContractTest | `PATCH mandals/{mandal}/members/{member}` |
| GET / HEAD | `/api/v1/notifications` | 9 · notifications | jwt.auth, tenant.scope, rate.limit, registration.paid | DeviceNotificationContractTest | `GET notifications` |
| POST | `/api/v1/notifications/read-all` | 9 · notifications | jwt.auth, tenant.scope, rate.limit, registration.paid | DeviceNotificationContractTest | `POST notifications/read-all` |
| PATCH | `/api/v1/notifications/{notification}/read` | 9 · notifications | jwt.auth, tenant.scope, rate.limit, registration.paid | DeviceNotificationContractTest | `PATCH notifications/{id}/read` |
| POST | `/api/v1/payments/apple/verify` | 4 · registration | jwt.auth, tenant.scope, rate.limit | ApplePaymentContractTest | `POST payments/apple/verify` |
| POST | `/api/v1/payments/apple/webhook` | 4 · registration | rate.limit | ApplePaymentContractTest | `POST payments/apple/webhook` |
| POST | `/api/v1/payments/create-order` | 4 · registration | jwt.auth, tenant.scope, rate.limit | PaymentContractTest | `POST payments/create-order` |
| POST | `/api/v1/payments/verify` | 4 · registration | jwt.auth, tenant.scope, rate.limit | PaymentContractTest | `POST payments/verify` |
| POST | `/api/v1/public/account-deletion-request` | 3 · identity | public | AuthTest | `POST public/account-deletion-request` |
| GET / HEAD | `/api/v1/public/receipts/{receiptId}` | 5 · collections | rate.limit | VarganiContractTest | `GET public/receipts/{id}` |
| GET / HEAD | `/api/v1/receipt-books/{book}` | 5 · books | jwt.auth, tenant.scope, rate.limit, registration.paid | ReceiptBookContractTest | `GET festivals/{festival}/receipt-books/{id}` |
| POST | `/api/v1/receipt-books/{book}/assign` | 5 · books | jwt.auth, tenant.scope, rate.limit, registration.paid, hisab.locked, idempotency, role:ADMIN,TREASURER | ReceiptBookContractTest | `PATCH festivals/{festival}/receipt-books/{id}` |
| PATCH | `/api/v1/receipt-books/{book}/status` | 5 · books | jwt.auth, tenant.scope, rate.limit, registration.paid, hisab.locked, idempotency, role:ADMIN,TREASURER | ReceiptBookContractTest | `PATCH festivals/{festival}/receipt-books/{id}` |
| GET / HEAD | `/api/v1/stream/events` | 9 · events | jwt.auth, tenant.scope, rate.limit, registration.paid | SyncContractTest | Retired. It only ever sent heartbeats. The app uses push messages and polling |
| POST | `/api/v1/sync/batch` | 8 · sync | jwt.auth, tenant.scope, rate.limit, registration.paid, hisab.locked, idempotency | SyncContractTest | Retired. No client calls it. Offline entries are replayed one by one with their clientId, through the same checks |
| GET / HEAD | `/api/v1/sync/pull` | 8 · sync | jwt.auth, tenant.scope, rate.limit, registration.paid | SyncContractTest | Retired. No client calls it. Screens reload the festival lists |
| GET / HEAD | `/data-deletion` | 9 · web | public | web | `GET /data-deletion` |
| GET / HEAD | `/delete-account` | 9 · web | public | web | `GET /delete-account` |
| GET / HEAD | `/doc` | 9 · web | public | web | `GET /doc` |
| GET / HEAD | `/docs` | 9 · web | public | web | `GET /docs` |
| GET / HEAD | `/download` | 9 · web | public | web | `GET /download` |
| GET / HEAD | `/openapi.json` | 9 · web | public | web | Retired. Published as `/openapi.yaml` only |
| GET / HEAD | `/openapi.yaml` | 9 · web | public | web | `GET /openapi.yaml` |
| GET / HEAD | `/privacy` | 9 · web | public | web | `GET /privacy` |
| GET / HEAD | `/privacy-policy` | 9 · web | public | web | `GET /privacy-policy` |
| GET / HEAD | `/r/{id}` | 5 · receipts | public | web | `GET /r/{id}` |
| GET / HEAD | `/receipt/{id}` | 5 · receipts | public | web | `GET /receipt/{id}` |
| GET / HEAD | `/receipts/{id}` | 5 · receipts | public | web | `GET /receipts/{id}` |
| GET / HEAD | `/terms` | 9 · web | public | web | `GET /terms` |
| GET / HEAD | `/terms-and-conditions` | 9 · web | public | web | `GET /terms-and-conditions` |
