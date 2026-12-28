# MandalHisab migration from Laravel to Go

Replace MandalHisab’s Laravel backend with Go, redesign the API, migrate existing records into PostgreSQL and update Flutter. Deliver the backend and app together for one release.

# Status

All ten milestones have code and local tests. What remains needs real systems:

- Razorpay, Apple, email and Firebase with real or sandbox accounts. Tests use simulated answers.
- A full import with the live `APP_KEY` and files. The database alone was rehearsed on 27 December 2026: 18 of 22 festivals matched. Corrections for 3 more are approved and tested. The last waits for its mandal to say whether four expenses were paid, and stays read-only until then.
- A trial on phones, including an upgrade over an existing installation.

Decisions made while building:

- PDFs are made on the phone, so the server PDF routes were retired. The reasons for each retired route are in [api/laravel-routes.md](api/laravel-routes.md).
- When a mandal has only one admin or treasurer, that person moves their own collected cash to treasurer cash with their PIN. It is kept as an accepted handover to themselves, with a ledger entry. A second manager ends this, even one without a PIN.
- Nothing is queued offline in the new app. Donations and expenses that the earlier app never sent appear one by one in the festival, to send or delete. A sent entry is recorded under the person who sends it. Unsent handovers, areas and members are not offered and must be entered again.

# In scope

- Design a new API for sign-in, mandals, members, festivals, registration payments and offline sync. The new API can change endpoints and message formats.

- Update Flutter to use the new API. Users with an existing installation will need the new release to continue using the service.

- Require a single sign-in after the update using existing credentials. Invalidate Laravel sessions and issue fresh Go tokens after login. Users keep their passwords.

- Allow an active admin or treasurer of the affected mandal to review unresolved offline transactions. The review must respect that mandal’s existing financial permissions.

- Move the financial workflows to Go, including vargani, receipt books, expenses, transfers, balances, reports and the final hisab lock.

- Build a new PostgreSQL schema for accounts, mandals, memberships, paid registrations, festival records and financial history. Migrate existing data and preserve the links between records.

- Cover public receipt links, downloads, legal pages, API documentation, payment callbacks, notifications and scheduled account deletions.

# Out of scope

The project owner will handle deployment, including the scheduled maintenance window.

# Proposed application design

Keep the Go code in one project with separate modules for accounts and access, mandals and festivals, financial records, registration payments, reports and notifications. Define the new API in OpenAPI so Flutter and Go can test against the same requests, responses and errors.

**First working milestone.** An existing member signs in through Flutter, reaches the correct mandal and sees the correct registration status using data imported into PostgreSQL. This exercise connects the three systems early. Laravel’s tests use SQLite and Flutter’s widget tests intercept HTTP.

**Financial example.** Collect ₹500 cash, retry the request and accept one ₹500 handover. Pay a ₹120 expense. The dashboard, ledger and signed report should show ₹380 remaining, with one original receipt. This is the main test case for the milestones below.

# Proposed implementation roadmap

Milestones 1–3 establish the contract, import and login. Milestones 4–7 build financial workflows in order. Offline recovery in milestone 8 can start once milestone 6 works. Integrations in milestone 9 can start after milestone 3. Milestone 10 verifies the complete app.

Update each Flutter feature alongside its Go counterpart and extend the importer as each module adds data. All ten milestones lead to a single release.

## 1. Inventory the workflows and define the new API

Map `routes/api.php`, `routes/web.php`, middleware, scheduled work and Flutter calls to replacement behavior, permissions and tests. Start from the checked Laravel and Flutter revisions `99a21aef` and `01df5a2`. Account for local changes when work begins.

**Acceptance.** Every workflow has a destination or an explicitly reviewed reason for changing it. Match the 89 primary entries in the route test against actual routes and aliases. The existing OpenAPI file covers 70 operations and omits payments. Define example responses for success, validation errors, access failures and retries for use in both Go and Flutter tests.

## 2. Establish Go and PostgreSQL foundations

After milestone 1, create the Go project, request validation, error handling, transaction support and PostgreSQL migrations. Build an importer that can validate a protected MySQL export, map IDs and report rejected records. Start with accounts, mandals, memberships, festivals and registration dates.

**Acceptance.** Load a small dataset twice without duplicating records. Flag conflicting logins and missing links. Test Marathi names, historical IDs and reporting dates. The source schema and volume still need verification against an export.

## 3. Prove the first sign-in and membership flow

After milestone 2, connect Flutter to Go for authentication, profile, account recovery, PINs, mandal selection, members, areas and festivals. Clear Laravel sessions on upgrade. Set aside older offline work before any automatic sync can run.

