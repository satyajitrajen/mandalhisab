-- UNCONFIRMED: a Laravel order whose result was never confirmed. The payer may
-- have been charged, so Go asks Razorpay before offering a new payment. These
-- orders are never offered again.
ALTER TABLE registration_payments DROP CONSTRAINT registration_payments_status_check;
ALTER TABLE registration_payments ADD CONSTRAINT registration_payments_status_check
 CHECK (status IN ('CREATED','UNCONFIRMED','PAID','REFUNDED'));

-- Razorpay payments from before yearly registration have no period.
ALTER TABLE registration_payments DROP CONSTRAINT registration_payments_check1;
ALTER TABLE registration_payments ADD CONSTRAINT paid_registration_details
 CHECK (status<>'PAID' OR (paid_at IS NOT NULL AND (period_end IS NOT NULL OR gateway='RAZORPAY')));
