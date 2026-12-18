DELETE FROM sys_role_permission WHERE perm_code IN ('purchase.view', 'purchase.edit', 'purchase.approve', 'master.partner');
ALTER TABLE inv_batch DROP COLUMN IF EXISTS po_line_id, DROP COLUMN IF EXISTS supplier_id;
DROP TABLE IF EXISTS pur_order_line, pur_order, base_partner;
