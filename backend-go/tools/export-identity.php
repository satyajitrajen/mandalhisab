<?php
declare(strict_types=1);

// CLI only. Do not bootstrap Laravel or use application connection defaults.
if (PHP_SAPI !== 'cli') {
    exit(1);
}
ini_set('display_errors', '0');
ini_set('log_errors', '0');
umask(0077);
set_error_handler(static function (): never {
    throw new RuntimeException('I/O error');
});

function openCopy(string $dsn, ?string $mysqlZone): PDO
{
    $options = [
        PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION,
        PDO::ATTR_DEFAULT_FETCH_MODE => PDO::FETCH_ASSOC,
        PDO::ATTR_STRINGIFY_FETCHES => true,
    ];
    if (str_starts_with($dsn, 'sqlite:/') && $mysqlZone === null) {
        $path = substr($dsn, strlen('sqlite:'));
        if (!is_file($path) || is_link($path) || (fileperms($path) & 0222) !== 0) {
            throw new RuntimeException();
        }
        foreach (['-wal', '-shm', '-journal'] as $suffix) {
            if (file_exists($path . $suffix)) {
                throw new RuntimeException();
            }
        }
        // Even a read-only connection can create sidecars for a closed WAL
        // database. Require rollback journal read/write versions before PDO.
        if (file_get_contents($path, false, null, 18, 2) !== "\x01\x01") {
            throw new RuntimeException();
        }
        // PHP 8.4 introduced driver-specific PDO classes.
        if (PHP_VERSION_ID >= 80400) {
            $options[Pdo\Sqlite::ATTR_OPEN_FLAGS] = Pdo\Sqlite::OPEN_READONLY;
        } else {
            $options[PDO::SQLITE_ATTR_OPEN_FLAGS] = PDO::SQLITE_OPEN_READONLY;
        }
        $db = new PDO($dsn, null, null, $options);
        $db->exec('PRAGMA query_only = ON');
        $db->beginTransaction();
        return $db;
    }

    // Construct the actual DSN here. Never accept hosts, ports, credentials or extra options.
    if ($mysqlZone === null || !preg_match('~\A[+-](0[0-9]|1[0-4]):[0-5][0-9]\z~', $mysqlZone)
        || !preg_match('~\Amysql:unix_socket=(/[^;\r\n]+);dbname=([A-Za-z0-9_]+)\z~', $dsn, $parts)
        || filetype($parts[1]) !== 'socket' || stream_isatty(STDIN)) {
        throw new RuntimeException();
    }
    $password = fgets(STDIN);
    if ($password === false) {
        throw new RuntimeException();
    }
    $db = new PDO("mysql:host=localhost;unix_socket={$parts[1]};dbname={$parts[2]};charset=utf8mb4",
        'mandal_export', rtrim($password, "\r\n"), $options);
    // Laravel wrote local wall-clock text. Reading TIMESTAMP columns back in the
    // zone its sessions used returns that same text.
    $db->exec("SET SESSION time_zone = '$mysqlZone'");
    $db->exec('SET TRANSACTION ISOLATION LEVEL REPEATABLE READ');
    $db->exec('START TRANSACTION WITH CONSISTENT SNAPSHOT, READ ONLY');
    return $db;
}

