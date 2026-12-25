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

function openCopy(string $dsn): PDO
{
    $options = [
        PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION,
        PDO::ATTR_DEFAULT_FETCH_MODE => PDO::FETCH_ASSOC,
        PDO::ATTR_STRINGIFY_FETCHES => true,
    ];
    if (str_starts_with($dsn, 'sqlite:/')) {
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
    if (!preg_match('~\Amysql:unix_socket=(/[^;\r\n]+);dbname=([A-Za-z0-9_]+)\z~', $dsn, $parts)
        || filetype($parts[1]) !== 'socket' || stream_isatty(STDIN)) {
        throw new RuntimeException();
    }
    $password = fgets(STDIN);
    if ($password === false) {
        throw new RuntimeException();
    }
    $db = new PDO("mysql:host=localhost;unix_socket={$parts[1]};dbname={$parts[2]};charset=utf8mb4",
        'mandal_export', rtrim($password, "\r\n"), $options);
    $db->exec("SET SESSION time_zone = '+00:00'");
    $db->exec('SET TRANSACTION ISOLATION LEVEL REPEATABLE READ');
    $db->exec('START TRANSACTION WITH CONSISTENT SNAPSHOT, READ ONLY');
    return $db;
}

// The selected columns form an allowlist. Keep the ordering stable for the importer digest.
const QUERIES = [
    'users' => 'SELECT id, full_name, username, phone, email, password, security_pin,
                       default_language, deleted_at FROM users ORDER BY id',
    'mandals' => 'SELECT id, name, contact_number, registration_paid_through, deleted_at
                  FROM mandals ORDER BY id',
    'mandal_members' => 'SELECT id, mandal_id, user_id, role, is_active, is_default
                         FROM mandal_members ORDER BY id',
    'festivals' => 'SELECT f.id, f.mandal_id, f.name, f.year, f.start_date, f.end_date,
                           f.status, f.description, CAST(f.budget_goal AS CHAR) AS budget_goal,
                           CAST(f.opening_balance AS CHAR) AS opening_balance,
                           CASE WHEN a.festival_id IS NULL THEN 0 ELSE a.is_locked END AS is_locked
                    FROM festivals f LEFT JOIN final_hisab_audits a ON a.festival_id = f.id
                    ORDER BY f.id',
];

function convertRow(array $row): array
{
    foreach ($row as $field => $value) {
        switch ($field) {
            case 'is_active':
            case 'is_default':
            case 'is_locked':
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
            case 'deleted_at':
                if ($value !== null) {
                    // MySQL TIMESTAMP is read in UTC. SQLite test copies must also use UTC.
                    $time = DateTimeImmutable::createFromFormat('!Y-m-d H:i:s', $value, new DateTimeZone('UTC'));
                    if (!$time || $time->format('Y-m-d H:i:s') !== $value) {
                        throw new RuntimeException();
                    }
                    $row[$field] = $time->format(DATE_ATOM);
                }
                break;
            case 'budget_goal':
            case 'opening_balance':
                if (!preg_match('~\A-?[0-9]+(?:\.[0-9]{1,2})?\z~', $value)) {
                    throw new RuntimeException();
                }
                break;
            case 'username':
            case 'phone':
            case 'contact_number':
            case 'email':
            case 'description':
                $row[$field] = $value ?? '';
                break;
            case 'registration_paid_through':
            case 'start_date':
            case 'end_date':
                if ($field === 'registration_paid_through' && $value === null) {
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

if ($argc !== 5 || $argv[1] !== '--offline-copy'
    || !preg_match('~\A[A-Za-z0-9_.-]{1,128}\z~', $argv[3]) || !str_starts_with($argv[4], '/')) {
    fwrite(STDERR, "Usage: php export-identity.php --offline-copy DSN SOURCE_KEY /absolute/new.json\n");
    exit(2);
}

$stage = 'opening offline copy';
try {
    $db = openCopy($argv[2]);
    $snapshot = ['source_key' => $argv[3]];
    foreach (QUERIES as $table => $query) {
        $stage = "reading $table";
        $snapshot[$table] = [];
        foreach ($db->query($query) as $index => $row) {
            $stage = "reading $table row " . ($index + 1);
            $snapshot[$table][] = convertRow($row);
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
