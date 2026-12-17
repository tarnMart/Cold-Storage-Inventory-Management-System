// Package iotsim 冷间温湿度与能耗的简化物理模型：仿真器与采集端 -simulate 模式共用。
package iotsim

import (
	"math"
	"math/rand/v2"
	"time"
)

type Profile struct {
	Zone         string  // FROZEN / DEEP_FREEZE / CHILLED
	SetpointC    float64 // 运行设定点（区间中值）
	VolumeM3     float64
	WeightFactor float64
}

type Room struct {
	P        Profile
	TempC    float64
	rnd      *rand.Rand
	doorTill time.Time
	fault    [2]time.Time // 制冷故障区间
}

func New(p Profile, rnd *rand.Rand) *Room { return &Room{P: p, TempC: p.SetpointC, rnd: rnd} }

// OpenDoor 从 at 起开门 d。
func (r *Room) OpenDoor(at time.Time, d time.Duration) { r.doorTill = at.Add(d) }

// Fault 制冷机组在 [from, to) 失效（压缩机跳机），制冷量降到 15%。
func (r *Room) Fault(from, to time.Time) { r.fault = [2]time.Time{from, to} }

func (r *Room) DoorOpenAt(t time.Time) bool { return t.Before(r.doorTill) }

func (r *Room) faulty(t time.Time) bool { return !t.Before(r.fault[0]) && t.Before(r.fault[1]) }

// Step 推进 dt 到时刻 at，返回温度、湿度、门磁、该步平均功率 kW。
func (r *Room) Step(at time.Time, dt time.Duration) (temp, hum float64, door bool, kw float64) {
	m := dt.Minutes()
	door = r.DoorOpenAt(at)
	rise := 0.32 // 冻库开门每分钟温升 ℃
	if r.P.Zone == "CHILLED" {
		rise = 0.24
	}
	ambient := r.P.SetpointC + 9
	// 压缩机启停周期 40 分钟，带出 ±0.35℃ 的正常波动
	target := r.P.SetpointC + 0.35*math.Sin(2*math.Pi*float64(at.Unix()%2400)/2400)
	cooling := 1.0
	switch {
	case door:
		r.TempC = math.Min(ambient, r.TempC+rise*m)
	case r.faulty(at):
		cooling = 0.15
		r.TempC += (ambient + 6 - r.TempC) * (1 - math.Exp(-m/260)) // 无制冷向环境温度漂移
	default:
		r.TempC += (target - r.TempC) * (1 - math.Exp(-m/12)) // 关门后约 12 分钟时间常数拉回
	}
	r.TempC += r.rnd.NormFloat64() * 0.06
	base := r.P.VolumeM3 * r.P.WeightFactor * 0.42 / 24 // kW，≈ 容积×权重×0.42 kWh/日
	effort := 1 + math.Min(0.6, math.Max(0, r.TempC-r.P.SetpointC)*0.12)
	if door {
		effort += 0.35
	}
	kw = base * effort * cooling * (0.95 + 0.1*r.rnd.Float64())
	hum = 72 + r.rnd.NormFloat64()*2.5
	if r.P.Zone == "CHILLED" {
		hum = 89 + r.rnd.NormFloat64()*2
	}
	if door {
		hum = math.Min(98, hum+8)
	}
	return math.Round(r.TempC*10) / 10, math.Round(hum*10) / 10, door, kw
}
