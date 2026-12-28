CREATE TABLE receipt_books (
 id text PRIMARY KEY, festival_id text NOT NULL REFERENCES festivals,
 book_number text NOT NULL, first_no bigint NOT NULL CHECK(first_no>0),
 last_no bigint NOT NULL CHECK(last_no>=first_no AND last_no<=2147483647),
 next_no bigint NOT NULL CHECK(next_no BETWEEN first_no AND last_no+1),
 assigned_to text REFERENCES accounts, status text NOT NULL DEFAULT 'ACTIVE'
 CHECK(status IN ('ACTIVE','COMPLETED','LOST','CANCELLED')),
 UNIQUE(festival_id,book_number), UNIQUE(festival_id,id)
);
ALTER TABLE donations ADD COLUMN book_id text,
 ADD FOREIGN KEY (festival_id,book_id) REFERENCES receipt_books(festival_id,id);

ALTER TABLE festivals ADD COLUMN revision bigint NOT NULL DEFAULT 1;
CREATE TABLE hisab_versions (
 festival_id text REFERENCES festivals, revision bigint NOT NULL, totals jsonb NOT NULL,
 president text REFERENCES accounts, treasurer text REFERENCES accounts,
 president_at timestamptz, treasurer_at timestamptz,
 unlocked_by text REFERENCES accounts, unlocked_at timestamptz, reason text,
 PRIMARY KEY(festival_id,revision),
 CHECK(president <> treasurer)
);
-- A signature covers a particular revision. Pending items also affect closure.
CREATE FUNCTION bump_revision() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 UPDATE festivals SET revision=revision+1 WHERE id=NEW.festival_id;
 RETURN NEW;
END $$;
CREATE TRIGGER donation_revision AFTER INSERT OR UPDATE ON donations FOR EACH ROW EXECUTE FUNCTION bump_revision();
CREATE TRIGGER expense_revision AFTER INSERT OR UPDATE ON expenses FOR EACH ROW EXECUTE FUNCTION bump_revision();
CREATE TRIGGER handover_revision AFTER INSERT OR UPDATE ON cash_handovers FOR EACH ROW EXECUTE FUNCTION bump_revision();
CREATE TRIGGER book_revision AFTER INSERT OR UPDATE ON receipt_books FOR EACH ROW EXECUTE FUNCTION bump_revision();
CREATE TRIGGER ledger_revision AFTER INSERT ON ledger FOR EACH ROW EXECUTE FUNCTION bump_revision();
