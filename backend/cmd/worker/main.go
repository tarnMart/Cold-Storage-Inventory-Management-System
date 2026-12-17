// worker 每日 00:05（园区时区）固化前一日日终快照；也支持 `worker -date 2026-12-14` 手工补跑。
package main

import (
	"context"
	"flag"
	"log"
	"time"

	"github.com/tarnMart/cold-chain-wms/backend/internal/config"
	"github.com/tarnMart/cold-chain-wms/backend/internal/service"
)

func main() {
	date := flag.String("date", "", "补跑指定日期 YYYY-MM-DD 后退出")
	flag.Parse()
	cfg := config.Load()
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

	run := func(day time.Time) {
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
	for {
		now := time.Now().In(loc)
		next := time.Date(now.Year(), now.Month(), now.Day(), 0, 5, 0, 0, loc)
		if !next.After(now) {
			next = next.AddDate(0, 0, 1)
		}
		time.Sleep(time.Until(next))
		run(next.AddDate(0, 0, -1)) // 00:05 固化的是"昨天"的日终结存
	}
}
