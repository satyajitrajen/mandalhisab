-- Laravel let a person hand cash to themselves. Those records are kept, but
-- one can never wait for approval.
ALTER TABLE cash_handovers DROP CONSTRAINT cash_handovers_check;
ALTER TABLE cash_handovers ADD CONSTRAINT cash_handovers_check CHECK (sender_id <> recipient_id OR state <> 'PENDING');
