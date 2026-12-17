ALTER TABLE inv_batch DROP COLUMN IF EXISTS temp_override_by;
ALTER TABLE sys_user DROP CONSTRAINT IF EXISTS fk_user_role;
DROP TABLE IF EXISTS sys_role_permission, sys_role;
