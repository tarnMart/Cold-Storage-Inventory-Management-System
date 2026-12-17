package domain

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

var t0 = time.Date(2026, 12, 1, 0, 0, 0, 0, time.FixedZone("CST", 8*3600))

func frozenLim() AlarmLimits {
	return AlarmLimits{MinC: dec("-20"), MaxC: dec("-16"), ToleranceC: dec("1"), Sustain: 15 * time.Minute, DoorMaxOpen: 10 * time.Minute}
}

func feed(st *RoomAlarmState, lim AlarmLimits, temps []string, doors []bool) [][]AlarmEvent {
	out := [][]AlarmEvent{}
	for i, t := range temps {
		d := false
		if doors != nil {
			d = doors[i]
		}
		out = append(out, StepRoomAlarm(st, lim, RoomReading{At: t0.Add(time.Duration(i*5) * time.Minute), TempC: dec(t), Door: d}))
	}
	return out
}

func TestOverTempNeedsSustain(t *testing.T) {
	st := &RoomAlarmState{}
	// 10 分钟短时超温（开门冲击）不告警
	ev := feed(st, frozenLim(), []string{"-18", "-14", "-13.5", "-17"}, nil)
	for _, e := range ev {
		if len(e) > 0 {
			t.Fatalf("短时超温不应告警: %+v", e)
		}
	}
	// 持续超温：第 0 分钟首次超限，第 15 分钟开告警，起始回溯到首次超限
	st = &RoomAlarmState{}
	ev = feed(st, frozenLim(), []string{"-18", "-14", "-13", "-12", "-11", "-10.5", "-15.5", "-15.2", "-14.9", "-17"}, nil)
	if len(ev[4]) != 1 || ev[4][0].Kind != AlarmOpen || !ev[4][0].StartedAt.Equal(t0.Add(5*time.Minute)) || !ev[4][0].Threshold.Equal(dec("-15")) {
		t.Fatalf("应在持续 15 分钟时开告警并回溯起点: %+v", ev[4])
	}
	if ev[5][0].Kind != AlarmPeak || !ev[5][0].Value.Equal(dec("-10.5")) {
		t.Fatalf("进行中刷新峰值: %+v", ev[5])
	}
	// 回差：-15.5 / -15.2 已低于阈值 -15 但仍高于上限 -16，告警保持；-14.9 又超阈值是峰值事件；-17 回到区间才关闭
	if len(ev[6]) != 0 || len(ev[7]) != 0 || len(ev[8]) != 1 || ev[8][0].Kind != AlarmPeak {
		t.Fatalf("容差带内应保持告警: %+v %+v", ev[6], ev[7])
	}
	if len(ev[9]) != 1 || ev[9][0].Kind != AlarmClose {
		t.Fatalf("回到设定区间关闭: %+v", ev[9])
	}
}

func TestToleranceBandResetsTimer(t *testing.T) {
	st := &RoomAlarmState{}
	// 超限 10 分钟 → 回到容差带 → 再超限 10 分钟：两段都不满 15 分钟，不告警
	ev := feed(st, frozenLim(), []string{"-14", "-14", "-14", "-15.5", "-14", "-14", "-14"}, nil)
	for i, e := range ev {
		if len(e) > 0 {
			t.Fatalf("第 %d 条不应告警: %+v", i, e)
		}
	}
}

func TestUnderTempAndDoor(t *testing.T) {
	lim := AlarmLimits{MinC: dec("0"), MaxC: dec("4"), ToleranceC: dec("1"), Sustain: 10 * time.Minute, DoorMaxOpen: 10 * time.Minute}
	st := &RoomAlarmState{}
	ev := feed(st, lim, []string{"2", "-1.5", "-1.6", "-1.7", "0.5"}, []bool{false, true, true, true, false})
	var types []string
	for _, e := range ev {
		for _, x := range e {
			if x.Kind == AlarmOpen || x.Kind == AlarmClose {
				types = append(types, x.Type)
			}
		}
	}
	want := []string{"UNDER_TEMP", "DOOR_OPEN", "UNDER_TEMP", "DOOR_OPEN"}
	if len(types) != 4 || types[0] != want[0] || types[1] != want[1] || types[2] != want[2] || types[3] != want[3] {
		t.Fatalf("事件序列 %v", types)
	}
}

