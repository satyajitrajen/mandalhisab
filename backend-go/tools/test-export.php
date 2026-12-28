<?php
declare(strict_types=1);

// Synthetic credentials only. Run from tools/test-export.sh in a fresh, private directory.
function check(bool $ok, string $label): void
{
    if (!$ok) {
        throw new RuntimeException("Failed: $label");
    }
}

function runExport(string $dsn, string $output, bool $success): void
{
    $process = proc_open(
        [PHP_BINARY, __DIR__ . '/export-identity.php', '--offline-copy', $dsn, 'synthetic-v1', $output, 'Asia/Kolkata'],
        [['file', '/dev/null', 'r'], ['pipe', 'w'], ['pipe', 'w']], $pipes
    );
    $stdout = stream_get_contents($pipes[1]);
    $stderr = stream_get_contents($pipes[2]);
    fclose($pipes[1]);
    fclose($pipes[2]);
    check(proc_close($process) === ($success ? 0 : 1), 'export exit code');
    check($stdout === '', 'silent stdout');
    check($success ? $stderr === '' :
        preg_match('/\AExport failed while [ a-z_0-9]+\. See tools\/README.md for requirements\.\n\z/', $stderr) === 1,
        'no data in logs');
}

check($argc === 2 && str_starts_with($argv[1], '/') && is_dir($argv[1])
    && (fileperms($argv[1]) & 0077) === 0 && scandir($argv[1]) === ['.', '..'],
    'provide a new private directory from mktemp -d');
