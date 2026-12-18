// worker：每分钟巡检 IoT 设备离线；每日 00:15（园区时区）先由智能电表读数生成前一日峰谷电费，再固化日终快照。
// 也支持 `worker -date 2026-12-14` 手工补跑（电费 + 快照）。
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"time"

	"github.com/tarnMart/cold-chain-wms/backend/internal/config"
	"github.com/tarnMart/cold-chain-wms/backend/internal/service"
)

func main() {
	date := flag.String("date", "", "补跑指定日期 YYYY-MM-DD 后退出")
	flag.Parse()
	cfg := config.Load()
	// 单据号、业务日期按园区时区（容器里通常是 UTC）
	if loc, err := time.LoadLocation(cfg.Timezone); err == nil {
		time.Local = loc
	}
	loc, err := time.LoadLocation(cfg.Timezone)
	if err != nil {
		log.Fatal(err)
	}
	db, err := config.NewPool(context.Background(), cfg.DatabaseURL, cfg.Timezone)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	svc := &service.SnapshotService{DB: db}
	var notifier service.Notifier
	if u := os.Getenv("WECOM_WEBHOOK"); u != "" {
		notifier = service.WeComNotifier{URL: u}
	}
	iot := &service.IoTService{DB: db, Notifier: notifier}

	run := func(day time.Time) {
		if res, err := iot.BuildDailyElectricity(context.Background(), day); err != nil {
			log.Printf("meter electricity %s failed: %v", day.Format("2006-01-02"), err)
		} else {
			for _, r := range res {
				if r.Incomplete {
					log.Printf("电表 room=%d %s 日终后暂无读数，电量可能偏少，补跑会更新", r.RoomID, day.Format("2006-01-02"))
				}
				if r.Resets > 0 {
					log.Printf("电表 room=%d %s 检测到 %d 次读数回退（换表/清零），请核对", r.RoomID, day.Format("2006-01-02"), r.Resets)
				}
			}
		}
		n, err := svc.RunDaily(context.Background(), day)
		if err != nil {
			log.Printf("snapshot %s failed: %v", day.Format("2006-01-02"), err)
			return
		}
		log.Printf("snapshot %s done, %d rows", day.Format("2006-01-02"), n)
	}
	if *date != "" {
		d, err := time.ParseInLocation("2006-01-02", *date, loc)
		if err != nil {
			log.Fatal(err)
		}
		run(d)
		return
	}
	go func() {
		for range time.Tick(time.Minute) {
			if _, err := iot.CheckOffline(context.Background()); err != nil {
				log.Printf("offline check failed: %v", err)
			}
		}
	}()
	for {
		now := time.Now().In(loc)
		next := time.Date(now.Year(), now.Month(), now.Day(), 0, 15, 0, 0, loc) // 留 15 分钟等电表上报日终读数
		if !next.After(now) {
			next = next.AddDate(0, 0, 1)
		}
		time.Sleep(time.Until(next))
		run(next.AddDate(0, 0, -1)) // 00:15 结算的是"昨天"
	}
}