func TestLateReadingIgnored(t *testing.T) {
	st := &RoomAlarmState{LastAt: t0.Add(time.Hour)}
	if ev := StepRoomAlarm(st, frozenLim(), RoomReading{At: t0, TempC: dec("0")}); ev != nil || !st.LastAt.Equal(t0.Add(time.Hour)) {
		t.Fatal("迟到数据不参与判定")
	}
}

var tariff = []TariffBand{{0, 8, "VALLEY", dec("0.4")}, {8, 20, "PEAK", dec("1.0")}, {20, 24, "FLAT", dec("0.7")}}

func TestMeterCostProratesAcrossHoursAndDays(t *testing.T) {
	// 前一日 23:00 = 100，当日 01:00 = 110（跨零点：当日只计 00:00~01:00 的一半 5 kWh）
	// 07:30 = 120，08:30 = 130（跨谷→峰：各 5）；断档到次日 00:30 = 285（15.5 小时 155 kWh，当日 15.5h 中 15h 归当日）
	p := []MeterPoint{{t0.Add(-time.Hour), dec("100")}, {t0.Add(time.Hour), dec("110")}, {t0.Add(7*time.Hour + 30*time.Minute), dec("120")},
		{t0.Add(8*time.Hour + 30*time.Minute), dec("130")}, {t0.Add(24*time.Hour + 30*time.Minute), dec("290")}}
	m := MeterCost(p, t0, tariff)
	// 当日电量 = 5 + 10 + 10 + 160×(15.5/16) = 180
	if !m.Kwh.Equal(dec("180")) {
		t.Fatalf("kwh %s", m.Kwh)
	}
	// 谷：5 + 10 + 5 = 20 → 8.0；峰 08:00~20:00：5 + 160×11.5/16 = 120 → 120；平 20:00~24:00：160×4/16=40 → 28
	if !m.KwhByBand["VALLEY"].Equal(dec("20")) || !m.KwhByBand["PEAK"].Equal(dec("120")) || !m.KwhByBand["FLAT"].Equal(dec("40")) || !m.Amount.Equal(dec("156")) {
		t.Fatalf("分段 %v 金额 %s", m.KwhByBand, m.Amount)
	}
}

func TestMeterReset(t *testing.T) {
	// 换表：读数从 5000 回到 3（新表走了 3 kWh）
	p := []MeterPoint{{t0, dec("4990")}, {t0.Add(time.Hour), dec("5000")}, {t0.Add(2 * time.Hour), dec("3")}, {t0.Add(3 * time.Hour), dec("13")}}
	m := MeterCost(p, t0, tariff)
	if !m.Kwh.Equal(dec("23")) || m.Resets != 1 {
		t.Fatalf("kwh %s resets %d", m.Kwh, m.Resets)
	}
}

func TestDoorImpacts(t *testing.T) {
	temps := []string{"-18", "-17", "-15", "-14", "-16", "-17.4", "-18"}
	doors := []bool{false, true, true, false, false, false, false}
	var rs []RoomReading
	for i := range temps {
		rs = append(rs, RoomReading{At: t0.Add(time.Duration(i*5) * time.Minute), TempC: dec(temps[i]), Door: doors[i]})
	}
	im := DoorImpacts(rs)
	if len(im) != 1 || im[0].OpenMinutes != 10 || !im[0].RiseC.Equal(dec("4")) || im[0].RecoveryMin == nil || *im[0].RecoveryMin != 15 { // -17.4 仍高于恢复线 -17.5，-18 时恢复
		t.Fatalf("%+v", im)
	}
}

func dec(s string) decimal.Decimal { return decimal.RequireFromString(s) }