$dir = $argv[1];
$path = "$dir/source.sqlite";
$dsn = "sqlite:$path";
$output = "$dir/identity.json";
check(!file_exists($path), 'fresh source');
$db = new PDO($dsn);
$db->exec(<<<'SQL'
CREATE TABLE users(id TEXT, full_name TEXT, username TEXT, phone TEXT, email TEXT,
    password TEXT, security_pin TEXT, default_language TEXT, deleted_at TEXT, avatar_url TEXT);
CREATE TABLE mandals(id TEXT, name TEXT, contact_number TEXT, registration_paid_through TEXT, deleted_at TEXT,
    registration_number TEXT, established_year INTEGER, address TEXT, city TEXT, pincode TEXT, ward_number TEXT, logo_url TEXT, upi_id TEXT);
CREATE TABLE mandal_members(id TEXT, mandal_id TEXT, user_id TEXT, role TEXT, is_active INTEGER, is_default INTEGER, managed_login INTEGER, area TEXT, joined_at TEXT);
CREATE TABLE festivals(id TEXT, mandal_id TEXT, name TEXT, year INTEGER, start_date TEXT, end_date TEXT,
    status TEXT, description TEXT, budget_goal DECIMAL(15,2), opening_balance DECIMAL(15,2));
CREATE TABLE registration_payments(id TEXT, mandal_id TEXT, user_id TEXT, gateway TEXT, razorpay_order_id TEXT,
    razorpay_payment_id TEXT, apple_transaction_id TEXT, apple_original_transaction_id TEXT, amount_paise INTEGER,
    currency TEXT, status TEXT, paid_at TEXT, period_start TEXT, period_end TEXT, created_at TEXT, updated_at TEXT, deleted_at TEXT);
CREATE TABLE final_hisab_audits(festival_id TEXT UNIQUE, is_locked INTEGER, pdf_report_url TEXT, president_user_id TEXT,
    president_signed_at TEXT, treasurer_user_id TEXT, treasurer_signed_at TEXT);
CREATE TABLE mandal_areas(id TEXT, mandal_id TEXT, name TEXT, ward_number TEXT, created_at TEXT);
CREATE TABLE receipt_books(id TEXT, festival_id TEXT, book_number TEXT, start_number INTEGER, end_number INTEGER,
    assigned_to_user_id TEXT, status TEXT, used_count INTEGER);
CREATE TABLE vargani_entries(id TEXT, festival_id TEXT, receipt_number TEXT, donor_name TEXT, mobile_number TEXT, amount DECIMAL(15,2),
    payment_mode TEXT, area TEXT, address TEXT, collector_id TEXT, receipt_book_id TEXT, notes TEXT, is_cancelled INTEGER,
    cancelled_at TEXT, client_uuid TEXT, signature_url TEXT, created_at TEXT);
CREATE TABLE expense_entries(id TEXT, festival_id TEXT, title TEXT, category TEXT, amount DECIMAL(15,2), payment_mode TEXT, paid_to TEXT,
    date TEXT, status TEXT, bill_url TEXT, bill_pending_reason TEXT, notes TEXT, created_by_user_id TEXT, client_uuid TEXT, created_at TEXT);
CREATE TABLE cash_handovers(id TEXT, festival_id TEXT, client_uuid TEXT, from_user_id TEXT, to_user_id TEXT, amount DECIMAL(15,2),
    status TEXT, verified_at TEXT, created_at TEXT);
CREATE TABLE other_income(id TEXT, festival_id TEXT, title TEXT, amount DECIMAL(15,2), date TEXT, notes TEXT, created_by_user_id TEXT, created_at TEXT);
CREATE TABLE bank_accounts(id TEXT, festival_id TEXT, bank_name TEXT, account_number TEXT, ifsc TEXT, account_type TEXT, balance DECIMAL(15,2),
    upi_id TEXT, is_active INTEGER, created_at TEXT);
CREATE TABLE fund_transfers(id TEXT, festival_id TEXT, from_bucket TEXT, to_bucket TEXT, bank_account_id TEXT, amount DECIMAL(15,2), notes TEXT,
    created_by_user_id TEXT, created_at TEXT);
CREATE TABLE festival_balances(festival_id TEXT, cash_treasurer DECIMAL(12,2), cash_collectors DECIMAL(12,2), bank DECIMAL(12,2), upi DECIMAL(12,2));
CREATE TABLE receipt_sequences(festival_id TEXT, next_number INTEGER);
CREATE TABLE account_deletion_requests(id TEXT, user_id TEXT, source TEXT, status TEXT, scheduled_for TEXT, created_at TEXT);

INSERT INTO users VALUES
('u2','Deleted',NULL,NULL,NULL,'$2y$04$ux6rQZVxfbQKLy9ntFtxWO9jbOBZX8Dw/marCOA4Rj9aaI6RYyQzW',NULL,'en','2024-02-29 23:59:59',NULL),
('001','संकलक','collector','0123456789',NULL,'$2y$04$ux6rQZVxfbQKLy9ntFtxWO9jbOBZX8Dw/marCOA4Rj9aaI6RYyQzW',
 '$2y$04$VZgDjhqG.UU/cdBqIsBlpuFe9UKORI8EDCk4YVUYP8DiUQcjKUSVu','mr',NULL,'excluded-field');
INSERT INTO mandals VALUES ('m1','गणेश','0123456789','2028-02-29 00:00:00',NULL,NULL,1980,'मंडई','पुणे','411002',NULL,NULL,NULL),
('m2','Old',NULL,NULL,'2024-01-01 00:00:00',NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL);
INSERT INTO mandal_members VALUES ('a','m1','001','COLLECTOR',1,1,1,'पूर्व','2024-01-01 01:02:03'), ('b','m2','001','MEMBER',0,0,0,NULL,NULL);
INSERT INTO festivals VALUES
('f1','m1','Locked',2026,'2026-09-01 00:00:00','2026-09-10 00:00:00','COMPLETED',NULL,10000.51,-0.05),
('f2','m1','New',2027,'2027-09-01','2027-09-10','UPCOMING','Future',0,0),
('f3','m1','Unlocked',2025,'2025-09-01','2025-09-10','COMPLETED',NULL,0,0);
INSERT INTO registration_payments VALUES
('p1','m1','001','razorpay','order_1','pay_1',NULL,NULL,10100,'INR','PAID','2025-01-02 03:04:05',NULL,NULL,'2025-01-02 03:00:00','excluded-field',NULL),
('p2','m1','u2','razorpay','order_2',NULL,NULL,NULL,10100,'INR','FAILED',NULL,NULL,NULL,'2025-02-02 03:00:00',NULL,NULL),
('p3','m1','001','apple',NULL,NULL,'11','10',9900,'INR','PAID','2027-02-28 03:04:05','2027-02-28 00:00:00','2028-02-29','2027-02-28 03:04:05',NULL,NULL),
('p4','m1','001','razorpay','order_4',NULL,NULL,NULL,10100,'INR','CREATED',NULL,NULL,NULL,'2025-02-02 03:00:00',NULL,'2025-03-01 00:00:00');
INSERT INTO final_hisab_audits VALUES ('f1',1,'excluded-field','001','2026-09-11 10:00:00','u2','2026-09-11 11:00:00'),('f3',0,NULL,NULL,NULL,NULL,NULL);
INSERT INTO mandal_areas VALUES ('a1','m1','पूर्व',NULL,'2025-01-01 00:00:00');
INSERT INTO receipt_books VALUES ('b1','f2','B-1',101,150,'001','ACTIVE',1);
INSERT INTO vargani_entries VALUES
('v1','f2','1','दाता','9876543210',500.10,'CASH','पूर्व',NULL,'001',NULL,NULL,0,NULL,'uuid-1',NULL,'2027-09-01 23:30:00'),
('v2','f2','101','B',NULL,200,'UPI','पूर्व',NULL,'001','b1',NULL,1,'2027-09-02 10:00:00',NULL,'https://old.example/storage/signatures/x.png','2027-09-02 09:00:00');
INSERT INTO expense_entries VALUES ('e1','f2','Mandap','STAGE_MANDAP',100.05,'CASH','R','2027-09-03 00:00:00','PAID',NULL,'later',NULL,'u2',NULL,'2027-09-03 09:00:00');
INSERT INTO cash_handovers VALUES ('h1','f2',NULL,'001','u2',300,'VERIFIED_ACCEPTED','2027-09-02 12:00:00','2027-09-02 11:00:00'),
('h2','f2',NULL,'u2','u2',10,'PENDING_APPROVAL',NULL,'2027-09-02 11:30:00');
INSERT INTO other_income VALUES ('o1','f2','Ad',50,'2027-09-02',NULL,'u2','2027-09-02 13:00:00');
INSERT INTO bank_accounts VALUES ('k1','f2','Bank','123456789012','MAHB0000001','SAVINGS',99999.99,NULL,1,'2027-09-01 00:00:00');
INSERT INTO fund_transfers VALUES ('t1','f2','CASH_TREASURER','BANK','k1',20,NULL,'u2','2027-09-02 14:00:00');
INSERT INTO festival_balances VALUES ('f1',0,0,0,0),('f2',229.95,200.10,20,0);
INSERT INTO receipt_sequences VALUES ('f2',2);
INSERT INTO account_deletion_requests VALUES ('r1','001','APP','PENDING','2027-10-01 00:00:00','2027-09-24 00:00:00'),
('r2',NULL,'WEB','PENDING','2027-10-01 00:00:00','2027-09-24 00:00:00');
SQL);
// Laravel's Crypt::encryptString format.
$key = str_repeat('k', 32);
$iv = base64_encode(str_repeat('i', 16));
$secret = openssl_encrypt('000123456789', 'aes-256-cbc', $key, 0, base64_decode($iv));
$sealed = base64_encode(json_encode(['iv' => $iv, 'value' => $secret,
    'mac' => hash_hmac('sha256', $iv . $secret, $key), 'tag' => '']));
