package service

import (
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// QueryService 只读查询，结果按列名转 map 直接输出 JSON（NUMERIC 以字符串返回，前端用 decimal.js 处理）。
type QueryService struct{ DB *pgxpool.Pool }

func (q *QueryService) rows(c *gin.Context, sql string, args ...any) (any, error) {
	rs, err := q.DB.Query(c.Request.Context(), sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rs, pgx.RowToMap)
}

func intParam(c *gin.Context, name string) int64 {
	v, _ := strconv.ParseInt(c.Query(name), 10, 64)
	return v
}

func (q *QueryService) Owners(c *gin.Context) (any, error) {
	return q.rows(c, `SELECT id, owner_code, owner_name, is_self_operated, billing_mode, unit_storage_rate::text, contract_pallets, min_charge_days, status, inbound_handling_rate::text, outbound_handling_rate::text, contact_phone FROM base_owner WHERE ($1 OR status=1) ORDER BY id`, c.Query("all") == "1")
}

func (q *QueryService) Skus(c *gin.Context) (any, error) {
	return q.rows(c, `SELECT id, owner_id, sku_code, sku_name, req_temp_zone, uom_qty, is_catch_weight, status, std_monthly_shrink_pct::text,
		category_code, std_unit_weight_kg::text, tare_weight_kg::text, weight_tolerance_pct::text, shelf_life_days, warn_days_before_exp
		FROM base_sku WHERE ($1=0 OR owner_id=$1) ORDER BY sku_code`, intParam(c, "owner_id"))
}

func (q *QueryService) Locations(c *gin.Context) (any, error) {
	return q.rows(c, `SELECT l.id, l.room_id, l.loc_code, l.loc_type, l.aisle_no, l.rack_no, l.level_no, l.pick_priority, l.max_weight_kg::text, c.room_code, c.room_name, c.temp_zone, l.is_locked
		FROM base_location l JOIN base_cold_room c ON c.id=l.room_id ORDER BY l.loc_code`)
}

func (q *QueryService) Balances(c *gin.Context) (any, error) {
	return q.rows(c, `SELECT b.id, o.owner_name, s.sku_code, s.sku_name, ib.batch_no, ib.exp_date::text, l.loc_code, b.lpn_code,
		b.inv_status, b.qty, b.locked_qty, b.weight_kg::text, b.locked_weight_kg::text,
		(ib.exp_date - CURRENT_DATE) AS days_to_expire, (ib.exp_date - CURRENT_DATE) <= s.warn_days_before_exp AS near_expiry
		FROM inv_balance b JOIN base_owner o ON o.id=b.owner_id JOIN base_sku s ON s.id=b.sku_id
		JOIN inv_batch ib ON ib.id=b.batch_id JOIN base_location l ON l.id=b.location_id
		WHERE b.qty > 0 AND ($1=0 OR b.owner_id=$1) ORDER BY ib.exp_date, l.loc_code LIMIT 5000`, intParam(c, "owner_id"))
}

func (q *QueryService) Ledger(c *gin.Context) (any, error) {
	return q.rows(c, `SELECT tx_no, tx_type, ref_order_no, lpn_code, change_qty, after_qty, change_weight_kg::text, after_weight_kg::text,
		weight_source, raw_scale_weight_kg::text, remark, operator_id, operated_at
		FROM inv_ledger WHERE ($1=0 OR batch_id=$1) ORDER BY operated_at DESC LIMIT 500`, intParam(c, "batch_id"))
}

// ScaleAudit 近 30 天各操作员人工改磅占比，> 5% 标红。
func (q *QueryService) ScaleAudit(c *gin.Context) (any, error) {
	return q.rows(c, `SELECT l.operator_id, u.display_name, COUNT(*) AS total,
		COUNT(*) FILTER (WHERE weight_source='MANUAL_INPUT') AS manual,
		ROUND(100.0 * COUNT(*) FILTER (WHERE weight_source='MANUAL_INPUT') / COUNT(*), 2)::text AS manual_pct,
		(100.0 * COUNT(*) FILTER (WHERE weight_source='MANUAL_INPUT') / COUNT(*)) > 5 AS red_flag
		FROM inv_ledger l LEFT JOIN sys_user u ON u.id=l.operator_id
		WHERE tx_type IN ('INBOUND','OUTBOUND') AND operated_at >= NOW() - INTERVAL '30 days'
		GROUP BY l.operator_id, u.display_name ORDER BY manual_pct DESC`)
}

// Overview 首页驾驶舱：在库总量、临期、今日吞吐、冷间占用、改磅占比、最近流水。
func (q *QueryService) Overview(c *gin.Context) (any, error) {
	ctx := c.Request.Context()
	out := map[string]any{}
	var qty int64
	var kg, inKg, outKg, shrinkKg string
	var nearExp, batches, manual, total int64
	if err := q.DB.QueryRow(ctx, `SELECT COALESCE(SUM(b.qty),0), COALESCE(SUM(b.weight_kg),0)::text,
		COUNT(DISTINCT b.batch_id) FILTER (WHERE ib.exp_date - CURRENT_DATE <= s.warn_days_before_exp),
		COUNT(DISTINCT b.batch_id)
		FROM inv_balance b JOIN inv_batch ib ON ib.id=b.batch_id JOIN base_sku s ON s.id=b.sku_id WHERE b.qty>0`).
		Scan(&qty, &kg, &nearExp, &batches); err != nil {
		return nil, err
	}
	if err := q.DB.QueryRow(ctx, `SELECT
		COALESCE(SUM(change_weight_kg) FILTER (WHERE tx_type IN ('INBOUND','INIT_INVENTORY')),0)::text,
		COALESCE(-SUM(change_weight_kg) FILTER (WHERE tx_type='OUTBOUND'),0)::text,
		COALESCE(-SUM(change_weight_kg) FILTER (WHERE tx_type='SHRINKAGE_AUTO'),0)::text,
		COUNT(*) FILTER (WHERE weight_source='MANUAL_INPUT' AND tx_type IN ('INBOUND','OUTBOUND')),
		COUNT(*) FILTER (WHERE tx_type IN ('INBOUND','OUTBOUND'))
		FROM inv_ledger WHERE operated_at >= CURRENT_DATE`).Scan(&inKg, &outKg, &shrinkKg, &manual, &total); err != nil {
		return nil, err
	}
	out["stock"] = map[string]any{"qty": qty, "weight_kg": kg, "batches": batches, "near_expiry_batches": nearExp}
	out["today"] = map[string]any{"inbound_kg": inKg, "outbound_kg": outKg, "shrink_kg": shrinkKg, "manual": manual, "weighings": total}
	rooms, err := q.rows(c, `SELECT c.id, c.room_code, c.room_name, c.temp_zone, c.min_temp_c::text, c.max_temp_c::text, c.max_pallets,
		COUNT(DISTINCT b.lpn_code) FILTER (WHERE b.qty>0) AS pallets, COALESCE(SUM(b.weight_kg),0)::text AS weight_kg
		FROM base_cold_room c LEFT JOIN base_location l ON l.room_id=c.id LEFT JOIN inv_balance b ON b.location_id=l.id
		WHERE c.status=1 GROUP BY c.id ORDER BY c.room_code`)
	if err != nil {
		return nil, err
	}
	out["rooms"] = rooms
	recent, err := q.rows(c, `SELECT l.tx_type, l.ref_order_no, l.lpn_code, l.change_qty, l.change_weight_kg::text, l.weight_source,
		s.sku_name, l.operated_at FROM inv_ledger l JOIN base_sku s ON s.id=l.sku_id
		WHERE NOT (l.tx_type='MOVE' AND l.change_qty<0) ORDER BY l.id DESC LIMIT 8`) // 移库只展示移入一条
	if err != nil {
		return nil, err
	}
	out["recent"] = recent

	// 近 30 天每日吞吐（入库/出库吨）与日终在库吨位
	trend, err := q.rows(c, `WITH d AS (SELECT generate_series(CURRENT_DATE - 29, CURRENT_DATE, INTERVAL '1 day')::date AS day)
		SELECT to_char(d.day, 'MM-DD') AS day,
			COALESCE((SELECT SUM(change_weight_kg) FROM inv_ledger WHERE tx_type IN ('INBOUND','INIT_INVENTORY') AND operated_at::date = d.day),0)::text AS inbound_kg,
			COALESCE((SELECT -SUM(change_weight_kg) FROM inv_ledger WHERE tx_type='OUTBOUND' AND operated_at::date = d.day),0)::text AS outbound_kg,
			COALESCE((SELECT SUM(eod_weight_kg) FROM dw_daily_batch_snapshot WHERE snap_date = d.day),0)::text AS stock_kg,
			COALESCE((SELECT SUM(amount) FROM fin_daily_electricity WHERE bill_date = d.day),0)::text AS elec
		FROM d ORDER BY d.day`)
	if err != nil {
		return nil, err
	}
	out["trend"] = trend
	byZone, err := q.rows(c, `SELECT c.temp_zone, COALESCE(SUM(b.weight_kg),0)::text AS weight_kg FROM inv_balance b
		JOIN base_location l ON l.id=b.location_id JOIN base_cold_room c ON c.id=l.room_id WHERE b.qty>0 GROUP BY c.temp_zone ORDER BY 2 DESC`)
	if err != nil {
		return nil, err
	}
	out["by_zone"] = byZone
	byOwner, err := q.rows(c, `SELECT o.owner_name, o.is_self_operated, COALESCE(SUM(b.weight_kg),0)::text AS weight_kg, COUNT(*) AS pallets
		FROM inv_balance b JOIN base_owner o ON o.id=b.owner_id WHERE b.qty>0 GROUP BY o.id ORDER BY SUM(b.weight_kg) DESC`)
	if err != nil {
		return nil, err
	}
	out["by_owner"] = byOwner
	near, err := q.rows(c, `SELECT s.sku_name, ib.batch_no, o.owner_name, (ib.exp_date - CURRENT_DATE) AS days_left, SUM(b.qty) AS qty, SUM(b.weight_kg)::text AS weight_kg
		FROM inv_balance b JOIN inv_batch ib ON ib.id=b.batch_id JOIN base_sku s ON s.id=b.sku_id JOIN base_owner o ON o.id=b.owner_id
		WHERE b.qty>0 AND ib.exp_date - CURRENT_DATE <= s.warn_days_before_exp
		GROUP BY s.sku_name, ib.batch_no, o.owner_name, ib.exp_date ORDER BY ib.exp_date LIMIT 6`)
	if err != nil {
		return nil, err
	}
	out["near_expiry"] = near
	return out, nil
}

func (q *QueryService) Rooms(c *gin.Context) (any, error) {
	return q.rows(c, `SELECT id, room_code, room_name, temp_zone, min_temp_c::text, max_temp_c::text, volume_m3::text, max_pallets,
		cost_weight_factor::text, status, alarm_tolerance_c::text, alarm_sustain_min, door_alarm_min, meter_device_id FROM base_cold_room ORDER BY room_code`)
}

func (q *QueryService) Users(c *gin.Context) (any, error) {
	return q.rows(c, `SELECT id, username, display_name, role, status, created_at FROM sys_user ORDER BY id`)
}

func (q *QueryService) Statements(c *gin.Context) (any, error) {
	return q.rows(c, `SELECT s.id, s.statement_no, s.owner_id, o.owner_name, s.period, s.storage_fee::text, s.min_charge_topup::text, s.overflow_fee::text,
		s.handling_fee::text, s.total_amount::text, s.paid_amount::text, (s.total_amount - s.paid_amount)::text AS outstanding, s.status,
		s.issued_at, s.due_date::text, GREATEST(CURRENT_DATE - s.due_date, 0) AS overdue_days, u.display_name AS issued_by,
		(SELECT MAX(received_on)::text FROM fin_receipt WHERE statement_id=s.id) AS last_received_on
		FROM fin_statement s JOIN base_owner o ON o.id=s.owner_id LEFT JOIN sys_user u ON u.id=s.issued_by ORDER BY s.period DESC, o.owner_name`)
}

// RoomHeatmap 冷间 2D 库位热力图：每个库位的网格坐标、层、状态与在库托盘（库龄 / 剩余效期 / 货主）。
func (q *QueryService) RoomHeatmap(c *gin.Context) (any, error) {
	roomID, _ := strconv.ParseInt(c.Param("roomId"), 10, 64)
	return q.rows(c, `SELECT l.id, l.loc_code, l.loc_type, l.aisle_no, l.rack_no, l.level_no, l.svg_grid_x AS x, l.svg_grid_y AS y, l.is_locked,
		b.lpn_code, b.qty, b.locked_qty, b.weight_kg::text AS weight_kg, s.sku_name, o.owner_name, ib.batch_no,
		(CURRENT_DATE - ib.inbound_date) AS age_days, (ib.exp_date - CURRENT_DATE) AS days_to_expire, s.warn_days_before_exp
		FROM base_location l
		LEFT JOIN inv_balance b ON b.location_id=l.id AND b.qty>0
		LEFT JOIN base_sku s ON s.id=b.sku_id LEFT JOIN base_owner o ON o.id=b.owner_id LEFT JOIN inv_batch ib ON ib.id=b.batch_id
		WHERE l.room_id=$1 ORDER BY l.svg_grid_y, l.svg_grid_x, l.level_no`, roomID)
}

func (q *QueryService) Receipts(c *gin.Context) (any, error) {
	return q.rows(c, `SELECT r.receipt_no, r.amount::text, r.method, r.received_on::text, r.remark, u.display_name AS operator, r.created_at
		FROM fin_receipt r JOIN fin_statement s ON s.id=r.statement_id LEFT JOIN sys_user u ON u.id=r.operator_id
		WHERE s.statement_no=$1 ORDER BY r.id`, c.Query("statement_no"))
}
