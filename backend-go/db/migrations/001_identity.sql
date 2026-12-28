CREATE TABLE accounts (
    id text PRIMARY KEY CHECK (id <> ''),
    full_name text NOT NULL CHECK (full_name <> ''),
    username text, phone text, email text,
    password_hash text NOT NULL,
    pin_hash text,
    language text NOT NULL DEFAULT 'en' CHECK(language IN ('en','mr')),
    deleted_at timestamptz
);
-- One namespace for all identifiers. A username must never shadow another user's phone.
CREATE TABLE login_identifiers (
    identifier text PRIMARY KEY CHECK (identifier <> ''),
    account_id text NOT NULL REFERENCES accounts
);
CREATE INDEX login_by_account ON login_identifiers(account_id);

CREATE TABLE mandals (
    id text PRIMARY KEY CHECK (id <> ''),
    name text NOT NULL CHECK (name <> ''),
    contact_number text,
    paid_through date,
    deleted_at timestamptz
);
CREATE TABLE memberships (
    id text PRIMARY KEY CHECK (id <> ''),
    mandal_id text NOT NULL REFERENCES mandals,
    account_id text NOT NULL REFERENCES accounts,
    role text NOT NULL CHECK (role IN ('ADMIN','TREASURER','SUPER_ADMIN','COLLECTOR','MEMBER')),
    active boolean NOT NULL,
    preferred boolean NOT NULL,
    UNIQUE (account_id,mandal_id)
);
CREATE UNIQUE INDEX preferred_membership ON memberships(account_id) WHERE preferred AND active;
CREATE TABLE festivals (
    id text PRIMARY KEY CHECK (id <> ''),
    mandal_id text NOT NULL REFERENCES mandals,
    name text NOT NULL CHECK (name <> ''),
    year text NOT NULL,
    start_date date NOT NULL,
    end_date date NOT NULL CHECK (end_date >= start_date),
    status text NOT NULL CHECK(status IN ('ACTIVE','COMPLETED','UPCOMING')),
    description text,
    budget_paise bigint NOT NULL DEFAULT 0 CHECK (budget_paise >= 0),
    opening_paise bigint NOT NULL DEFAULT 0,
    locked boolean NOT NULL DEFAULT false,
    UNIQUE (mandal_id,id)
);
CREATE TABLE sessions (
    access_hash bytea PRIMARY KEY,
    refresh_hash bytea NOT NULL UNIQUE,
    account_id text NOT NULL REFERENCES accounts,
    expires_at timestamptz NOT NULL,
    refresh_until timestamptz NOT NULL
);
CREATE INDEX sessions_account ON sessions(account_id);
CREATE TABLE imports (
    source_key text PRIMARY KEY,
    digest bytea NOT NULL,
    imported_at timestamptz NOT NULL DEFAULT now()
);
