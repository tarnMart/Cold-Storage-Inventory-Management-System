// iot-collector 冷库边缘采集端：定时采样 → 每设备本地队列（落盘，断网/重启不丢）→ 批量上报 /api/v1/iot/ingest。
//
//	iot-collector -config collector.json -spool ./spool
//
// 驱动：目前只有 "simulate"（按冷间物理模型生成温湿度、门磁、电表读数，用于演示与联调）。
// Modbus-TCP / MQTT 现场驱动需对接具体 PLC 与电表点表，尚未实现：实现 Source 接口即可接入，上报与缓存逻辑不变。
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math/rand/v2"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/shopspring/decimal"

	"github.com/tarnMart/cold-chain-wms/backend/internal/iotsim"
)

type DeviceCfg struct {
	Code      string  `json:"code"`
	Token     string  `json:"token"`
	Type      string  `json:"type"` // SENSOR / METER
	Zone      string  `json:"zone"`
	Setpoint  float64 `json:"setpoint_c"`
	Volume    float64 `json:"volume_m3"`
	Factor    float64 `json:"weight_factor"`
	StartTemp float64 `json:"start_temp_c"`
	StartKwh  float64 `json:"start_kwh"`
	Meter     string  `json:"meter"`
}

type Config struct {
	Server   string      `json:"server"`
	Driver   string      `json:"driver"`
	Interval int         `json:"interval_sec"`
	Devices  []DeviceCfg `json:"devices"`
}

// Reading 与服务端 IngestReading 同构。
type Reading struct {
	At          time.Time        `json:"at"`
	TempC       *decimal.Decimal `json:"temp_c,omitempty"`
	HumidityPct *decimal.Decimal `json:"humidity_pct,omitempty"`
	DoorOpen    bool             `json:"door_open"`
	KwhTotal    *decimal.Decimal `json:"kwh_total,omitempty"`
}

// Source 现场驱动接口：每次采样返回各设备的一条读数（key = 设备编码）。
type Source interface {
	Sample(now time.Time) map[string]Reading
}

const (
	maxBatch = 500
	maxQueue = 50000 // 每设备最多缓存约一个月的分钟级读数
)

// queue 每设备待上报队列，变更即落盘。
type queue struct {
	mu    sync.Mutex
	path  string
	items []Reading
}

func loadQueue(dir, code string) *queue {
	q := &queue{path: filepath.Join(dir, code+".json")}
	if b, err := os.ReadFile(q.path); err == nil {
		if err := json.Unmarshal(b, &q.items); err != nil {
			log.Printf("[%s] 缓存文件损坏，已忽略: %v", code, err)
		} else if len(q.items) > 0 {
			log.Printf("[%s] 恢复本地缓存 %d 条待上报", code, len(q.items))
		}
	}
	return q
}

func (q *queue) persist() {
	b, _ := json.Marshal(q.items)
	tmp := q.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err == nil {
		_ = os.Rename(tmp, q.path) // 原子替换，掉电不会留下半个文件
	}
}

func (q *queue) push(r Reading) (dropped int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.items = append(q.items, r)
	if n := len(q.items) - maxQueue; n > 0 {
		q.items, dropped = q.items[n:], n
	}
	q.persist()
	return dropped
}

func (q *queue) peek() []Reading {
	q.mu.Lock()
	defer q.mu.Unlock()
	n := min(len(q.items), maxBatch)
	return append([]Reading(nil), q.items[:n]...)
}

func (q *queue) drop(n int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.items = q.items[n:]
	q.persist()
}

func (q *queue) len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.items)
}

type uploader struct {
	server string
	client *http.Client
}

type sendResult int

const (
	sentOK     sendResult = iota
	sentRetry             // 网络错误 / 5xx / 401：保留数据稍后重试
	sentReject            // 422 / 400：数据本身不合法，丢弃本批避免堵死队列
)

func (u uploader) send(ctx context.Context, token string, batch []Reading) (sendResult, string) {
	body, _ := json.Marshal(map[string]any{"readings": batch})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.server+"/api/v1/iot/ingest", bytes.NewReader(body))
	if err != nil {
		return sentRetry, err.Error()
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Device-Token", token)
	resp, err := u.client.Do(req)
	if err != nil {
		return sentRetry, err.Error()
	}
	defer resp.Body.Close()
	var r map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&r)
	switch {
	case resp.StatusCode == 200:
		return sentOK, fmt.Sprintf("accepted=%v dup=%v opened=%v", r["accepted"], r["duplicates"], r["opened_alarms"])
	case resp.StatusCode == 400 || resp.StatusCode == 422:
		return sentReject, fmt.Sprint(r["error"])
	default:
		return sentRetry, fmt.Sprintf("http %d %v", resp.StatusCode, r["error"])
	}
}

// pump 单设备上报循环：失败指数退避（5s → 5min），成功后立刻继续清空积压。
func pump(ctx context.Context, u uploader, d DeviceCfg, q *queue, wake <-chan struct{}) {
	backoff := 5 * time.Second
	for {
		for q.len() > 0 {
			batch := q.peek()
			res, msg := u.send(ctx, d.Token, batch)
			switch res {
			case sentOK:
				q.drop(len(batch))
				backoff = 5 * time.Second
				if q.len() > 0 {
					log.Printf("[%s] 补传 %d 条，剩余 %d：%s", d.Code, len(batch), q.len(), msg)
				}
				continue
			case sentReject:
				q.drop(len(batch))
				log.Printf("[%s] 服务端拒收 %d 条（已丢弃）：%s", d.Code, len(batch), msg)
				continue
			}
			log.Printf("[%s] 上报失败，%s 后重试（积压 %d 条）：%s", d.Code, backoff, q.len(), msg)
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			backoff = min(backoff*2, 5*time.Minute)
		}
		select {
		case <-ctx.Done():
			return
		case <-wake:
		}
	}
}

