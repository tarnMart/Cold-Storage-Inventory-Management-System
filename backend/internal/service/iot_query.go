package service

import (
	"github.com/gin-gonic/gin"

	"github.com/tarnMart/cold-chain-wms/backend/internal/domain"
)

// IoTRooms 冷间实时温控卡片：最新读数、近 24 小时温度极值与开门时长、进行中告警、探头在线状态。
func (q *QueryService) IoTRooms(c *gin.Context) (any, error) {
	return q.rows(c, `SELECT c.id, c.room_code, c.room_name, c.temp_zone, c.min_temp_c::text, c.max_temp_c::text, c.alarm_tolerance_c::text,
		c.alarm_sustain_min, c.door_alarm_min,
		t.collected_at AS last_at, t.temp_c::text AS temp_c, t.humidity_pct::text AS humidity_pct, t.door_open,
		s.min_c::text AS min_24h, s.max_c::text AS max_24h, s.avg_c::text AS avg_24h, s.door_min AS door_min_24h,
		(SELECT COUNT(*) FROM iot_alarm a WHERE a.room_id=c.id AND a.ended_at IS NULL) AS active_alarms,
		(SELECT string_agg(a.alarm_type, ',') FROM iot_alarm a WHERE a.room_id=c.id AND a.ended_at IS NULL) AS active_types,
		d.device_code AS sensor_code, d.last_seen_at, (d.last_seen_at > NOW() - make_interval(mins => d.offline_after_min)) AS online,
		(SELECT device_code FROM iot_device m WHERE m.room_id=c.id AND m.device_type='METER' AND m.status=1) AS meter_code
		FROM base_cold_room c
		LEFT JOIN iot_device d ON d.room_id=c.id AND d.device_type='SENSOR' AND d.status=1
		LEFT JOIN LATERAL (SELECT * FROM iot_room_telemetry WHERE room_id=c.id ORDER BY collected_at DESC LIMIT 1) t ON TRUE
		LEFT JOIN LATERAL (SELECT MIN(temp_c) min_c, MAX(temp_c) max_c, ROUND(AVG(temp_c), 1) avg_c,
			ROUND(EXTRACT(EPOCH FROM SUM(CASE WHEN door_open THEN gap END))/60)::int AS door_min
			FROM (SELECT temp_c, door_open, LEAD(collected_at) OVER (ORDER BY collected_at) - collected_at AS gap
				FROM iot_room_telemetry WHERE room_id=c.id AND collected_at > NOW() - INTERVAL '24 hours') x) s ON TRUE
		WHERE c.status=1 AND c.temp_zone<>'STAGING' ORDER BY c.room_code`)
}

// IoTSeries 温度曲线：≤48 小时按 10 分钟分桶，更长按 1 小时；附带分桶内是否开门。
func (q *QueryService) IoTSeries(c *gin.Context) (any, error) {
	hours := intParam(c, "hours")
	if hours <= 0 || hours > 24*31 {
		hours = 24
	}
	bucket := int64(600)
	if hours > 48 {
		bucket = 3600
	}
	return q.rows(c, `SELECT to_timestamp(floor(EXTRACT(EPOCH FROM collected_at)/$3)*$3) AS t,
		ROUND(AVG(temp_c), 2)::text AS avg_c, MIN(temp_c)::text AS min_c, MAX(temp_c)::text AS max_c,
		ROUND(AVG(humidity_pct), 1)::text AS humidity, BOOL_OR(door_open) AS door
		FROM iot_room_telemetry WHERE room_id=$1 AND collected_at > NOW() - make_interval(hours => $2::int)
		GROUP BY 1 ORDER BY 1`, intParam(c, "room_id"), hours, bucket)
}

