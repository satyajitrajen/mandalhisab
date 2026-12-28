CREATE TABLE areas (
 id text PRIMARY KEY,
 mandal_id text NOT NULL REFERENCES mandals,
 name text NOT NULL CHECK (name <> ''),
 ward_number text,
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX areas_mandal ON areas(mandal_id, name);

-- Attachments live beside the records they prove, so one backup covers both.
CREATE TABLE files (
 id text PRIMARY KEY,
 mandal_id text NOT NULL REFERENCES mandals,
 content_type text NOT NULL CHECK (content_type IN ('image/png','image/jpeg','application/pdf')),
 content bytea NOT NULL CHECK (octet_length(content) BETWEEN 1 AND 5242880),
 created_by text NOT NULL REFERENCES accounts,
 created_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE mandals ADD COLUMN logo_file text REFERENCES files;

ALTER TABLE donations
 ADD COLUMN mobile text, ADD COLUMN address text, ADD COLUMN notes text,
 ADD COLUMN signature_file text REFERENCES files;

ALTER TABLE expenses
 ADD COLUMN category text NOT NULL DEFAULT 'MISCELLANEOUS' CHECK (category IN
  ('STAGE_MANDAP','SOUND_LIGHTING','MURTI_DECORATION','POOJA_PRASAD','SECURITY_LOGISTICS','MISCELLANEOUS')),
 ADD COLUMN paid_to text, ADD COLUMN spent_on date, ADD COLUMN notes text,
 ADD COLUMN bill_file text REFERENCES files, ADD COLUMN bill_pending_reason text,
 ADD COLUMN edits integer NOT NULL DEFAULT 0;
UPDATE expenses SET spent_on=(created_at AT TIME ZONE 'Asia/Kolkata')::date;
ALTER TABLE expenses ALTER COLUMN spent_on SET NOT NULL,
 ALTER COLUMN spent_on SET DEFAULT (now() AT TIME ZONE 'Asia/Kolkata')::date;

CREATE TABLE other_income (
 id text PRIMARY KEY,
 festival_id text NOT NULL REFERENCES festivals,
 author_id text NOT NULL REFERENCES accounts,
 client_id text NOT NULL,
 title text NOT NULL,
 amount_paise bigint NOT NULL CHECK (amount_paise > 0),
 payment_mode text NOT NULL CHECK (payment_mode IN ('CASH','UPI','CHEQUE','NET_BANKING')),
 received_on date NOT NULL,
 notes text,
 created_at timestamptz NOT NULL DEFAULT now(),
 UNIQUE (festival_id, client_id)
);
-- An account is an address for bank money. Its amount is the ledger's bank
-- balance, never a number somebody typed.
CREATE TABLE bank_accounts (
 id text PRIMARY KEY,
 festival_id text NOT NULL REFERENCES festivals,
 bank_name text NOT NULL,
 account_number text NOT NULL,
 ifsc text NOT NULL,
 account_type text NOT NULL CHECK (account_type IN ('CURRENT','SAVINGS','FIXED_DEPOSIT')),
 upi_id text,
 active boolean NOT NULL DEFAULT true,
 created_at timestamptz NOT NULL DEFAULT now(),
 UNIQUE (festival_id, id)
);
CREATE INDEX bank_accounts_festival ON bank_accounts(festival_id);
-- Collector cash moves only through a verified handover. Laravel also allowed
-- transfers from and to it, so imported history may name that bucket.
CREATE TABLE fund_transfers (
 id text PRIMARY KEY,
 festival_id text NOT NULL REFERENCES festivals,
 author_id text NOT NULL REFERENCES accounts,
 client_id text NOT NULL,
 from_bucket text NOT NULL CHECK (from_bucket IN ('CASH_TREASURER','CASH_COLLECTORS','BANK','UPI')),
 to_bucket text NOT NULL CHECK (to_bucket IN ('CASH_TREASURER','CASH_COLLECTORS','BANK','UPI') AND to_bucket <> from_bucket),
 bank_account_id text,
 amount_paise bigint NOT NULL CHECK (amount_paise > 0),
 notes text,
 created_at timestamptz NOT NULL DEFAULT now(),
 UNIQUE (festival_id, client_id),
 FOREIGN KEY (festival_id, bank_account_id) REFERENCES bank_accounts(festival_id, id)
);
CREATE TRIGGER income_revision AFTER INSERT OR UPDATE ON other_income FOR EACH ROW EXECUTE FUNCTION bump_revision();
CREATE TRIGGER transfer_revision AFTER INSERT OR UPDATE ON fund_transfers FOR EACH ROW EXECUTE FUNCTION bump_revision();

ALTER TABLE ledger DROP CONSTRAINT ledger_kind_check;
ALTER TABLE ledger ADD CONSTRAINT ledger_kind_check CHECK (kind IN
 ('OPENING','DONATION','REVERSAL','HANDOVER','EXPENSE','EXPENSE_EDIT','INCOME','TRANSFER'));

CREATE OR REPLACE VIEW festival_totals AS
SELECT f.id AS festival_id, f.budget_paise, f.opening_paise,
       d.collection_paise, d.receipt_count, e.paid_expenses_paise,
       f.opening_paise + d.collection_paise + i.other_income_paise - e.paid_expenses_paise AS closing_paise,
       i.other_income_paise
FROM festivals f JOIN balances b ON b.festival_id=f.id
CROSS JOIN LATERAL (
    SELECT coalesce(sum(amount_paise),0) AS collection_paise, count(*) AS receipt_count
    FROM donations WHERE festival_id=f.id AND cancelled_at IS NULL
) d
CROSS JOIN LATERAL (
    SELECT coalesce(sum(amount_paise),0) AS paid_expenses_paise
    FROM expenses WHERE festival_id=f.id AND state='PAID'
) e
CROSS JOIN LATERAL (
    SELECT coalesce(sum(amount_paise),0) AS other_income_paise
    FROM other_income WHERE festival_id=f.id
) i;

CREATE TABLE notifications (
 id text PRIMARY KEY,
 account_id text NOT NULL REFERENCES accounts,
 mandal_id text NOT NULL REFERENCES mandals,
 festival_id text NOT NULL REFERENCES festivals,
 kind text NOT NULL,
 title text NOT NULL,
 body text NOT NULL,
 reference_id text NOT NULL,
 read_at timestamptz,
 push_claimed_at timestamptz,
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX notifications_account ON notifications(account_id, created_at DESC, id);
CREATE INDEX notifications_push ON notifications(created_at) WHERE push_claimed_at IS NULL;

-- Rotating a session carries its device along. Ending one, by logout or a
-- password change, also stops its notifications.
CREATE TABLE device_tokens (
 token text PRIMARY KEY,
 session_hash bytea NOT NULL UNIQUE REFERENCES sessions(access_hash) ON UPDATE CASCADE ON DELETE CASCADE,
 platform text NOT NULL CHECK (platform IN ('android','ios','web','windows','macos','linux','fuchsia'))
);

CREATE TABLE account_deletions (
 id text PRIMARY KEY,
 source text NOT NULL CHECK (source IN ('APP','WEB')),
 account_id text REFERENCES accounts,
 contact text, mandal_name text, reason text,
 status text NOT NULL DEFAULT 'PENDING' CHECK (status IN ('PENDING','CANCELLED','COMPLETED')),
 scheduled_for timestamptz NOT NULL,
 closed_at timestamptz,
 created_at timestamptz NOT NULL DEFAULT now(),
 -- Web requests carry no proof of identity, so they are only a note for staff.
 CHECK (source='WEB' OR account_id IS NOT NULL)
);
CREATE UNIQUE INDEX pending_account_deletion ON account_deletions(account_id) WHERE source='APP' AND status='PENDING';
