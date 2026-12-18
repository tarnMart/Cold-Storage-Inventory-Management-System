DELETE FROM sys_role_permission WHERE perm_code IN ('sales.view', 'sales.edit', 'sales.approve');
ALTER TABLE ob_allocation DROP COLUMN IF EXISTS so_line_id;
ALTER TABLE ob_order DROP COLUMN IF EXISTS so_id, DROP COLUMN IF EXISTS customer_id;
DROP TABLE IF EXISTS so_order_line, so_order;
