-- Why a receipt was cancelled. Receipts cancelled in Laravel have no reason.
ALTER TABLE donations ADD COLUMN cancel_reason text;
