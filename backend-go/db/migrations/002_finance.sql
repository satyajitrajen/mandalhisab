CREATE TABLE balances (
    festival_id text PRIMARY KEY REFERENCES festivals,
    collector_cash bigint NOT NULL DEFAULT 0,
    treasurer_cash bigint NOT NULL DEFAULT 0,
    bank bigint NOT NULL DEFAULT 0,
    upi bigint NOT NULL DEFAULT 0,
    next_receipt bigint NOT NULL DEFAULT 1 CHECK (next_receipt > 0)
);
CREATE TABLE donations (
    id text PRIMARY KEY,
    festival_id text NOT NULL REFERENCES festivals,
    collector_id text NOT NULL REFERENCES accounts,
    client_id text NOT NULL,
    donor_name text NOT NULL,
    area text NOT NULL,
    amount_paise bigint NOT NULL CHECK(amount_paise>0),
    payment_mode text NOT NULL CHECK(payment_mode IN ('CASH','UPI','CHEQUE','NET_BANKING')),
    receipt_number bigint NOT NULL,
    cancelled_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE(festival_id,client_id), UNIQUE(festival_id,receipt_number)
);
CREATE TABLE cash_handovers (
    id text PRIMARY KEY,
    festival_id text NOT NULL REFERENCES festivals,
    sender_id text NOT NULL REFERENCES accounts,
    recipient_id text NOT NULL REFERENCES accounts CHECK (sender_id <> recipient_id),
    client_id text NOT NULL,
    amount_paise bigint NOT NULL CHECK(amount_paise>0),
    state text NOT NULL DEFAULT 'PENDING' CHECK(state IN ('PENDING','ACCEPTED','REJECTED')),
    created_at timestamptz NOT NULL DEFAULT now(),
    decided_at timestamptz,
    UNIQUE(festival_id,client_id)
);
CREATE TABLE expenses (
    id text PRIMARY KEY,
    festival_id text NOT NULL REFERENCES festivals,
    author_id text NOT NULL REFERENCES accounts,
    client_id text NOT NULL,
    title text NOT NULL,
    amount_paise bigint NOT NULL CHECK(amount_paise>0),
    payment_mode text NOT NULL CHECK(payment_mode IN ('CASH','UPI','CHEQUE','NET_BANKING')),
    initial_state text NOT NULL CHECK (initial_state IN ('PENDING','PAID')),
    state text NOT NULL CHECK (state IN ('PENDING','PAID')),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE(festival_id,client_id)
);
CREATE TABLE ledger (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    festival_id text NOT NULL REFERENCES festivals,
    actor_id text NOT NULL REFERENCES accounts,
    kind text NOT NULL CHECK(kind IN ('DONATION','REVERSAL','HANDOVER','EXPENSE')),
    reference_id text NOT NULL,
    collector_delta bigint NOT NULL DEFAULT 0,
    treasurer_delta bigint NOT NULL DEFAULT 0,
    bank_delta bigint NOT NULL DEFAULT 0,
    upi_delta bigint NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE(kind,reference_id)
);
CREATE INDEX ledger_festival ON ledger(festival_id,id);
CREATE INDEX pending_inbox ON cash_handovers(festival_id,recipient_id,created_at,id) WHERE state='PENDING';
CREATE INDEX collector_donations ON donations(festival_id,collector_id) WHERE payment_mode='CASH' AND cancelled_at IS NULL;
CREATE INDEX collector_handovers ON cash_handovers(festival_id,sender_id) WHERE state<>'REJECTED';

-- Only festivals with an initialized ledger have a financial summary.
CREATE VIEW festival_totals AS
SELECT f.id AS festival_id, f.budget_paise, f.opening_paise,
       d.collection_paise, d.receipt_count, e.paid_expenses_paise,
       f.opening_paise + d.collection_paise - e.paid_expenses_paise AS closing_paise
FROM festivals f JOIN balances b ON b.festival_id=f.id
CROSS JOIN LATERAL (
    SELECT coalesce(sum(amount_paise),0) AS collection_paise, count(*) AS receipt_count
    FROM donations WHERE festival_id=f.id AND cancelled_at IS NULL
) d
CROSS JOIN LATERAL (
    SELECT coalesce(sum(amount_paise),0) AS paid_expenses_paise
    FROM expenses WHERE festival_id=f.id AND state='PAID'
) e;
