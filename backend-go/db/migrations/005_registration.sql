ALTER TABLE mandals
 ADD COLUMN address text, ADD COLUMN city text, ADD COLUMN pincode text,
 ADD COLUMN ward_number text, ADD COLUMN registration_number text,
 ADD COLUMN established_year integer, ADD COLUMN upi_id text,
 ADD COLUMN created_by text REFERENCES accounts,
 ADD COLUMN created_at timestamptz;

-- Only a digest is stored. Expired rows are removed when the next one is issued.
CREATE TABLE password_resets (
 token_hash bytea PRIMARY KEY,
 account_id text NOT NULL REFERENCES accounts,
 created_at timestamptz NOT NULL DEFAULT now(),
 expires_at timestamptz NOT NULL
);
CREATE INDEX password_resets_account ON password_resets(account_id, created_at);

-- One App Store subscription can only ever pay for one mandal.
CREATE TABLE apple_subscriptions (
 original_transaction_id text PRIMARY KEY,
 mandal_id text NOT NULL REFERENCES mandals,
 account_id text NOT NULL REFERENCES accounts
);
CREATE TABLE registration_payments (
 id text PRIMARY KEY,
 mandal_id text NOT NULL REFERENCES mandals,
 account_id text NOT NULL REFERENCES accounts,
 gateway text NOT NULL CHECK (gateway IN ('RAZORPAY','APPLE')),
 razorpay_order_id text UNIQUE,
 razorpay_payment_id text UNIQUE,
 apple_transaction_id text UNIQUE,
 apple_original_id text REFERENCES apple_subscriptions,
 amount_paise bigint NOT NULL CHECK (amount_paise >= 0),
 currency text NOT NULL,
 status text NOT NULL CHECK (status IN ('CREATED','PAID','REFUNDED')),
 period_start date, period_end date, paid_at timestamptz,
 created_at timestamptz NOT NULL DEFAULT now(),
 CHECK ((gateway='RAZORPAY' AND razorpay_order_id IS NOT NULL AND apple_transaction_id IS NULL)
     OR (gateway='APPLE' AND apple_transaction_id IS NOT NULL AND apple_original_id IS NOT NULL AND razorpay_order_id IS NULL)),
 CHECK (status<>'PAID' OR (paid_at IS NOT NULL AND period_end IS NOT NULL))
);
-- Concurrent checkouts share one open order, so nobody is asked to pay twice.
CREATE UNIQUE INDEX open_registration_order ON registration_payments(mandal_id,amount_paise,currency)
 WHERE status='CREATED';
CREATE INDEX registration_payments_mandal ON registration_payments(mandal_id,created_at DESC);
