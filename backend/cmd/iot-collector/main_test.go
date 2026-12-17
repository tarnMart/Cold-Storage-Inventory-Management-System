package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

func reading(i int) Reading {
	v := decimal.NewFromInt(int64(-18))
	return Reading{At: time.Unix(int64(1_800_000_000+i*60), 0), TempC: &v}
}

// 服务端先宕机（503），恢复后积压一次补传；重启进程从落盘缓存续传。
func TestBufferAndRetry(t *testing.T) {
	var up atomic.Bool
	var got atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Device-Token") != "tok" {
			w.WriteHeader(401)
			return
		}
		if !up.Load() {
			w.WriteHeader(503)
			return
		}
		var body struct{ Readings []Reading }
		_ = json.NewDecoder(r.Body).Decode(&body)
		got.Add(int64(len(body.Readings)))
		_, _ = w.Write([]byte(`{"accepted":1}`))
	}))
	defer srv.Close()
	dir := t.TempDir()
	u := uploader{server: srv.URL, client: srv.Client()}
	d := DeviceCfg{Code: "TH-X", Token: "tok"}

	q := loadQueue(dir, d.Code)
	for i := 0; i < 3; i++ {
		q.push(reading(i))
	}
	if res, _ := u.send(context.Background(), d.Token, q.peek()); res != sentRetry {
		t.Fatal("503 应判为重试")
	}
	// 模拟进程重启：重新从磁盘加载
	q2 := loadQueue(dir, d.Code)
	if q2.len() != 3 {
		t.Fatalf("重启后应恢复 3 条，实际 %d", q2.len())
	}
	up.Store(true)
	ctx, cancel := context.WithCancel(context.Background())
	wake := make(chan struct{}, 1)
	wake <- struct{}{}
	go pump(ctx, u, d, q2, wake)
	deadline := time.Now().Add(3 * time.Second)
	for q2.len() > 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	if got.Load() != 3 || loadQueue(dir, d.Code).len() != 0 {
		t.Fatalf("应补传 3 条并清空缓存，got=%d", got.Load())
	}
}

func TestRejectDropsBatch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(422)
		_, _ = w.Write([]byte(`{"error":"温度越界"}`))
	}))
	defer srv.Close()
	u := uploader{server: srv.URL, client: srv.Client()}
	if res, msg := u.send(context.Background(), "tok", []Reading{reading(0)}); res != sentReject || msg != "温度越界" {
		t.Fatalf("%v %s", res, msg)
	}
}

func TestQueueCap(t *testing.T) {
	q := &queue{path: t.TempDir() + "/x.json"}
	for i := 0; i < maxQueue; i++ {
		q.items = append(q.items, reading(i))
	}
	if n := q.push(reading(maxQueue)); n != 1 || q.len() != maxQueue || !q.items[0].At.Equal(reading(1).At) {
		t.Fatalf("超上限应丢最早一条 dropped=%d", n)
	}
}

func TestSimSourceContinuity(t *testing.T) {
	s := newSimSource(Config{Devices: []DeviceCfg{
		{Code: "TH-F01", Type: "SENSOR", Zone: "FROZEN", Setpoint: -18, Volume: 1200, Factor: 1.2, StartTemp: -17.6, Meter: "EM-F01"},
		{Code: "EM-F01", Type: "METER", StartKwh: 50000}}})
	now := time.Date(2026, 12, 17, 2, 0, 0, 0, time.Local)
	first := s.Sample(now)
	for i := 1; i <= 60; i++ {
		s.Sample(now.Add(time.Duration(i) * time.Minute))
	}
	last := s.Sample(now.Add(61 * time.Minute))
	if first["EM-F01"].KwhTotal.LessThan(decimal.NewFromInt(50000)) || !last["EM-F01"].KwhTotal.GreaterThan(*first["EM-F01"].KwhTotal) {
		t.Fatal("电表读数应从仿真末值续走且单调递增")
	}
	// 1200m³×1.2×0.42/24 ≈ 25 kW，一小时约 25 kWh
	if e := last["EM-F01"].KwhTotal.Sub(*first["EM-F01"].KwhTotal); e.LessThan(decimal.NewFromInt(18)) || e.GreaterThan(decimal.NewFromInt(40)) {
		t.Fatalf("一小时电量 %s 不合理", e)
	}
	if tc := last["TH-F01"].TempC; tc.LessThan(decimal.NewFromInt(-21)) || tc.GreaterThan(decimal.NewFromInt(-15)) {
		t.Fatalf("凌晨无作业温度应在设定点附近: %s", tc)
	}
}