// ---------------- 模拟驱动 ----------------

type simSource struct {
	rooms           map[string]*iotsim.Room
	meterOf         map[string]string
	kwh             map[string]float64
	sensors, meters []DeviceCfg
	rnd             *rand.Rand
	last            time.Time
}

func newSimSource(c Config) *simSource {
	s := &simSource{rooms: map[string]*iotsim.Room{}, meterOf: map[string]string{}, kwh: map[string]float64{}, rnd: rand.New(rand.NewPCG(uint64(time.Now().UnixNano()), 7))}
	for _, d := range c.Devices {
		if d.Type == "SENSOR" {
			r := iotsim.New(iotsim.Profile{Zone: d.Zone, SetpointC: d.Setpoint, VolumeM3: d.Volume, WeightFactor: d.Factor}, s.rnd)
			if d.StartTemp != 0 {
				r.TempC = d.StartTemp
			}
			s.rooms[d.Code], s.meterOf[d.Code] = r, d.Meter
			s.sensors = append(s.sensors, d)
		} else {
			s.kwh[d.Code] = d.StartKwh
			s.meters = append(s.meters, d)
		}
	}
	return s
}

func (s *simSource) Sample(now time.Time) map[string]Reading {
	dt := time.Minute
	if !s.last.IsZero() {
		dt = now.Sub(s.last)
	}
	s.last = now
	out := map[string]Reading{}
	h := now.Hour()
	for _, d := range s.sensors {
		r := s.rooms[d.Code]
		// 作业时段每分钟约 1.5% 概率开门 2~8 分钟
		if h >= 6 && h < 20 && !r.DoorOpenAt(now) && s.rnd.Float64() < 0.015*dt.Minutes() {
			r.OpenDoor(now, time.Duration(2+s.rnd.IntN(7))*time.Minute)
		}
		temp, hum, door, kw := r.Step(now, dt)
		s.kwh[s.meterOf[d.Code]] += kw * dt.Hours()
		tv, hv := decimal.NewFromFloat(temp), decimal.NewFromFloat(hum)
		out[d.Code] = Reading{At: now, TempC: &tv, HumidityPct: &hv, DoorOpen: door}
	}
	for _, m := range s.meters {
		if m.Code == "EM-MAIN" {
			s.kwh[m.Code] += 3 * dt.Hours()
		}
		v := decimal.NewFromFloat(s.kwh[m.Code]).Round(3)
		out[m.Code] = Reading{At: now, KwhTotal: &v}
	}
	return out
}

func main() {
	cfgPath := flag.String("config", "collector.json", "采集端配置（设备编码、令牌、驱动）")
	spool := flag.String("spool", "spool", "本地缓存目录")
	flag.Parse()
	b, err := os.ReadFile(*cfgPath)
	if err != nil {
		log.Fatal(err)
	}
	var cfg Config
	if err := json.Unmarshal(b, &cfg); err != nil {
		log.Fatal(err)
	}
	if cfg.Interval <= 0 {
		cfg.Interval = 60
	}
	if cfg.Driver == "" {
		cfg.Driver = "simulate"
	}
	var src Source
	switch cfg.Driver {
	case "simulate":
		src = newSimSource(cfg)
	default:
		log.Fatalf("驱动 %q 暂不支持（当前仅 simulate；Modbus-TCP/MQTT 需按现场点表实现 Source 接口）", cfg.Driver)
	}
	if err := os.MkdirAll(*spool, 0o700); err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	u := uploader{server: cfg.Server, client: &http.Client{Timeout: 15 * time.Second}}
	queues, wakes := map[string]*queue{}, map[string]chan struct{}{}
	for _, d := range cfg.Devices {
		q := loadQueue(*spool, d.Code)
		w := make(chan struct{}, 1)
		queues[d.Code], wakes[d.Code] = q, w
		go pump(ctx, u, d, q, w)
		w <- struct{}{}
	}
	log.Printf("iot-collector 启动：%d 台设备，驱动 %s，每 %d 秒采样，上报 %s", len(cfg.Devices), cfg.Driver, cfg.Interval, cfg.Server)
	tick := time.NewTicker(time.Duration(cfg.Interval) * time.Second)
	defer tick.Stop()
	for {
		now := time.Now().Truncate(time.Second)
		for code, r := range src.Sample(now) {
			if q := queues[code]; q != nil {
				if n := q.push(r); n > 0 {
					log.Printf("[%s] 缓存超过 %d 条，丢弃最早 %d 条", code, maxQueue, n)
				}
				select {
				case wakes[code] <- struct{}{}:
				default:
				}
			}
		}
		select {
		case <-ctx.Done():
			log.Print("收到退出信号，未上报数据已保存在本地缓存，下次启动续传")
			return
		case <-tick.C:
		}
	}
}
