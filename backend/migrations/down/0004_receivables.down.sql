DROP TABLE IF EXISTS fin_receipt;
DROP INDEX IF EXISTS uq_statement_owner_period_active;
ALTER TABLE fin_statement DROP CONSTRAINT IF EXISTS chk_paid_range;
ALTER TABLE fin_statement DROP COLUMN IF EXISTS due_date, DROP COLUMN IF EXISTS paid_amount;
ALTER TABLE fin_statement ADD CONSTRAINT fin_statement_owner_id_period_key UNIQUE (owner_id, period);
