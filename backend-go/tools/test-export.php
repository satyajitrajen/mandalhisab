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
        [PHP_BINARY, __DIR__ . '/export-identity.php', '--offline-copy', $dsn, 'synthetic-v1', $output],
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
CREATE TABLE mandals(id TEXT, name TEXT, contact_number TEXT, registration_paid_through TEXT, deleted_at TEXT);
CREATE TABLE mandal_members(id TEXT, mandal_id TEXT, user_id TEXT, role TEXT, is_active INTEGER, is_default INTEGER);
CREATE TABLE festivals(id TEXT, mandal_id TEXT, name TEXT, year INTEGER, start_date TEXT, end_date TEXT,
    status TEXT, description TEXT, budget_goal DECIMAL(15,2), opening_balance DECIMAL(15,2));
CREATE TABLE final_hisab_audits(festival_id TEXT UNIQUE, is_locked INTEGER, pdf_report_url TEXT);

INSERT INTO users VALUES
('u2','Deleted',NULL,NULL,NULL,'$2y$04$ux6rQZVxfbQKLy9ntFtxWO9jbOBZX8Dw/marCOA4Rj9aaI6RYyQzW',NULL,'en','2024-02-29 23:59:59',NULL),
('001','संकलक','collector','0123456789',NULL,'$2y$04$ux6rQZVxfbQKLy9ntFtxWO9jbOBZX8Dw/marCOA4Rj9aaI6RYyQzW',
 '$2y$04$VZgDjhqG.UU/cdBqIsBlpuFe9UKORI8EDCk4YVUYP8DiUQcjKUSVu','mr',NULL,'excluded-field');
INSERT INTO mandals VALUES ('m1','गणेश','0123456789','2028-02-29 00:00:00',NULL),('m2','Old',NULL,NULL,'2024-01-01 00:00:00');
INSERT INTO mandal_members VALUES ('a','m1','001','COLLECTOR',1,1), ('b','m2','001','MEMBER',0,0);
INSERT INTO festivals VALUES
('f1','m1','Locked',2026,'2026-09-01 00:00:00','2026-09-10 00:00:00','COMPLETED',NULL,10000.51,-0.05),
('f2','m1','New',2027,'2027-09-01','2027-09-10','UPCOMING','Future',0,0),
('f3','m1','Unlocked',2025,'2025-09-01','2025-09-10','COMPLETED',NULL,0,0);
INSERT INTO final_hisab_audits VALUES ('f1',1,'excluded-field'),('f3',0,NULL);
SQL);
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
check($data['users'][1]['deleted_at'] === '2024-02-29T23:59:59+00:00' && $user['deleted_at'] === null, 'UTC deletion');
check(array_column($data['mandals'], 'registration_paid_through') === ['2028-02-29', null], 'nullable registration');
check(array_column($data['mandal_members'], 'is_active') === [true, false]
    && array_column($data['mandal_members'], 'is_default') === [true, false], 'boolean membership');
check(array_column($data['festivals'], 'is_locked') === [true, false, false], 'audit lock, missing audit, explicit unlock');
$festival = $data['festivals'][0];
check($festival['year'] === '2026' && $festival['budget_goal'] === '10000.51'
    && $festival['opening_balance'] === '-0.05' && $festival['start_date'] === '2026-09-01'
    && $festival['end_date'] === '2026-09-10', 'festival types and normalized dates');
runExport($dsn, $output, false);
check(file_get_contents($output) === $json, 'no overwrite');
runExport($dsn, "$dir/repeat.json", true);
check(file_get_contents("$dir/repeat.json") === $json, 'repeatable bytes');
check(hash_file('sha256', $path) === $before, 'unchanged copy');

// Each invalid input is independent. Closing the WAL copy leaves only its main file.
foreach ([
    'wal' => 'PRAGMA journal_mode = WAL',
    'invalid-lock' => "UPDATE final_hisab_audits SET is_locked = NULL WHERE festival_id = 'f1'",
    'plaintext' => "UPDATE users SET password = 'plaintext-must-never-be-exported' WHERE id = '001'",
    'infinity' => "UPDATE mandals SET registration_paid_through = 'infinity'",
    'invalid-leap-day' => "UPDATE mandals SET registration_paid_through = '2027-02-29 00:00:00'",
    'relative' => "UPDATE festivals SET start_date = 'tomorrow'",
    'zero-year' => "UPDATE festivals SET start_date = '0000-01-01'",
    'invalid-day' => "UPDATE festivals SET end_date = '2027-04-31'",
    'not-midnight' => "UPDATE festivals SET end_date = '2027-09-10 00:00:01'",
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
