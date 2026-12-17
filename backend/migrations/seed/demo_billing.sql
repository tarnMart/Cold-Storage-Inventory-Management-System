-- 演示用：为 3PL 货主 C001 构造"上个月"的在库批次、日终快照与装卸费，便于直接演示月结对账。生产勿导入。
WITH m AS (SELECT (date_trunc('month', CURRENT_DATE) - INTERVAL '1 month')::date AS d0),
b AS (
  INSERT INTO inv_batch (batch_no, owner_id, sku_id, supplier_name, inbound_order_no, prod_date, exp_date, inbound_date, cargo_center_temp_c, init_qty, init_weight_kg)
  SELECT 'B-DEMO-3PL-01', 2, 2, '湛江海联', 'IN-DEMO-3PL', m.d0, m.d0 + 540, m.d0 + 9, -18.5, 500, 5000 FROM m
  RETURNING id, inbound_date
),
bal AS (
  INSERT INTO inv_balance (owner_id, sku_id, batch_id, location_id, lpn_code, qty, weight_kg)
  SELECT 2, 2, b.id, 1, 'B-DEMO-3PL-01-01', 500, 5000 FROM b RETURNING id
),
led AS (
  INSERT INTO inv_ledger (tx_no, tx_type, ref_order_no, owner_id, sku_id, batch_id, location_id, lpn_code, before_qty, change_qty, after_qty,
    before_weight_kg, change_weight_kg, after_weight_kg, weight_source, operator_id, operated_at)
  SELECT 'TX-DEMO-3PL-01', 'INBOUND', 'IN-DEMO-3PL', 2, 2, b.id, 1, 'B-DEMO-3PL-01-01', 0, 500, 500, 0, 5000, 5000, 'SCALE_AUTO', 2, b.inbound_date + TIME '08:30' FROM b
  RETURNING 1
),
snap AS (
  INSERT INTO dw_daily_batch_snapshot (snap_date, owner_id, room_id, sku_id, batch_id, age_days, days_to_expire, eod_qty, eod_weight_kg, occupied_pallets, daily_storage_fee)
  SELECT g::date, 2, 1, 2, b.id, g::date - b.inbound_date, 540 - (g::date - b.inbound_date), 500, 5000, 1, 20
  FROM b, generate_series(b.inbound_date, (date_trunc('month', b.inbound_date) + INTERVAL '1 month - 1 day')::date, INTERVAL '1 day') g
  RETURNING 1
)
INSERT INTO fin_handling_charge (charge_no, owner_id, batch_id, ref_order_no, charge_type, calc_basis_ton, unit_rate, amount, occurred_date)
SELECT 'CH-DEMO-3PL-01', 2, b.id, 'IN-DEMO-3PL', 'INBOUND_UNLOAD', 5, 10, 50, b.inbound_date FROM b;