func (q *QueryService) IoTAlarms(c *gin.Context) (any, error) {
	days := intParam(c, "days")
	if days <= 0 || days > 365 {
		days = 30
	}
	return q.rows(c, `SELECT a.id, a.alarm_type, a.room_id, COALESCE(c.room_name, '制冷主机总表') AS room_name, d.device_code,
		a.started_at, a.ended_at, a.threshold_c::text, a.peak_value::text,
		ROUND(EXTRACT(EPOCH FROM COALESCE(a.ended_at, NOW()) - a.started_at)/60)::int AS duration_min,
		a.acked_at, u.display_name AS acked_by, a.ack_note, a.notified_at
		FROM iot_alarm a LEFT JOIN base_cold_room c ON c.id=a.room_id LEFT JOIN iot_device d ON d.id=a.device_id LEFT JOIN sys_user u ON u.id=a.acked_by
		WHERE ($1 AND (a.ended_at IS NULL OR a.acked_at IS NULL)) OR (NOT $1 AND a.started_at > NOW() - make_interval(days => $2::int))
		ORDER BY (a.ended_at IS NULL) DESC, a.started_at DESC LIMIT 500`, c.Query("active") == "1", days)
}

// IoTDoorImpact 开门温升冲击分析（近 N 天，单冷间）。
func (q *QueryService) IoTDoorImpact(c *gin.Context) (any, error) {
	days := intParam(c, "days")
	if days <= 0 || days > 31 {
		days = 7
	}
	rows, err := q.DB.Query(c.Request.Context(), `SELECT collected_at, temp_c, door_open FROM iot_room_telemetry
		WHERE room_id=$1 AND collected_at > NOW() - make_interval(days => $2::int) ORDER BY collected_at`, intParam(c, "room_id"), days)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var rs []domain.RoomReading
	for rows.Next() {
		var r domain.RoomReading
		if err := rows.Scan(&r.At, &r.TempC, &r.Door); err != nil {
			return nil, err
		}
		rs = append(rs, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return domain.DoorImpacts(rs), nil
}

// IoTEnergy 每冷间每日制冷电量、电费与单吨日电耗。独立电表冷间取表计电量；共用总表冷间按分摊金额折回电量（总表当日 kWh/元）。
func (q *QueryService) IoTEnergy(c *gin.Context) (any, error) {
	days := intParam(c, "days")
	if days <= 0 || days > 180 {
		days = 30
	}
	return q.rows(c, `WITH alloc AS (
			SELECT snap_date, room_id, SUM(daily_elec_cost_alloc) AS amt, SUM(eod_weight_kg)/1000 AS ton
			FROM dw_daily_batch_snapshot WHERE snap_date > CURRENT_DATE - $1::int - 1 AND snap_date < CURRENT_DATE GROUP BY 1, 2), -- 当天电量未结束，不计
		shared AS (SELECT bill_date, kwh / NULLIF(amount, 0) AS kwh_per_yuan FROM fin_daily_electricity WHERE room_id=0)
		SELECT a.snap_date::text AS day, a.room_id, c.room_name, c.temp_zone, ROUND(a.ton, 2)::text AS ton,
			ROUND(COALESCE(o.kwh, a.amt * s.kwh_per_yuan), 1)::text AS kwh, ROUND(COALESCE(o.amount, a.amt), 2)::text AS amount,
			ROUND(COALESCE(o.kwh, a.amt * s.kwh_per_yuan) / NULLIF(a.ton, 0), 2)::text AS kwh_per_ton, (o.kwh IS NOT NULL) AS metered
		FROM alloc a JOIN base_cold_room c ON c.id=a.room_id
		LEFT JOIN fin_daily_electricity o ON o.bill_date=a.snap_date AND o.room_id=a.room_id
		LEFT JOIN shared s ON s.bill_date=a.snap_date
		ORDER BY a.snap_date, c.room_code`, days)
}

func (q *QueryService) IoTDevices(c *gin.Context) (any, error) {
	return q.rows(c, `SELECT d.id, d.device_code, d.device_name, d.device_type, d.room_id, COALESCE(c.room_name, CASE WHEN d.device_type='METER' THEN '制冷主机总表' END) AS room_name,
		d.status, d.last_seen_at, d.offline_after_min, (d.last_seen_at > NOW() - make_interval(mins => d.offline_after_min)) AS online, d.created_at
		FROM iot_device d LEFT JOIN base_cold_room c ON c.id=d.room_id ORDER BY d.device_type DESC, d.device_code`)
}

func (q *QueryService) Tariff(c *gin.Context) (any, error) {
	return q.rows(c, `SELECT hour_start, hour_end, band, price::text FROM fin_elec_tariff ORDER BY hour_start`)
}
