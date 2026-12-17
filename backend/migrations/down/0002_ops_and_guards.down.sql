DROP TRIGGER IF EXISTS trg_ledger_append_only ON inv_ledger;
DROP FUNCTION IF EXISTS fn_ledger_append_only();
DROP TABLE IF EXISTS fin_daily_electricity, sys_idempotency, ob_allocation, ob_order, sys_user CASCADE;
