package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"github.com/tarnMart/cold-chain-wms/backend/internal/domain"
)

// IoTService V2.0 温控与能耗：设备接入、告警状态机、电表峰谷计费。
type IoTService struct {
	DB       *pgxpool.Pool
	Notifier Notifier // 可为空
}

const (
	maxIngestBatch  = 2000
	maxBackfillDays = 30
)

// ---------------- 告警通知 ----------------

type Notifier interface {
	Notify(ctx context.Context, markdown string) error
}

// WeComNotifier 企业微信群机器人 Webhook（markdown 消息）。
type WeComNotifier struct {
	URL    string
	Client *http.Client
}

func (w WeComNotifier) Notify(ctx context.Context, md string) error {
	body, _ := json.Marshal(map[string]any{"msgtype": "markdown", "markdown": map[string]string{"content": md}})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	c := w.Client
	if c == nil {
		c = &http.Client{Timeout: 5 * time.Second}
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var r struct {
		ErrCode int    `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&r)
	if resp.StatusCode != 200 || r.ErrCode != 0 {
		return fmt.Errorf("wecom: http %d errcode %d %s", resp.StatusCode, r.ErrCode, r.ErrMsg)
	}
	return nil
}

var alarmLabel = map[string]string{"OVER_TEMP": "超温", "UNDER_TEMP": "低温", "DOOR_OPEN": "门未关", "OFFLINE": "设备离线"}

type alarmNote struct {
	id     int64
	open   bool
	typ    string
	room   string
	at     time.Time
	value  decimal.Decimal
	thresh decimal.Decimal
}

// notify 提交事务后异步推送；成功才写 notified_at，失败只记日志（不影响采集）。
func (s *IoTService) notify(notes []alarmNote) {
	if s.Notifier == nil || len(notes) == 0 {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		for _, n := range notes {
			var md string
			if n.open {
				md = fmt.Sprintf("### <font color=\"warning\">冷库告警 · %s</font>\n> 冷间：**%s**\n> 时间：%s\n", alarmLabel[n.typ], n.room, n.at.Format("01-02 15:04"))
				switch n.typ {
				case "OVER_TEMP", "UNDER_TEMP":
					md += fmt.Sprintf("> 当前温度：<font color=\"warning\">%s ℃</font>（阈值 %s ℃）\n> 请立即检查制冷机组并在系统中确认处理。", n.value.StringFixed(1), n.thresh.StringFixed(1))
				case "DOOR_OPEN":
					md += fmt.Sprintf("> 已持续开门 %s 分钟", n.value.StringFixed(0))
				}
			} else {
				md = fmt.Sprintf("### <font color=\"info\">告警恢复 · %s</font>\n> 冷间：**%s**\n> 恢复时间：%s", alarmLabel[n.typ], n.room, n.at.Format("01-02 15:04"))
			}
			if err := s.Notifier.Notify(ctx, md); err != nil {
				log.Printf("告警推送失败 alarm=%d: %v", n.id, err)
				continue
			}
			if n.open {
				_, _ = s.DB.Exec(ctx, `UPDATE iot_alarm SET notified_at=NOW() WHERE id=$1`, n.id)
			}
		}
	}()
}

// ---------------- 设备 ----------------

type Device struct {
	ID     int64
	Code   string
	Type   string
	RoomID *int64
}

func hashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

func newToken() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return "dev_" + hex.EncodeToString(b)
}

type DeviceReq struct {
	DeviceCode string `json:"device_code"`
	DeviceName string `json:"device_name"`
	DeviceType string `json:"device_type"`
	RoomID     *int64 `json:"room_id"`
	// 0 = 按类型默认：探头 10 分钟（5 分钟上报一次），电表 35 分钟（15 分钟一次，容忍丢 1 次）
	OfflineAfterMin int `json:"offline_after_min"`
}

// CreateDevice 登记设备并返回明文令牌（只显示这一次，库里只存 SHA-256）。
func (s *IoTService) CreateDevice(ctx context.Context, r DeviceReq) (map[string]any, error) {
	if err := required(map[string]string{"设备编码": r.DeviceCode, "设备名称": r.DeviceName}); err != nil {
		return nil, err
	}
	if r.DeviceType != "SENSOR" && r.DeviceType != "METER" {
		return nil, biz("设备类型非法")
	}
	if r.DeviceType == "SENSOR" && r.RoomID == nil {
		return nil, biz("温湿度探头必须绑定冷间")
	}
	if r.OfflineAfterMin == 0 {
		r.OfflineAfterMin = 10
		if r.DeviceType == "METER" {
			r.OfflineAfterMin = 35
		}
	}
	if r.OfflineAfterMin < 2 || r.OfflineAfterMin > 1440 {
		return nil, biz("离线判定时长须为 2~1440 分钟")
	}
	tok := newToken()
	var id int64
	err := s.DB.QueryRow(ctx, `INSERT INTO iot_device (device_code, device_name, device_type, room_id, token_sha256, offline_after_min) VALUES ($1,$2,$3,$4,$5,$6) RETURNING id`,
		r.DeviceCode, r.DeviceName, r.DeviceType, r.RoomID, hashToken(tok), r.OfflineAfterMin).Scan(&id)
	if err != nil {
		if e := dbErr(err, "设备编码"); e != err {
			return nil, e
		}
		return nil, err
	}
	if r.DeviceType == "METER" && r.RoomID != nil {
		_, _ = s.DB.Exec(ctx, `UPDATE base_cold_room SET meter_device_id=$2 WHERE id=$1`, *r.RoomID, r.DeviceCode)
	}
	return map[string]any{"id": id, "token": tok}, nil
}

func (s *IoTService) RotateToken(ctx context.Context, id int64) (map[string]any, error) {
	tok := newToken()
	tag, err := s.DB.Exec(ctx, `UPDATE iot_device SET token_sha256=$2 WHERE id=$1`, id, hashToken(tok))
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, biz("设备不存在")
	}
	return map[string]any{"id": id, "token": tok}, nil
}

func (s *IoTService) AuthDevice(ctx context.Context, token string) (*Device, error) {
	if token == "" {
		return nil, biz("缺少设备令牌")
	}
	var d Device
	if err := s.DB.QueryRow(ctx, `SELECT id, device_code, device_type, room_id FROM iot_device WHERE token_sha256=$1 AND status=1`, hashToken(token)).
		Scan(&d.ID, &d.Code, &d.Type, &d.RoomID); err != nil {
		return nil, biz("设备令牌无效或设备已停用")
	}
	return &d, nil
}

// ---------------- 采集 ----------------

type IngestReading struct {
	At          time.Time        `json:"at"`
	TempC       *decimal.Decimal `json:"temp_c"`
	HumidityPct *decimal.Decimal `json:"humidity_pct"`
	DoorOpen    bool             `json:"door_open"`
	KwhTotal    *decimal.Decimal `json:"kwh_total"`
}

type IngestReq struct {
	Readings []IngestReading `json:"readings"`
}

type IngestResp struct {
	Accepted   int      `json:"accepted"`
	Duplicates int      `json:"duplicates"`
	Late       int      `json:"late"` // 早于已判定时间点的补传数据：入库但不参与告警判定
	Opened     []string `json:"opened_alarms"`
	Closed     []string `json:"closed_alarms"`
}

func (s *IoTService) Ingest(ctx context.Context, dev *Device, r IngestReq) (*IngestResp, error) {
	n := len(r.Readings)
	if n == 0 || n > maxIngestBatch {
		return nil, biz("单批读数须为 1~%d 条", maxIngestBatch)
	}
	now := nowFrom(ctx)
	for i, x := range r.Readings {
		if x.At.IsZero() || x.At.After(now.Add(5*time.Minute)) || x.At.Before(now.AddDate(0, 0, -maxBackfillDays)) {
			return nil, biz("第 %d 条读数时间非法（不能晚于服务器时间 5 分钟或早于 %d 天）", i+1, maxBackfillDays)
		}
		if dev.Type == "SENSOR" {
			if x.TempC == nil || x.TempC.LessThan(decimal.NewFromInt(-60)) || x.TempC.GreaterThan(decimal.NewFromInt(60)) {
				return nil, biz("第 %d 条温度缺失或超出 -60~60℃", i+1)
			}
			if x.HumidityPct != nil && (x.HumidityPct.IsNegative() || x.HumidityPct.GreaterThan(decimal.NewFromInt(100))) {
				return nil, biz("第 %d 条湿度超出 0~100%%", i+1)
			}
		} else if x.KwhTotal == nil || x.KwhTotal.IsNegative() {
			return nil, biz("第 %d 条电表读数缺失或为负", i+1)
		}
	}
	sort.Slice(r.Readings, func(i, j int) bool { return r.Readings[i].At.Before(r.Readings[j].At) })
	resp := &IngestResp{Opened: []string{}, Closed: []string{}}
	var notes []alarmNote
	err := inTx(ctx, s.DB, func(tx pgx.Tx) error {
		var err error
		if dev.Type == "METER" {
			err = s.ingestMeter(ctx, tx, dev, r.Readings, resp)
		} else {
			notes, err = s.ingestSensor(ctx, tx, dev, r.Readings, resp)
		}
		if err != nil {
			return err
		}
		// last_seen_at = 最新读数时间（数据新鲜度），而非连接时间：采集端断网缓存后补传，离线告警仍反映真实数据断档
		first, last := r.Readings[0].At, r.Readings[len(r.Readings)-1].At
		if _, err := tx.Exec(ctx, `UPDATE iot_device SET last_seen_at=GREATEST(COALESCE(last_seen_at, '-infinity'), $2) WHERE id=$1`, dev.ID, last); err != nil {
			return err
		}
		// 恢复上报即关闭离线告警：结束时间 = 断档后的第一条读数
		var offID int64
		var room string
		var endAt time.Time
		if err := tx.QueryRow(ctx, `UPDATE iot_alarm a SET ended_at=GREATEST(a.started_at, $2), peak_value=ROUND(EXTRACT(EPOCH FROM GREATEST(a.started_at, $2) - a.started_at)::numeric/60, 1)
			WHERE device_id=$1 AND alarm_type='OFFLINE' AND ended_at IS NULL AND $3 > a.started_at
			RETURNING a.id, COALESCE((SELECT room_name FROM base_cold_room WHERE id=a.room_id), '总表'), a.ended_at`, dev.ID, first, last).Scan(&offID, &room, &endAt); err == nil {
			resp.Closed = append(resp.Closed, "OFFLINE")
			notes = append(notes, alarmNote{id: offID, typ: "OFFLINE", room: room, at: endAt})
		} else if err != pgx.ErrNoRows {
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.notify(notes)
	return resp, nil
}

func (s *IoTService) ingestMeter(ctx context.Context, tx pgx.Tx, dev *Device, rs []IngestReading, resp *IngestResp) error {
	ts := make([]time.Time, len(rs))
	kwh := make([]decimal.Decimal, len(rs))
	for i, x := range rs {
		ts[i], kwh[i] = x.At, *x.KwhTotal
	}
	tag, err := tx.Exec(ctx, `INSERT INTO iot_meter_reading (device_id, collected_at, kwh_total)
		SELECT $1, t, k FROM unnest($2::timestamptz[], $3::numeric[]) AS u(t, k) ON CONFLICT DO NOTHING`, dev.ID, ts, kwh)
	if err != nil {
		return err
	}
	resp.Accepted = int(tag.RowsAffected())
	resp.Duplicates = len(rs) - resp.Accepted
	return nil
}

func (s *IoTService) ingestSensor(ctx context.Context, tx pgx.Tx, dev *Device, rs []IngestReading, resp *IngestResp) ([]alarmNote, error) {
	roomID := *dev.RoomID
	var lim domain.AlarmLimits
	var sustain, doorMin int
	var roomName string
	if err := tx.QueryRow(ctx, `SELECT room_name, min_temp_c, max_temp_c, alarm_tolerance_c, alarm_sustain_min, door_alarm_min FROM base_cold_room WHERE id=$1`, roomID).
		Scan(&roomName, &lim.MinC, &lim.MaxC, &lim.ToleranceC, &sustain, &doorMin); err != nil {
		return nil, err
	}
	lim.Sustain, lim.DoorMaxOpen = time.Duration(sustain)*time.Minute, time.Duration(doorMin)*time.Minute

	// 状态行加锁：同一冷间并发上报串行判定
	if _, err := tx.Exec(ctx, `INSERT INTO iot_room_state (room_id, last_at) VALUES ($1, 'epoch') ON CONFLICT DO NOTHING`, roomID); err != nil {
		return nil, err
	}
	var st domain.RoomAlarmState
	if err := tx.QueryRow(ctx, `SELECT last_at, over_since, under_since, door_since FROM iot_room_state WHERE room_id=$1 FOR UPDATE`, roomID).
		Scan(&st.LastAt, &st.OverSince, &st.UnderSince, &st.DoorSince); err != nil {
		return nil, err
	}
	if st.LastAt.Year() < 1971 {
		st.LastAt = time.Time{}
	}
	open := map[string]int64{}
	rows, err := tx.Query(ctx, `SELECT alarm_type, id FROM iot_alarm WHERE room_id=$1 AND ended_at IS NULL AND alarm_type IN ('OVER_TEMP','UNDER_TEMP','DOOR_OPEN')`, roomID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var t string
		var id int64
		if err := rows.Scan(&t, &id); err != nil {
			rows.Close()
			return nil, err
		}
		open[t] = id
	}
	rows.Close()
	st.OpenOver, st.OpenUnder, st.OpenDoor = open["OVER_TEMP"] > 0, open["UNDER_TEMP"] > 0, open["DOOR_OPEN"] > 0

	ts := make([]time.Time, len(rs))
	temps := make([]decimal.Decimal, len(rs))
	hums := make([]*decimal.Decimal, len(rs))
	doors := make([]bool, len(rs))
	for i, x := range rs {
		ts[i], temps[i], hums[i], doors[i] = x.At, *x.TempC, x.HumidityPct, x.DoorOpen
	}
	ins, err := tx.Query(ctx, `INSERT INTO iot_room_telemetry (collected_at, room_id, temp_c, humidity_pct, door_open)
		SELECT t, $1, c, h, d FROM unnest($2::timestamptz[], $3::numeric[], $4::numeric[], $5::bool[]) AS u(t, c, h, d)
		ON CONFLICT DO NOTHING RETURNING collected_at`, roomID, ts, temps, hums, doors)
	if err != nil {
		return nil, err
	}
	inserted := map[int64]bool{}
	for ins.Next() {
		var t time.Time
		if err := ins.Scan(&t); err != nil {
			ins.Close()
			return nil, err
		}
		inserted[t.UnixMicro()] = true
	}
	ins.Close()
	if err := ins.Err(); err != nil {
		return nil, err
	}
	resp.Accepted = len(inserted)
	resp.Duplicates = len(rs) - resp.Accepted

	var notes []alarmNote
	for _, x := range rs {
		if !inserted[x.At.UnixMicro()] {
			continue
		}
		if !st.LastAt.IsZero() && !x.At.After(st.LastAt) {
			resp.Late++
			continue
		}
		for _, e := range domain.StepRoomAlarm(&st, lim, domain.RoomReading{At: x.At, TempC: *x.TempC, Door: x.DoorOpen}) {
			switch e.Kind {
			case domain.AlarmOpen:
				var id int64
				var thr any
				if e.Type != "DOOR_OPEN" {
					thr = e.Threshold
				}
				if err := tx.QueryRow(ctx, `INSERT INTO iot_alarm (room_id, device_id, alarm_type, started_at, threshold_c, peak_value) VALUES ($1,$2,$3,$4,$5,$6) RETURNING id`,
					roomID, dev.ID, e.Type, e.StartedAt, thr, e.Value).Scan(&id); err != nil {
					return nil, err
				}
				open[e.Type] = id
				resp.Opened = append(resp.Opened, e.Type)
				notes = append(notes, alarmNote{id: id, open: true, typ: e.Type, room: roomName, at: e.At, value: e.Value, thresh: e.Threshold})
			case domain.AlarmPeak:
				agg := "GREATEST"
				if e.Type == "UNDER_TEMP" {
					agg = "LEAST"
				}
				if _, err := tx.Exec(ctx, `UPDATE iot_alarm SET peak_value=`+agg+`(peak_value, $2) WHERE id=$1`, open[e.Type], e.Value); err != nil {
					return nil, err
				}
			case domain.AlarmClose:
				if _, err := tx.Exec(ctx, `UPDATE iot_alarm SET ended_at=$2 WHERE id=$1`, open[e.Type], e.At); err != nil {
					return nil, err
				}
				resp.Closed = append(resp.Closed, e.Type)
				notes = append(notes, alarmNote{id: open[e.Type], typ: e.Type, room: roomName, at: e.At})
				delete(open, e.Type)
			}
		}
	}
	lastAt := any(st.LastAt)
	if st.LastAt.IsZero() {
		lastAt = "epoch"
	}
	_, err = tx.Exec(ctx, `UPDATE iot_room_state SET last_at=$2, over_since=$3, under_since=$4, door_since=$5 WHERE room_id=$1`,
		roomID, lastAt, st.OverSince, st.UnderSince, st.DoorSince)
	return notes, err
}

// CheckOffline 由 worker 每分钟调用：超过设备离线判定时长没有新读数的启用设备开离线告警，进行中的离线告警刷新持续分钟。
func (s *IoTService) CheckOffline(ctx context.Context) (int, error) {
	now := nowFrom(ctx)
	rows, err := s.DB.Query(ctx, `INSERT INTO iot_alarm (room_id, device_id, alarm_type, started_at, peak_value)
		SELECT d.room_id, d.id, 'OFFLINE', d.last_seen_at, ROUND(EXTRACT(EPOCH FROM $1 - d.last_seen_at)::numeric/60, 1)
		FROM iot_device d WHERE d.status=1 AND d.last_seen_at IS NOT NULL AND d.last_seen_at < $1 - make_interval(mins => d.offline_after_min)
		AND NOT EXISTS (SELECT 1 FROM iot_alarm a WHERE a.device_id=d.id AND a.alarm_type='OFFLINE' AND a.ended_at IS NULL)
		ON CONFLICT DO NOTHING
		RETURNING id, started_at, COALESCE((SELECT room_name FROM base_cold_room c WHERE c.id=iot_alarm.room_id), '总表')`, now)
	if err != nil {
		return 0, err
	}
	var notes []alarmNote
	for rows.Next() {
		var n alarmNote
		if err := rows.Scan(&n.id, &n.at, &n.room); err != nil {
			rows.Close()
			return 0, err
		}
		n.open, n.typ = true, "OFFLINE"
		notes = append(notes, n)
	}
	rows.Close()
	if _, err := s.DB.Exec(ctx, `UPDATE iot_alarm SET peak_value=ROUND(EXTRACT(EPOCH FROM $1 - started_at)::numeric/60, 1)
		WHERE alarm_type='OFFLINE' AND ended_at IS NULL`, now); err != nil {
		return 0, err
	}
	s.notify(notes)
	return len(notes), nil
}

type AckReq struct {
	ID   int64  `json:"id"`
	Note string `json:"note"`
}

// Ack 确认告警：温度类告警须填写处置说明（冷链合规留痕）。
func (s *IoTService) Ack(ctx context.Context, actorID int64, r AckReq) (map[string]any, error) {
	var typ string
	var acked bool
	if err := s.DB.QueryRow(ctx, `SELECT alarm_type, acked_at IS NOT NULL FROM iot_alarm WHERE id=$1`, r.ID).Scan(&typ, &acked); err != nil {
		return nil, biz("告警不存在")
	}
	if acked {
		return nil, biz("告警已确认")
	}
	if (typ == "OVER_TEMP" || typ == "UNDER_TEMP") && len([]rune(r.Note)) < 4 {
		return nil, biz("温度告警须填写处置说明（至少 4 个字）")
	}
	if _, err := s.DB.Exec(ctx, `UPDATE iot_alarm SET acked_by=$2, acked_at=$3, ack_note=NULLIF($4,'') WHERE id=$1`, r.ID, actorID, nowFrom(ctx), r.Note); err != nil {
		return nil, err
	}
	return map[string]any{"id": r.ID}, nil
}

// ---------------- 电表 → 日电费 ----------------

type MeterDayResult struct {
	RoomID     int64           `json:"room_id"` // 0 = 总表
	Kwh        decimal.Decimal `json:"kwh"`
	Amount     decimal.Decimal `json:"amount"`
	Resets     int             `json:"resets"`
	Incomplete bool            `json:"incomplete"` // 日终后尚无读数：最后一段电量待补，重跑会更新
	Skipped    bool            `json:"skipped"`    // 已有手工电费单
}

// BuildDailyElectricity 由电表读数生成 day（园区本地日）的 fin_daily_electricity；手工录入的电费单优先不覆盖。须在 RunDaily 快照前执行。
func (s *IoTService) BuildDailyElectricity(ctx context.Context, day time.Time) ([]MeterDayResult, error) {
	loc := day.Location()
	start := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, loc)
	end := start.AddDate(0, 0, 1)
	tariff, err := s.tariff(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(ctx, `SELECT id, COALESCE(room_id, 0) FROM iot_device WHERE device_type='METER' AND status=1 ORDER BY id`)
	if err != nil {
		return nil, err
	}
	type meter struct{ id, room int64 }
	var meters []meter
	for rows.Next() {
		var m meter
		if err := rows.Scan(&m.id, &m.room); err != nil {
			rows.Close()
			return nil, err
		}
		meters = append(meters, m)
	}
	rows.Close()
	out := []MeterDayResult{}
	for _, m := range meters {
		pr, err := s.DB.Query(ctx, `(SELECT collected_at, kwh_total FROM iot_meter_reading WHERE device_id=$1 AND collected_at < $2 ORDER BY collected_at DESC LIMIT 1)
			UNION ALL (SELECT collected_at, kwh_total FROM iot_meter_reading WHERE device_id=$1 AND collected_at >= $2 AND collected_at <= $3)
			UNION ALL (SELECT collected_at, kwh_total FROM iot_meter_reading WHERE device_id=$1 AND collected_at > $3 ORDER BY collected_at LIMIT 1)`, m.id, start, end)
		if err != nil {
			return nil, err
		}
		var pts []domain.MeterPoint
		for pr.Next() {
			var p domain.MeterPoint
			if err := pr.Scan(&p.At, &p.KwhTotal); err != nil {
				pr.Close()
				return nil, err
			}
			p.At = p.At.In(loc) // 峰谷按园区本地小时
			pts = append(pts, p)
		}
		pr.Close()
		if len(pts) < 2 {
			continue
		}
		c := domain.MeterCost(pts, start, tariff)
		res := MeterDayResult{RoomID: m.room, Kwh: c.Kwh, Amount: c.Amount, Resets: c.Resets, Incomplete: pts[len(pts)-1].At.Before(end)}
		tag, err := s.DB.Exec(ctx, `INSERT INTO fin_daily_electricity (bill_date, room_id, kwh, amount, source, meter_resets) VALUES ($1,$2,$3,$4,'METER',$5)
			ON CONFLICT (bill_date, room_id) DO UPDATE SET kwh=EXCLUDED.kwh, amount=EXCLUDED.amount, meter_resets=EXCLUDED.meter_resets
			WHERE fin_daily_electricity.source='METER'`, start, m.room, c.Kwh, c.Amount, c.Resets)
		if err != nil {
			return nil, err
		}
		res.Skipped = tag.RowsAffected() == 0
		out = append(out, res)
	}
	return out, nil
}

func (s *IoTService) tariff(ctx context.Context) ([]domain.TariffBand, error) {
	rows, err := s.DB.Query(ctx, `SELECT hour_start, hour_end, band, price FROM fin_elec_tariff ORDER BY hour_start`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.TariffBand
	for rows.Next() {
		var b domain.TariffBand
		if err := rows.Scan(&b.HourStart, &b.HourEnd, &b.Band, &b.Price); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}