**Acceptance.** Use a real Flutter request against Go and PostgreSQL. An imported user signs in with the existing password, reopens the app and retains the new session. Old tokens fail. Test email recovery, an admin resetting a member’s login, a new user without a mandal, inactive memberships and attempts to access another mandal.

## 4. Restore paid access and protect financial writes

After milestone 3, implement yearly registration, Razorpay orders and verification, Apple purchase restoration and notifications. Add server checks for active roles, registration status and existing hisab locks. Introduce exact money units, duplicate detection and ledger transactions before adding financial forms.

**Acceptance.** One admin can select a paid and an expired mandal without mixing access. Unpaid users can renew. Repeated verifications do not add another year. Exercise refunds, failed callbacks and duplicate submissions. Block writes on locked festivals across direct and sync requests.

## 5. Connect donations, receipt books and donor links

After milestone 4, implement book ranges, assignment, digital numbering, vargani collection, cancellation, signatures, receipts, PDFs and exports. Commit the donation, number, balance and audit entry together. Connect the collector’s Flutter forms and WhatsApp share action.

**Acceptance.** Submit the same ₹500 donation concurrently and retry after losing the response. Verify one receipt and one balance change. Cancel it once and check the reversal. Test the final number in a printed book, existing shared links, masked donor details and Marathi receipts.

## 6. Complete expenses, handovers and fund movements

After milestone 5, add bills, pending and paid expenses, cash handovers, bank accounts, transfers, other income, balances and money trail views. Carry attachments and the original transaction references into the new records.

**Acceptance.** Submitting a handover moves no funds. Accepting it once transfers the money. Rejecting one leaves balances unchanged. Complete the ₹500 example with ₹120 paid and ₹380 held by the treasurer. Reject overspending and duplicate approvals. Check UPI, bank and cash balances separately.

## 7. Reconcile reports and final hisab

After milestone 6, implement dashboard totals, member summaries, filtered reports, exports, signatures, locking, controlled unlock and corrected reports. Preserve previously signed figures. Compare the Flutter and server PDFs in Marathi and English.

**Acceptance.** Count opening funds exactly once. Exclude cancelled donations and unpaid expenses. Match closing totals across screens and PDFs. Race a write against the final signature. Verify locked reads, blocked writes and a new snapshot after an authorized correction.

## 8. Recover offline work and switch Flutter to the new API

After the financial operations and attachments work, finish batch and individual retries, change pulls and the recovery view in **More → Sync & Failed Jobs**. Bind new drafts to account, mandal and festival. Match older entries to saved records before allowing any submission.

**Acceptance.** Upgrade in place with an unsent bill, a donation with a lost response and a second user on the same phone. Preserve files. Only the affected mandal’s admin or treasurer may review uncertain items. Keep the original author and reviewer separate. Hold unknown items and test that retrying one never sends the rest.

## 9. Complete integrations and public pages

Start after milestone 3, in parallel with financial work. Cover device tokens, notifications and read status, push delivery, event streams, app version checks, downloads, legal pages, API docs, password reset links, the public deletion form and scheduled deletion. Connect feature notifications as those modules finish.

**Acceptance.** Check screen refresh when push delivery fails, duplicate job handling and update prompts. Verify public forms call the redesigned API. Test cancelled and due deletion requests. Exercise external integrations with test accounts or simulated provider responses.

## 10. Rehearse the complete import and verify the release

After milestones 1–9, run the full import on an isolated source copy, including files, encrypted bank fields, payment references, receipt sequences and signed reports. Repeat after an interruption. Compare all source records, financial totals and file references by mandal and festival.

**Acceptance.** Every source record has a documented outcome. Zero unexplained financial differences, lost attachments, duplicate receipts or unauthorized writes remain. Run Go tests against PostgreSQL, Flutter widget and device tests, plus real app-to-API tests using imported accounts. Include a failure report for any unresolved case.

# What the team will deliver

- The Go source, API definition and permission matrix, with each Laravel workflow mapped to a replacement test.

- PostgreSQL schema migrations, a repeatable importer, file matching checks and a reconciliation report. Exclude the historical Laravel cleanup that deletes financial records.

- The updated Flutter client with mandatory sign-in, existing credentials, offline recovery and tests for existing installations.

- Test evidence for payments, account isolation, concurrent writes, balances, signed reports, public receipts and the full upgrade.

# Design and test references

The first reference covers the Go project layout, API examples and Flutter changes. The second covers the PostgreSQL schema, import order and reconciliation tests.

- [Go project structure and Flutter API design](https://chatgpt.com/space/page_51f9ccb84f7481919b9a95762ab992cd)
- [PostgreSQL schema, import order and acceptance tests](https://chatgpt.com/space/page_23ea167a5c488191ba97469d39222226)
