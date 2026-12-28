ALTER TABLE memberships
    ADD COLUMN area text,
    ADD COLUMN joined_at timestamptz,
    -- Legacy memberships are imported with their existing account. Linking an
    -- independent account by phone must never grant control over its login.
    ADD COLUMN managed_login boolean NOT NULL DEFAULT true;

CREATE INDEX members_by_mandal ON memberships(mandal_id, joined_at DESC NULLS LAST, id);
CREATE INDEX member_receipts ON donations(festival_id,collector_id,created_at DESC) WHERE cancelled_at IS NULL;
CREATE INDEX member_expenses ON expenses(festival_id,author_id) WHERE state='PAID';
