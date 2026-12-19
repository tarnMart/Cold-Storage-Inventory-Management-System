DELETE FROM sys_role_permission WHERE perm_code = 'return.qc';
DROP INDEX IF EXISTS uq_ppay_return_source;
ALTER TABLE fin_partner_payment DROP COLUMN IF EXISTS source_no;
DROP TABLE IF EXISTS ret_order_line, ret_order;
