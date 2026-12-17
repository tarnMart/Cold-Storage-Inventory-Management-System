package main

import (
	"encoding/json"
	"fmt"
	"log"
	"math/rand/v2"
	"os"
	"time"

	"github.com/shopspring/decimal"

	"github.com/tarnMart/cold-chain-wms/backend/internal/iotsim"
	"github.com/tarnMart/cold-chain-wms/backend/internal/service"
)

// 物联网仿真：每冷间一个温湿度门磁探头（5 分钟一条），1号冷冻间、1号深冷间装独立电表，其余冷间与月台照明走制冷主机总表（15 分钟一条）。
// 用独立随机流，不影响库存业务的仿真结果。注入的事件（相对最后仿真日 E）：
//
//	E-30 09:00 总表换表（读数清零）  E-14 02:00~04:10 深冷间探头离线  E-9 13:00~16:30 2号冷冻间压缩机跳机
//	E-3 10:20 保鲜间门未关 24 分钟   E-1 20:00~21:10 2号冷冻间短时故障（告警待确认）
type iotRoom struct {
	id      int64
	code    string
	model   *iotsim.Room
	dev     *service.Device
	token   string
	meter   *iotMeter
	dead    [2]time.Time
	pending []service.IngestReading
	doors   []door
}

type iotMeter struct {
	dev     *service.Device
	code    string
	token   string
	roomID  int64
	kwh     float64
	resetAt time.Time
	reset   bool
	pending []service.IngestReading
}

type iotRig struct {
	svc    *service.IoTService
	rnd    *rand.Rand
	rooms  []*iotRoom
	meters []*iotMeter
	main   *iotMeter
	cut    time.Time // 最后一天只生成到真实当前时刻
	first  bool
}

func (s *sim) setupIoT(start time.Time) {
	r := &iotRig{svc: &service.IoTService{DB: s.db}, rnd: rand.New(rand.NewPCG(*seed^0xA5A5, *seed+77)), cut: time.Now(), first: true}
	s.iot = r
	E := s.endDay
	rows, err := s.db.Query(s.ctx, `SELECT id, room_code, temp_zone, ((min_temp_c+max_temp_c)/2)::float8, volume_m3::float8, cost_weight_factor::float8
		FROM base_cold_room WHERE status=1 AND temp_zone<>'STAGING' ORDER BY room_code`)
	must(err)
	for rows.Next() {
		var x iotRoom
		var p iotsim.Profile
		must(rows.Scan(&x.id, &x.code, &p.Zone, &p.SetpointC, &p.VolumeM3, &p.WeightFactor))
		x.model = iotsim.New(p, r.rnd)
		r.rooms = append(r.rooms, &x)
	}
	rows.Close()
	newDev := func(req service.DeviceReq) (*service.Device, string) {
		res, err := r.svc.CreateDevice(s.ctx, req)
		must(err)
		tok := res["token"].(string)
		dev, err := r.svc.AuthDevice(s.ctx, tok)
		must(err)
		return dev, tok
	}
	r.main = &iotMeter{code: "EM-MAIN", kwh: 182340}
	r.main.dev, r.main.token = newDev(service.DeviceReq{DeviceCode: r.main.code, DeviceName: "制冷主机总表", DeviceType: "METER"})
	r.main.resetAt = E.AddDate(0, 0, -30).Add(9 * time.Hour)
	r.meters = append(r.meters, r.main)
	for _, x := range r.rooms {
		id := x.id
		x.dev, x.token = newDev(service.DeviceReq{DeviceCode: "TH-" + x.code[3:], DeviceName: x.code + " 温湿度门磁", DeviceType: "SENSOR", RoomID: &id})
		x.meter = r.main
		if x.code == "CR-F01" || x.code == "CR-D01" {
			m := &iotMeter{code: "EM-" + x.code[3:], roomID: id, kwh: float64(40000 + 10000*len(r.meters))}
			m.dev, m.token = newDev(service.DeviceReq{DeviceCode: m.code, DeviceName: x.code + " 独立电表", DeviceType: "METER", RoomID: &id})
			r.meters = append(r.meters, m)
			x.meter = m
		}
		switch x.code {
		case "CR-F02":
			x.model.Fault(E.AddDate(0, 0, -9).Add(13*time.Hour), E.AddDate(0, 0, -9).Add(16*time.Hour+30*time.Minute))
		case "CR-D01":
			x.dead = [2]time.Time{E.AddDate(0, 0, -14).Add(2 * time.Hour), E.AddDate(0, 0, -14).Add(4*time.Hour + 10*time.Minute)}
		}
	}
	// 起始读数
	for _, m := range r.meters {
		m.pending = append(m.pending, meterReading(start, m.kwh))
	}
}