$db->prepare("INSERT INTO bank_accounts VALUES ('k2','f2','Sealed',?,'MAHB0000001','SAVINGS',0,NULL,1,'2027-09-01 00:00:00')")->execute([$sealed]);
putenv('MANDAL_EXPORT_APP_KEY=base64:' . base64_encode($key));
$db = null;
runExport("sqlite:$dir/missing.sqlite", $output, false);
check(!file_exists("$dir/missing.sqlite"), 'missing copy not created');
runExport('mysql:host=example.invalid;dbname=example', $output, false);
runExport($dsn, $output, false); // Source is still writable.
check(!file_exists($output), 'no output on rejected source');
chmod($path, 0400);
$before = hash_file('sha256', $path);
runExport($dsn, $output, true);
check((fileperms($output) & 0777) === 0600, 'output mode');
$json = file_get_contents($output);
check(!str_contains($json, 'excluded-field'), 'column allowlist');
$data = json_decode($json, true, flags: JSON_THROW_ON_ERROR);
$user = $data['users'][0];
check($user['id'] === '001' && $user['phone'] === '0123456789' && $user['full_name'] === 'संकलक', 'exact text');
check(password_verify('test-identity', $user['password']) && password_verify('3210', $user['security_pin']), 'bcrypt');
check($data['users'][1]['deleted_at'] === '2024-02-29T23:59:59+05:30' && $user['deleted_at'] === null, 'Indian wall-clock deletion');
check(array_column($data['mandals'], 'registration_paid_through') === ['2028-02-29', null], 'nullable registration');
check(array_column($data['mandal_members'], 'is_active') === [true, false]
    && array_column($data['mandal_members'], 'is_default') === [true, false]
    && array_column($data['mandal_members'], 'managed_login') === [true, false], 'boolean membership');
