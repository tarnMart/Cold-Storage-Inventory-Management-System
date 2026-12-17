//go:build integration

package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

type memNotifier struct{ msgs chan string }

func (m memNotifier) Notify(_ context.Context, md string) error { m.msgs <- md; return nil }

func TestIoTFlow(t *testing.T) {
	db := setupDB(t)
	defer db.Close()
	loc, _ := time.LoadLocation("Asia/Shanghai")
	day := time.Date(2026, 12, 10, 0, 0, 0, 0, loc)
	clock := day.Add(9 * time.Hour)
	ctx := WithClock(context.Background(), func() time.Time { return clock })
	nt := memNotifier{msgs: make(chan string, 20)}
	iot := &IoTService{DB: db, Notifier: nt}
	var be *BizError

	room := int64(1) // 1号冷冻间 -20 ~ -16，默认容差 1℃、持续 15 分钟、开门 10 分钟
	sensor, err := iot.CreateDevice(ctx, DeviceReq{DeviceCode: "TH-F01", DeviceName: "1号冷冻间探头", DeviceType: "SENSOR", RoomID: &room})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := iot.CreateDevice(ctx, DeviceReq{DeviceCode: "TH-F01", DeviceName: "重复", DeviceType: "SENSOR", RoomID: &room}); !errors.As(err, &be) {
		t.Fatal("设备编码重复应拒绝")
	}
	if _, err := iot.AuthDevice(ctx, "dev_wrong"); !errors.As(err, &be) {
		t.Fatal("错误令牌应拒绝")
	}
	dev, err := iot.AuthDevice(ctx, sensor["token"].(string))
	if err != nil {
		t.Fatal(err)
	}

	rd := func(min int, temp string, door bool) IngestReading {
		v := d(temp)
		h := d("75")
		return IngestReading{At: day.Add(8*time.Hour + time.Duration(min)*time.Minute), TempC: &v, HumidityPct: &h, DoorOpen: door}
	}
	// 08:00 正常；08:05 开门温升 → 08:10 关门（10 分钟短时超温不告警）；08:30 起持续超温 25 分钟；08:55 回落
	batch := []IngestReading{rd(0, "-18", false), rd(5, "-14.5", true), rd(10, "-14", false), rd(15, "-17", false),
		rd(30, "-14.8", false), rd(35, "-13", false), rd(40, "-12", false), rd(45, "-11.2", false), rd(50, "-15.5", false)}
	r, err := iot.Ingest(ctx, dev, IngestReq{Readings: batch})
	if err != nil {
		t.Fatal(err)
	}
	if r.Accepted != 9 || len(r.Opened) != 1 || r.Opened[0] != "OVER_TEMP" {
		t.Fatalf("应只开一条超温告警 %+v", r)
	}
	// 起点回溯到首次超限 08:30、峰值 -11.2、阈值 = 上限 -16 + 容差 1
	if !scalar[bool](t, db, `SELECT started_at=$1 AND peak_value=-11.2 AND threshold_c=-15 FROM iot_alarm WHERE alarm_type='OVER_TEMP'`, day.Add(8*time.Hour+30*time.Minute)) {
		t.Fatal("超温告警起点/峰值/阈值不对")
	}
	// 重传幂等：同一批再发一次全是重复
	if r2, err := iot.Ingest(ctx, dev, IngestReq{Readings: batch}); err != nil || r2.Accepted != 0 || r2.Duplicates != 9 {
		t.Fatalf("重传应全部去重 %+v %v", r2, err)
	}
	// 迟到数据：入库但不参与判定
	if r3, err := iot.Ingest(ctx, dev, IngestReq{Readings: []IngestReading{rd(20, "-5", false)}}); err != nil || r3.Accepted != 1 || r3.Late != 1 || len(r3.Opened) != 0 {
		t.Fatalf("迟到数据 %+v %v", r3, err)
	}
	// 回到设定区间关闭
	if r4, err := iot.Ingest(ctx, dev, IngestReq{Readings: []IngestReading{rd(55, "-16.4", false)}}); err != nil || len(r4.Closed) != 1 {
		t.Fatalf("应关闭超温 %+v %v", r4, err)
	}
	// 时间与取值校验
	bad := rd(0, "-18", false)
	bad.At = clock.Add(time.Hour)
	if _, err := iot.Ingest(ctx, dev, IngestReq{Readings: []IngestReading{bad}}); !errors.As(err, &be) {
		t.Fatal("未来时间应拒绝")
	}
	hot := rd(60, "99", false)
	if _, err := iot.Ingest(ctx, dev, IngestReq{Readings: []IngestReading{hot}}); !errors.As(err, &be) {
		t.Fatal("温度越界应拒绝")
	}

	// 确认：温度告警须写处置说明
	id := scalar[int64](t, db, `SELECT id FROM iot_alarm WHERE alarm_type='OVER_TEMP'`)
	if _, err := iot.Ack(ctx, 1, AckReq{ID: id, Note: "好"}); !errors.As(err, &be) {
		t.Fatal("处置说明过短应拒绝")
	}
	if _, err := iot.Ack(ctx, 1, AckReq{ID: id, Note: "压缩机过载复位，已恢复制冷"}); err != nil {
		t.Fatal(err)
	}
	if _, err := iot.Ack(ctx, 1, AckReq{ID: id, Note: "再次确认一下"}); !errors.As(err, &be) {
		t.Fatal("不能重复确认")
	}

	// 离线：最后上报 09:00，09:20 巡检开离线告警；再上报即关闭
	clock = day.Add(9*time.Hour + 20*time.Minute)
	if n, err := iot.CheckOffline(ctx); err != nil || n != 1 {
		t.Fatalf("离线告警 %d %v", n, err)
	}
	if n, _ := iot.CheckOffline(ctx); n != 0 {
		t.Fatal("离线告警不应重复开")
	}
	if r5, err := iot.Ingest(ctx, dev, IngestReq{Readings: []IngestReading{rd(80, "-18", false)}}); err != nil || len(r5.Closed) != 1 || r5.Closed[0] != "OFFLINE" {
		t.Fatalf("恢复上报应关闭离线 %+v %v", r5, err)
	}
	if n := scalar[int64](t, db, `SELECT COUNT(*) FROM iot_alarm WHERE ended_at IS NULL`); n != 0 {
		t.Fatalf("不应残留进行中告警 %d", n)
	}

	// 电表：每小时 10 kWh 匀速，日前 23:00 起到次日 01:00；当日 240 kWh
	meter, err := iot.CreateDevice(ctx, DeviceReq{DeviceCode: "EM-MAIN", DeviceName: "总表", DeviceType: "METER"})
	if err != nil {
		t.Fatal(err)
	}
	mdev, _ := iot.AuthDevice(ctx, meter["token"].(string))
	var pts []IngestReading
	for h := -1; h <= 25; h++ {
		v := decimal.NewFromInt(int64(1000 + 10*(h+1)))
		pts = append(pts, IngestReading{At: day.Add(time.Duration(h) * time.Hour), KwhTotal: &v})
	}
	clock = day.Add(26 * time.Hour)
	if _, err := iot.Ingest(ctx, mdev, IngestReq{Readings: pts}); err != nil {
		t.Fatal(err)
	}
	res, err := iot.BuildDailyElectricity(ctx, day)
	if err != nil || len(res) != 1 {
		t.Fatalf("%v %v", res, err)
	}
	// 峰 6h×10×1.12=67.2；平 (2+7+1)h×10×0.74=74；谷 (6+2)h×10×0.36=28.8 → 170.00
	if !res[0].Kwh.Equal(d("240")) || !res[0].Amount.Equal(d("170")) || res[0].RoomID != 0 || res[0].Incomplete {
		t.Fatalf("电表日电费 %+v", res[0])
	}
	// 手工电费单优先：改成 MANUAL 后重跑不覆盖
	if _, err := db.Exec(ctx, `UPDATE fin_daily_electricity SET source='MANUAL', amount=999 WHERE room_id=0`); err != nil {
		t.Fatal(err)
	}
	if res, _ := iot.BuildDailyElectricity(ctx, day); !res[0].Skipped || scalar[string](t, db, `SELECT amount::text FROM fin_daily_electricity WHERE room_id=0`) != "999.0000" {
		t.Fatal("手工电费单不应被覆盖")
	}

	// 通知：超温开 + 恢复、离线开 + 恢复
	time.Sleep(200 * time.Millisecond)
	if len(nt.msgs) < 4 {
		t.Fatalf("应推送 4 条通知，实际 %d", len(nt.msgs))
	}
}
