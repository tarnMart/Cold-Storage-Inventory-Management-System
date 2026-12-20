package main

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"

	"github.com/tarnMart/cold-chain-wms/backend/internal/config"
	"github.com/tarnMart/cold-chain-wms/backend/internal/handler"
	mw "github.com/tarnMart/cold-chain-wms/backend/internal/middleware"
	"github.com/tarnMart/cold-chain-wms/backend/internal/rbac"
	"github.com/tarnMart/cold-chain-wms/backend/internal/service"
)

func main() {
	cfg := config.Load()
	// 单据号、业务日期按园区时区（容器里通常是 UTC）
	if loc, err := time.LoadLocation(cfg.Timezone); err == nil {
		time.Local = loc
	}
	if len(cfg.JWTSecret) < 32 {
		log.Fatal("JWT_SECRET 必须设置且不少于 32 字符")
	}
	db, err := config.NewPool(context.Background(), cfg.DatabaseURL, cfg.Timezone)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	var locker mw.Locker = &mw.LocalLocker{}
	if cfg.RedisAddr != "" {
		locker = mw.RedisLocker{R: redis.NewClient(&redis.Options{Addr: cfg.RedisAddr})}
	} else {
		log.Print("REDIS_ADDR 未设置：幂等短锁使用进程内实现（仅限单实例部署）")
	}

	var notifier service.Notifier
	if u := os.Getenv("WECOM_WEBHOOK"); u != "" {
		notifier = service.WeComNotifier{URL: u}
	} else {
		log.Print("WECOM_WEBHOOK 未设置：告警只在系统内展示，不推送企业微信")
	}

	r := gin.New()
	r.Use(gin.Logger(), gin.Recovery())
	store := rbac.NewStore(db)
	if err := store.Reload(context.Background()); err != nil {
		log.Fatalf("加载角色权限失败（是否已执行 0006 迁移？）: %v", err)
	}
	api := &handler.API{DB: db, Locker: locker, Secret: []byte(cfg.JWTSecret),
		Inv: &service.InventoryService{DB: db, RBAC: store}, Query: &service.QueryService{DB: db},
		Master: &service.MasterService{DB: db, RBAC: store}, Bill: &service.BillingService{DB: db}, Profit: &service.ProfitService{DB: db},
		IoT:   &service.IoTService{DB: db, Notifier: notifier},
		Roles: &service.RoleService{DB: db, RBAC: store}, Pur: &service.PurchaseService{DB: db, RBAC: store}, Report: &service.ReportService{DB: db}, RBAC: store}
	api.Register(r)
	if dir := os.Getenv("STATIC_DIR"); dir != "" {
		// 单机部署：同端口托管前端构建产物，省去 Nginx
		r.NoRoute(func(c *gin.Context) {
			p := filepath.Join(dir, filepath.Clean("/"+c.Request.URL.Path))
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				c.File(p)
				return
			}
			c.File(filepath.Join(dir, "index.html"))
		})
	}
	log.Printf("api-server listening on %s", cfg.HTTPAddr)
	log.Fatal(r.Run(cfg.HTTPAddr))
}