check(array_column($data['festivals'], 'is_locked') === [true, false, false], 'audit lock, missing audit, explicit unlock');
$festival = $data['festivals'][0];
check($festival['year'] === '2026' && $festival['budget_goal'] === '10000.51'
    && $festival['opening_balance'] === '-0.05' && $festival['start_date'] === '2026-09-01'
    && $festival['end_date'] === '2026-09-10', 'festival types and normalized dates');
$payments = $data['registration_payments'];
check(array_column($payments, 'amount_paise') === [10100, 10100, 9900, 10100]
    && $payments[0]['paid_at'] === '2025-01-02T03:04:05+05:30' && $payments[0]['period_end'] === null
    && $payments[2]['period_start'] === '2027-02-28' && $payments[2]['razorpay_order_id'] === ''
    && $payments[2]['apple_original_transaction_id'] === '10' && $payments[3]['deleted_at'] !== null, 'registration payments');
check($data['vargani_entries'][0]['amount'] === '500.1' && $data['vargani_entries'][0]['receipt_number'] === 1
    && $data['vargani_entries'][0]['created_at'] === '2027-09-01T23:30:00+05:30' && $data['vargani_entries'][1]['is_cancelled'] === true, 'donations');
check($data['expense_entries'][0]['date'] === '2027-09-03' && !str_contains($json, '99999.99')
    && array_column($data['account_deletion_requests'], 'id') === ['r1'], 'expenses, typed bank balance, web requests');
check(array_column($data['bank_accounts'], 'account_number') === ['123456789012', '000123456789'], 'decrypted account number');
foreach (['MANDAL_EXPORT_APP_KEY', 'MANDAL_EXPORT_APP_KEY=base64:' . base64_encode(str_repeat('x', 32))] as $wrong) {
    putenv($wrong);
    runExport($dsn, "$dir/no-key.json", false);
    check(!file_exists("$dir/no-key.json"), 'missing or wrong key refused');
}
putenv('MANDAL_EXPORT_APP_KEY=base64:' . base64_encode($key));
runExport($dsn, $output, false);
check(file_get_contents($output) === $json, 'no overwrite');
runExport($dsn, "$dir/repeat.json", true);
check(file_get_contents("$dir/repeat.json") === $json, 'repeatable bytes');
check(hash_file('sha256', $path) === $before, 'unchanged copy');

// Each invalid input is independent. Closing the WAL copy leaves only its main file.
foreach ([
    'wal' => 'PRAGMA journal_mode = WAL',
    'invalid-lock' => "UPDATE final_hisab_audits SET is_locked = NULL WHERE festival_id = 'f1'",
    'before-login-ownership' => 'ALTER TABLE mandal_members DROP COLUMN managed_login',
    'unknown-login-owner' => 'UPDATE mandal_members SET managed_login = NULL',
    'plaintext' => "UPDATE users SET password = 'plaintext-must-never-be-exported' WHERE id = '001'",
    'infinity' => "UPDATE mandals SET registration_paid_through = 'infinity'",
    'invalid-leap-day' => "UPDATE mandals SET registration_paid_through = '2027-02-29 00:00:00'",
    'relative' => "UPDATE festivals SET start_date = 'tomorrow'",
    'zero-year' => "UPDATE festivals SET start_date = '0000-01-01'",
    'invalid-day' => "UPDATE festivals SET end_date = '2027-04-31'",
    'not-midnight' => "UPDATE festivals SET end_date = '2027-09-10 00:00:01'",
    'invalid-amount' => "UPDATE registration_payments SET amount_paise = -1",
    'invalid-period' => "UPDATE registration_payments SET period_end = '2027-02-29'",
    'text-receipt' => "UPDATE vargani_entries SET receipt_number = 'A-1' WHERE id = 'v1'",
    'invalid-rupees' => "UPDATE expense_entries SET amount = 1.005",
    'null-date' => 'UPDATE festivals SET end_date = NULL',
] as $label => $sql) {
    $invalid = "$dir/$label.sqlite";
    copy($path, $invalid);
    chmod($invalid, 0600);
    $db = new PDO("sqlite:$invalid");
    $db->exec($sql);
    $db = null;
    chmod($invalid, 0400);
    if ($label === 'wal') {
        check(file_get_contents($invalid, false, null, 18, 2) === "\x02\x02", 'WAL fixture header');
    }
    check(glob("$invalid-*") === [], "no sidecars before $label");
    runExport("sqlite:$invalid", "$dir/invalid.json", false);
    check(glob("$invalid-*") === [], "no sidecars after $label");
    check(!file_exists("$dir/invalid.json"), "$label rejected");
}
echo "SQLite export tests passed\n";
