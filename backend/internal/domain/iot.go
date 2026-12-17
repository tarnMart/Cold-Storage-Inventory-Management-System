package domain

import (
	"sort"
	"time"

	"github.com/shopspring/decimal"
)

// ---------------- 冷间告警状态机 ----------------

type AlarmLimits struct {
	MinC, MaxC  decimal.Decimal
	ToleranceC  decimal.Decimal
	Sustain     time.Duration // 持续超限多久才告警
	DoorMaxOpen time.Duration
}

type RoomReading struct {
	At    time.Time
	TempC decimal.Decimal
	Door  bool
}

// RoomAlarmState 持久化在 iot_room_state；Open* 由进行中的告警决定。
type RoomAlarmState struct {
	LastAt                           time.Time
	OverSince, UnderSince, DoorSince *time.Time
	OpenOver, OpenUnder, OpenDoor    bool
}

type AlarmEventKind int

const (
	AlarmOpen AlarmEventKind = iota + 1
	AlarmPeak                // 进行中告警刷新极值
	AlarmClose
)

type AlarmEvent struct {
	Kind      AlarmEventKind
	Type      string // OVER_TEMP / UNDER_TEMP / DOOR_OPEN
	At        time.Time
	StartedAt time.Time
	Threshold decimal.Decimal
	Value     decimal.Decimal
}

// StepRoomAlarm 按时间顺序喂入一条读数，返回产生的告警事件。
// 超温：温度 > 上限+容差 持续 ≥ Sustain 才开告警（起始时间回溯到首次超限）；温度回到设定区间内（≤ 上限）才关闭——回差避免在阈值附近抖动反复告警。
// 低温对称。门磁：持续开门 ≥ DoorMaxOpen 开告警，关门即关闭。
// 早于 LastAt 的迟到数据不参与判定（由调用方只入库）。
func StepRoomAlarm(st *RoomAlarmState, lim AlarmLimits, r RoomReading) []AlarmEvent {
	if !st.LastAt.IsZero() && !r.At.After(st.LastAt) {
		return nil
	}
	st.LastAt = r.At
	var ev []AlarmEvent
	hi, lo := lim.MaxC.Add(lim.ToleranceC), lim.MinC.Sub(lim.ToleranceC)

	band := func(typ string, beyond, inside bool, since **time.Time, open *bool, thr decimal.Decimal) {
		switch {
		case beyond:
			if *since == nil {
				t := r.At
				*since = &t
			}
			if *open {
				ev = append(ev, AlarmEvent{Kind: AlarmPeak, Type: typ, At: r.At, Value: r.TempC})
			} else if r.At.Sub(**since) >= lim.Sustain {
				*open = true
				ev = append(ev, AlarmEvent{Kind: AlarmOpen, Type: typ, At: r.At, StartedAt: **since, Threshold: thr, Value: r.TempC})
			}
		case inside:
			if *open {
				*open = false
				ev = append(ev, AlarmEvent{Kind: AlarmClose, Type: typ, At: r.At})
			}
			*since = nil
		default: // 处于容差带：未告警则重置计时，已告警则保持（回差）
			if !*open {
				*since = nil
			}
		}
	}
	band("OVER_TEMP", r.TempC.GreaterThan(hi), !r.TempC.GreaterThan(lim.MaxC), &st.OverSince, &st.OpenOver, hi)
	band("UNDER_TEMP", r.TempC.LessThan(lo), !r.TempC.LessThan(lim.MinC), &st.UnderSince, &st.OpenUnder, lo)

	if r.Door {
		if st.DoorSince == nil {
			t := r.At
			st.DoorSince = &t
		}
		mins := decimal.NewFromFloat(r.At.Sub(*st.DoorSince).Minutes()).Round(1)
		if st.OpenDoor {
			ev = append(ev, AlarmEvent{Kind: AlarmPeak, Type: "DOOR_OPEN", At: r.At, Value: mins})
		} else if r.At.Sub(*st.DoorSince) >= lim.DoorMaxOpen {
			st.OpenDoor = true
			ev = append(ev, AlarmEvent{Kind: AlarmOpen, Type: "DOOR_OPEN", At: r.At, StartedAt: *st.DoorSince, Value: mins})
		}
	} else {
		if st.OpenDoor {
			st.OpenDoor = false
			ev = append(ev, AlarmEvent{Kind: AlarmClose, Type: "DOOR_OPEN", At: r.At})
		}
		st.DoorSince = nil
	}
	return ev
}

// ---------------- 智能电表峰谷计费 ----------------

type MeterPoint struct {
	At       time.Time
	KwhTotal decimal.Decimal
}

type TariffBand struct {
	HourStart, HourEnd int
	Band               string
	Price              decimal.Decimal
}