func meterReading(at time.Time, kwh float64) service.IngestReading {
	v := decimal.NewFromFloat(kwh).Round(3)
	return service.IngestReading{At: at, KwhTotal: &v}
}

// iotDay 生成 (day 00:00, day+1 00:00] 的读数，每 2 小时批量上报一次并做离线巡检。
func (s *sim) iotDay(day time.Time) {
	r := s.iot
	E := s.endDay
	// 当日开门计划：作业时段 06:00~19:30，冻库更频繁；时长 2~8 分钟（正常作业不触发门磁告警）
	for _, x := range r.rooms {
		n := 2 + r.rnd.IntN(4)
		if x.model.P.Zone == "FROZEN" {
			n += 3
		}
		x.pendingDoors(day, n, r.rnd)
	}
	for _, x := range r.rooms {
		if x.code == "CR-C01" && day.Equal(E.AddDate(0, 0, -3)) {
			x.doors = append(x.doors, door{day.Add(10*time.Hour + 20*time.Minute), 24 * time.Minute})
		}
		if x.code == "CR-F02" && day.Equal(E.AddDate(0, 0, -1)) {
			x.model.Fault(day.Add(20*time.Hour), day.Add(21*time.Hour+10*time.Minute))
		}
	}
	const step = 5 * time.Minute
	for t := day.Add(step); !t.After(day.Add(24 * time.Hour)); t = t.Add(step) {
		if t.After(r.cut) {
			break
		}
		for _, x := range r.rooms {
			for _, dr := range x.doors {
				if !t.Before(dr.at) && t.Before(dr.at.Add(step)) {
					x.model.OpenDoor(dr.at, dr.d)
				}
			}
			temp, hum, open, kw := x.model.Step(t, step)
			x.meter.kwh += kw * step.Hours()
			if !t.Before(x.dead[0]) && t.Before(x.dead[1]) {
				continue // 探头离线：不出数
			}
			tv, hv := decimal.NewFromFloat(temp), decimal.NewFromFloat(hum)
			x.pending = append(x.pending, service.IngestReading{At: t, TempC: &tv, HumidityPct: &hv, DoorOpen: open})
		}
		r.main.kwh += 3 * step.Hours() // 月台照明、除霜等公共负荷
		if t.Minute()%15 == 0 {
			for _, m := range r.meters {
				if m.resetAt.After(time.Time{}) && !m.reset && !t.Before(m.resetAt) {
					m.kwh, m.reset = 0.8, true // 换新表，从 0 起走
				}
				m.pending = append(m.pending, meterReading(t, m.kwh))
			}
		}
		if t.Minute() == 0 && t.Hour()%2 == 0 {
			s.iotFlush(t)
		}
	}
	s.iotFlush(minTime(day.Add(24*time.Hour), r.cut))
	for _, x := range r.rooms {
		x.doors = nil
	}
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func (s *sim) iotFlush(at time.Time) {
	r := s.iot
	s.at = at.Add(time.Minute)
	send := func(dev *service.Device, rs *[]service.IngestReading) {
		if len(*rs) == 0 {
			return
		}
		res, err := r.svc.Ingest(s.ctx, dev, service.IngestReq{Readings: *rs})
		if err != nil {
			log.Fatalf("IoT 上报 %s: %v", dev.Code, err)
		}
		s.stats["IoT读数"] += float64(res.Accepted)
		s.stats["告警"] += float64(len(res.Opened))
		*rs = (*rs)[:0]
	}
	for _, x := range r.rooms {
		send(x.dev, &x.pending)
	}
	for _, m := range r.meters {
		send(m.dev, &m.pending)
	}
	n, err := r.svc.CheckOffline(s.ctx)
	must(err)
	s.stats["告警"] += float64(n)
}

type door struct {
	at time.Time
	d  time.Duration
}

func (x *iotRoom) pendingDoors(day time.Time, n int, rnd *rand.Rand) {
	for i := 0; i < n; i++ {
		at := day.Add(6*time.Hour + time.Duration(rnd.IntN(13*60+30))*time.Minute)
		x.doors = append(x.doors, door{at, time.Duration(2+rnd.IntN(7)) * time.Minute})
	}
}

// iotAcks 库管确认历史告警（最后一天的短时故障留作"待确认"）。
func (s *sim) iotAcks() {
	var keeper int64
	must(s.db.QueryRow(s.ctx, `SELECT id FROM sys_user WHERE username='keeper1'`).Scan(&keeper))
	notes := map[string]string{"OVER_TEMP": "压缩机高压保护跳机，已复位并通知维保；货物中心温度复测合格", "DOOR_OPEN": "叉车作业后门帘卡住未关，已关门并提醒班组",
		"OFFLINE": "探头网关断电，已恢复供电", "UNDER_TEMP": "已调整设定点"}
	rows, err := s.db.Query(s.ctx, `SELECT id, alarm_type, COALESCE(ended_at, started_at) FROM iot_alarm WHERE ended_at IS NOT NULL AND started_at < $1 ORDER BY id`, s.endDay.AddDate(0, 0, -1))
	must(err)
	type a struct {
		id  int64
		typ string
		at  time.Time
	}
	var list []a
	for rows.Next() {
		var x a
		must(rows.Scan(&x.id, &x.typ, &x.at))
		list = append(list, x)
	}
	rows.Close()
	for _, x := range list {
		s.at = x.at.Add(20 * time.Minute)
		if _, err := s.iot.svc.Ack(s.ctx, keeper, service.AckReq{ID: x.id, Note: notes[x.typ]}); err != nil {
			s.warn("确认告警失败: %v", err)
		}
	}
}

// writeCollectorConfig 输出采集端 -simulate 配置：令牌与各冷间/电表的末状态，使实时数据与仿真历史无缝衔接。
func (s *sim) writeCollectorConfig(path string) {
	type dev struct {
		Code      string  `json:"code"`
		Token     string  `json:"token"`
		Type      string  `json:"type"`
		Zone      string  `json:"zone,omitempty"`
		Setpoint  float64 `json:"setpoint_c,omitempty"`
		Volume    float64 `json:"volume_m3,omitempty"`
		Factor    float64 `json:"weight_factor,omitempty"`
		StartTemp float64 `json:"start_temp_c,omitempty"`
		StartKwh  float64 `json:"start_kwh,omitempty"`
		Meter     string  `json:"meter,omitempty"` // 探头所在冷间的电量计入哪块表
	}
	cfg := struct {
		Server   string `json:"server"`
		Interval int    `json:"interval_sec"`
		Devices  []dev  `json:"devices"`
	}{Server: "http://127.0.0.1:8000", Interval: 60}
	for _, x := range s.iot.rooms {
		p := x.model.P
		cfg.Devices = append(cfg.Devices, dev{Code: x.dev.Code, Token: x.token, Type: "SENSOR", Zone: p.Zone, Setpoint: p.SetpointC, Volume: p.VolumeM3,
			Factor: p.WeightFactor, StartTemp: x.model.TempC, Meter: x.meter.code})
	}
	for _, m := range s.iot.meters {
		cfg.Devices = append(cfg.Devices, dev{Code: m.code, Token: m.token, Type: "METER", StartKwh: m.kwh})
	}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("  采集端配置已写入 %s（含设备令牌，注意保管）\n", path)
}
