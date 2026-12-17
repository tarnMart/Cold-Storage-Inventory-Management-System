ALTER TABLE base_sku DROP COLUMN IF EXISTS status;
ALTER TABLE fin_handling_charge DROP COLUMN IF EXISTS statement_id;
DROP TABLE IF EXISTS fin_statement;