type MeterDay struct {
	Kwh, Amount decimal.Decimal
	KwhByBand   map[string]decimal.Decimal
	Resets      int
}

// MeterCost 按累计读数计算 [dayStart, dayStart+24h) 的电量与峰谷电费。
// 相邻读数间的电量按时间线性摊到所跨的每个小时（跨零点、跨峰谷段、采集断档都不丢电量）；
// 读数回退视为换表/清零：该区间电量取新读数本身。points 需含日前最后一条与日后第一条读数以覆盖边界。
func MeterCost(points []MeterPoint, dayStart time.Time, tariff []TariffBand) MeterDay {
	out := MeterDay{Kwh: decimal.Zero, Amount: decimal.Zero, KwhByBand: map[string]decimal.Decimal{}}
	sort.Slice(points, func(i, j int) bool { return points[i].At.Before(points[j].At) })
	dayEnd := dayStart.Add(24 * time.Hour)
	bandAt := func(t time.Time) TariffBand {
		h := t.Hour()
		for _, b := range tariff {
			if h >= b.HourStart && h < b.HourEnd {
				return b
			}
		}
		return TariffBand{Band: "FLAT", Price: decimal.Zero}
	}
	for i := 1; i < len(points); i++ {
		a, b := points[i-1], points[i]
		if !b.At.After(a.At) || !b.At.After(dayStart) || !a.At.Before(dayEnd) {
			continue
		}
		e := b.KwhTotal.Sub(a.KwhTotal)
		if e.IsNegative() {
			e = b.KwhTotal
			if b.At.After(dayStart) && !b.At.After(dayEnd) {
				out.Resets++
			}
		}
		total := decimal.NewFromInt(int64(b.At.Sub(a.At)))
		// 逐小时切片
		for t := a.At; t.Before(b.At); {
			next := t.Truncate(time.Hour).Add(time.Hour)
			if next.After(b.At) {
				next = b.At
			}
			if !t.Before(dayStart) && t.Before(dayEnd) {
				piece := e.Mul(decimal.NewFromInt(int64(next.Sub(t)))).Div(total)
				bd := bandAt(t)
				out.Kwh = out.Kwh.Add(piece)
				out.Amount = out.Amount.Add(piece.Mul(bd.Price))
				out.KwhByBand[bd.Band] = out.KwhByBand[bd.Band].Add(piece)
			}
			t = next
		}
	}
	out.Kwh, out.Amount = out.Kwh.Round(3), out.Amount.Round(2)
	for k, v := range out.KwhByBand {
		out.KwhByBand[k] = v.Round(3)
	}
	return out
}

// ---------------- 开门温升冲击 ----------------

type DoorImpact struct {
	OpenedAt    time.Time       `json:"opened_at"`
	OpenMinutes float64         `json:"open_minutes"`
	StartTempC  decimal.Decimal `json:"start_temp_c"`
	PeakTempC   decimal.Decimal `json:"peak_temp_c"`
	RiseC       decimal.Decimal `json:"rise_c"`
	RecoveryMin *float64        `json:"recovery_min"` // 关门后回落到 开门温度+0.5℃ 以内所需分钟；窗口内未恢复为 nil
}

// DoorImpacts 识别连续开门区段，统计温升峰值与关门后恢复时长（恢复观察窗 90 分钟）。
func DoorImpacts(rs []RoomReading) []DoorImpact {
	out := []DoorImpact{}
	half := decimal.RequireFromString("0.5")
	for i := 0; i < len(rs); i++ {
		if !rs[i].Door || (i > 0 && rs[i-1].Door) {
			continue
		}
		start := rs[i-1+boolToInt(i == 0)] // 开门前最后一条读数作为基准温度
		j := i
		for j < len(rs) && rs[j].Door {
			j++
		}
		closedAt := rs[min(j, len(rs)-1)].At
		im := DoorImpact{OpenedAt: rs[i].At, OpenMinutes: closedAt.Sub(rs[i].At).Minutes(), StartTempC: start.TempC, PeakTempC: start.TempC}
		limit := closedAt.Add(90 * time.Minute)
		for k := i; k < len(rs) && !rs[k].At.After(limit); k++ {
			if k > j && rs[k].Door {
				break // 下一次开门
			}
			if rs[k].TempC.GreaterThan(im.PeakTempC) {
				im.PeakTempC = rs[k].TempC
			}
			if k >= j && im.RecoveryMin == nil && !rs[k].TempC.GreaterThan(start.TempC.Add(half)) {
				m := rs[k].At.Sub(closedAt).Minutes()
				im.RecoveryMin = &m
			}
		}
		im.RiseC = im.PeakTempC.Sub(start.TempC)
		out = append(out, im)
		i = j
	}
	return out
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