// The selected columns form an allowlist. Keep the ordering stable for the importer digest.
const QUERIES = [
    'users' => 'SELECT id, full_name, username, phone, email, password, security_pin,
                       default_language, deleted_at FROM users ORDER BY id',
    'mandals' => 'SELECT id, name, registration_number, established_year, address, city, pincode, ward_number,
                         contact_number, logo_url, upi_id, registration_paid_through, deleted_at
                  FROM mandals ORDER BY id',
    'mandal_members' => 'SELECT id, mandal_id, user_id, role, is_active, is_default, managed_login, area, joined_at
                         FROM mandal_members ORDER BY id',
    'festivals' => 'SELECT f.id, f.mandal_id, f.name, f.year, f.start_date, f.end_date,
                           f.status, f.description, CAST(f.budget_goal AS CHAR) AS budget_goal,
                           CAST(f.opening_balance AS CHAR) AS opening_balance,
                           CASE WHEN a.festival_id IS NULL THEN 0 ELSE a.is_locked END AS is_locked
                    FROM festivals f LEFT JOIN final_hisab_audits a ON a.festival_id = f.id
                    ORDER BY f.id',
    'registration_payments' => 'SELECT id, mandal_id, user_id, gateway, razorpay_order_id, razorpay_payment_id,
                                       apple_transaction_id, apple_original_transaction_id, amount_paise,
                                       currency, status, paid_at, period_start, period_end, created_at, deleted_at
                                FROM registration_payments ORDER BY id',
    'mandal_areas' => 'SELECT id, mandal_id, name, ward_number, created_at FROM mandal_areas ORDER BY id',
    'receipt_books' => 'SELECT id, festival_id, book_number, start_number, end_number, assigned_to_user_id, status, used_count
                        FROM receipt_books ORDER BY id',
    'vargani_entries' => 'SELECT id, festival_id, receipt_number, donor_name, mobile_number, CAST(amount AS CHAR) AS amount,
                                 payment_mode, area, address, collector_id, receipt_book_id, notes, is_cancelled,
                                 cancelled_at, client_uuid, signature_url, created_at
                          FROM vargani_entries ORDER BY id',
    'expense_entries' => 'SELECT id, festival_id, title, category, CAST(amount AS CHAR) AS amount, payment_mode, paid_to, date,
                                 status, bill_url, bill_pending_reason, notes, created_by_user_id, client_uuid, created_at
                          FROM expense_entries ORDER BY id',
    'cash_handovers' => 'SELECT id, festival_id, client_uuid, from_user_id, to_user_id, CAST(amount AS CHAR) AS amount, status,
                                verified_at, created_at FROM cash_handovers ORDER BY id',
    'other_income' => 'SELECT id, festival_id, title, CAST(amount AS CHAR) AS amount, date, notes, created_by_user_id, created_at
                       FROM other_income ORDER BY id',
    'bank_accounts' => 'SELECT id, festival_id, bank_name, account_number, ifsc, account_type, upi_id, is_active, created_at
                        FROM bank_accounts ORDER BY id',
    'fund_transfers' => 'SELECT id, festival_id, from_bucket, to_bucket, bank_account_id, CAST(amount AS CHAR) AS amount, notes,
                                created_by_user_id, created_at FROM fund_transfers ORDER BY id',
    'festival_balances' => 'SELECT festival_id, CAST(cash_treasurer AS CHAR) AS cash_treasurer, CAST(cash_collectors AS CHAR) AS cash_collectors,
                                   CAST(bank AS CHAR) AS bank, CAST(upi AS CHAR) AS upi FROM festival_balances ORDER BY festival_id',
    'receipt_sequences' => 'SELECT festival_id, next_number FROM receipt_sequences ORDER BY festival_id',
    'final_hisab_audits' => 'SELECT festival_id, president_user_id, president_signed_at, treasurer_user_id, treasurer_signed_at
                             FROM final_hisab_audits ORDER BY festival_id',
    'account_deletion_requests' => "SELECT id, user_id, scheduled_for, created_at FROM account_deletion_requests
                                    WHERE source = 'APP' AND status = 'PENDING' ORDER BY id",
];

// Laravel encrypts bank account numbers (AES-256-CBC, then HMAC-SHA256).
// The key comes only from MANDAL_EXPORT_APP_KEY and is the live APP_KEY.
function decryptText(string $value): string
{
    $payload = json_decode((string) base64_decode($value, true), true);
    if (!is_array($payload) || !isset($payload['iv'], $payload['value'], $payload['mac'])) {
        if (strlen($value) > 50) { // Laravel accepts at most 50 characters.
            throw new RuntimeException();
        }
        return $value;
    }
    $key = getenv('MANDAL_EXPORT_APP_KEY');
    if (!is_string($key) || !str_starts_with($key, 'base64:')) {
        throw new RuntimeException();
    }
    $key = base64_decode(substr($key, 7), true);
    if ($key === false || strlen($key) !== 32
        || !hash_equals(hash_hmac('sha256', $payload['iv'] . $payload['value'], $key), $payload['mac'])) {
        throw new RuntimeException();
    }
    $text = openssl_decrypt($payload['value'], 'aes-256-cbc', $key, 0, base64_decode($payload['iv'], true));
    if ($text === false) {
        throw new RuntimeException();
    }
    return $text;
}

