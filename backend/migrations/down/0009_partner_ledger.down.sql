DELETE FROM sys_role_permission WHERE perm_code LIKE 'partner\_%';
ALTER TABLE so_order DROP COLUMN IF EXISTS credit_override_by;
DROP TABLE IF EXISTS fin_partner_alloc, fin_partner_payment, fin_partner_bill;
ALTER TABLE base_partner DROP COLUMN IF EXISTS credit_limit;