function convertRow(array $row, DateTimeZone $zone): array
{
    foreach ($row as $field => $value) {
        switch ($field) {
            case 'is_active':
            case 'is_default':
            case 'managed_login':
            case 'is_locked':
            case 'is_cancelled':
                $row[$field] = match ($value) {
                    '1' => true,
                    '0' => false,
                    default => throw new RuntimeException(),
                };
                break;
            case 'password':
            case 'security_pin':
                if ($field === 'security_pin' && $value === null) {
                    $row[$field] = '';
                } elseif (!preg_match('~\A\$2[aby]\$(0[4-9]|1[0-6])\$[./A-Za-z0-9]{53}\z~', $value)) {
                    throw new RuntimeException();
                }
                break;
            case 'paid_at':
            case 'created_at':
            case 'joined_at':
            case 'deleted_at':
            case 'cancelled_at':
            case 'verified_at':
            case 'president_signed_at':
            case 'treasurer_signed_at':
            case 'scheduled_for':
                if ($value !== null) {
                    $time = DateTimeImmutable::createFromFormat('!Y-m-d H:i:s', $value, $zone);
                    if (!$time || $time->format('Y-m-d H:i:s') !== $value) {
                        throw new RuntimeException();
                    }
                    $row[$field] = $time->format(DATE_ATOM);
                }
                break;
            case 'start_number':
            case 'end_number':
            case 'used_count':
            case 'next_number':
            case 'receipt_number':
            case 'amount_paise':
                if (!preg_match('~\A[0-9]{1,10}\z~', $value ?? '')) {
                    throw new RuntimeException();
                }
                $row[$field] = (int) $value;
                break;
            case 'budget_goal':
            case 'opening_balance':
            case 'amount':
            case 'cash_treasurer':
            case 'cash_collectors':
            case 'bank':
            case 'upi':
                if (!preg_match('~\A-?[0-9]+(?:\.[0-9]{1,2})?\z~', $value ?? '')) {
                    throw new RuntimeException();
                }
                break;
            case 'account_number':
                $row[$field] = decryptText($value ?? '');
                break;
            case 'established_year':
            case 'client_uuid':
            case 'registration_number':
            case 'ward_number':
            case 'logo_url':
            case 'upi_id':
            case 'address':
            case 'city':
            case 'pincode':
            case 'mobile_number':
            case 'notes':
            case 'paid_to':
            case 'bill_url':
            case 'bill_pending_reason':
            case 'signature_url':
            case 'assigned_to_user_id':
            case 'receipt_book_id':
            case 'bank_account_id':
            case 'president_user_id':
            case 'treasurer_user_id':
            case 'razorpay_order_id':
            case 'razorpay_payment_id':
            case 'apple_transaction_id':
            case 'apple_original_transaction_id':
            case 'username':
            case 'phone':
            case 'contact_number':
            case 'email':
            case 'area':
            case 'description':
                $row[$field] = $value ?? '';
                break;
            case 'registration_paid_through':
            case 'period_start':
            case 'period_end':
            case 'start_date':
            case 'end_date':
            case 'date':
                if (!in_array($field, ['start_date', 'end_date', 'date'], true) && $value === null) {
                    break;
                }
                // Laravel may persist a date cast at midnight on SQLite.
                if (!is_string($value)
                    || !preg_match('~\A([0-9]{4})-([0-9]{2})-([0-9]{2})(?: 00:00:00)?\z~', $value, $date)
                    || !checkdate((int) $date[2], (int) $date[3], (int) $date[1])) {
                    throw new RuntimeException();
                }
                $row[$field] = substr($value, 0, 10);
                break;
            default:
                if ($value === null) {
                    throw new RuntimeException();
                }
        }
    }
    return $row;
}

if (($argc !== 6 && $argc !== 7) || $argv[1] !== '--offline-copy'
    || !preg_match('~\A[A-Za-z0-9_.-]{1,128}\z~', $argv[3]) || !str_starts_with($argv[4], '/')
    || !in_array($argv[5], DateTimeZone::listIdentifiers(), true)) {
    fwrite(STDERR, "Usage: php export-identity.php --offline-copy DSN SOURCE_KEY /absolute/new.json APP_TIMEZONE [MYSQL_SESSION_ZONE]\n");
    exit(2);
}

$stage = 'opening offline copy';
try {
    $db = openCopy($argv[2], $argv[6] ?? null);
    $zone = new DateTimeZone($argv[5]);
    $snapshot = ['source_key' => $argv[3]];
    foreach (QUERIES as $table => $query) {
        $stage = "reading $table";
        $snapshot[$table] = [];
        foreach ($db->query($query) as $index => $row) {
            $stage = "reading $table row " . ($index + 1);
            $snapshot[$table][] = convertRow($row, $zone);
        }
        if ($table === 'users' && !$snapshot[$table]) {
            throw new RuntimeException();
        }
    }
    $db->rollBack();
    $stage = 'encoding snapshot';
    $json = json_encode($snapshot, JSON_THROW_ON_ERROR | JSON_UNESCAPED_UNICODE) . "\n";
    $stage = 'creating new private output';
    $file = fopen($argv[4], 'xb');
    try {
        if (fwrite($file, $json) !== strlen($json) || !fflush($file)) {
            throw new RuntimeException();
        }
        fclose($file);
    } catch (Throwable $error) {
        unlink($argv[4]);
        throw $error;
    }
} catch (Throwable) {
    // Driver errors and traces can contain SQL, paths, credentials and personal data.
    fwrite(STDERR, "Export failed while $stage. See tools/README.md for requirements.\n");
    exit(1);
}
