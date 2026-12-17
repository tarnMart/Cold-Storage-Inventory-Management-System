//go:build integration

// 端到端集成测试：TEST_DATABASE_URL=postgres://... go test -tags integration ./internal/service/
// 会 DROP SCHEMA public 重建，切勿指向生产库。
package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"
)

func d(s string) decimal.Decimal { return decimal.RequireFromString(s) }

func setupDB(t *testing.T) *pgxpool.Pool {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL 未设置")
	}
	ctx := context.Background()
	db, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public;`); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob("../../migrations/*.up.sql")
	sort.Strings(files)
	for _, f := range files {
		sql, _ := os.ReadFile(f)
		if _, err := db.Exec(ctx, string(sql)); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
	}
	seed, _ := os.ReadFile("../../migrations/seed/demo_seed.sql")
	if _, err := db.Exec(ctx, string(seed)); err != nil {
		t.Fatalf("seed: %v", err)
	}
	return db
}

func scalar[T any](t *testing.T, db *pgxpool.Pool, sql string, args ...any) T {
	var v T
	if err := db.QueryRow(context.Background(), sql, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return v
}

func TestEndToEndDockFlow(t *testing.T) {
	db := setupDB(t)
	defer db.Close()
	ctx := context.Background()
	inv := &InventoryService{DB: db}

	// 温区防呆：冻牛腩(FROZEN) 放进保鲜库位 → 阻断
	_, err := inv.ReceivePutaway(ctx, 1, InboundReq{OwnerID: 1, SkuID: 1, OrderNo: "IN-X", ProdDate: "2026-12-01", CargoCenterTempC: -18,
		Lines: []InboundLine{{LocationID: 3, Qty: 10, GrossKg: d("260")}}})
	var be *BizError
	if !errors.As(err, &be) {
		t.Fatalf("应温区拦截, got %v", err)
	}
	// 中心温度超标且无授权 → 阻断
	if _, err = inv.ReceivePutaway(ctx, 1, InboundReq{OwnerID: 1, SkuID: 1, OrderNo: "IN-X", ProdDate: "2026-12-01", CargoCenterTempC: -8,
		Lines: []InboundLine{{LocationID: 1, Qty: 10, GrossKg: d("260")}}}); !errors.As(err, &be) {
		t.Fatalf("应测温拦截, got %v", err)
	}

	// 两批入库：老批次（更早到期）60 件，新批次 80 件
	old, err := inv.ReceivePutaway(ctx, 1, InboundReq{OwnerID: 1, SkuID: 1, OrderNo: "IN-1", ProdDate: "2026-06-01", CargoCenterTempC: -18,
		UnitPurchaseCost: d("28"), Lines: []InboundLine{{LocationID: 1, LpnCode: "LPN-A", Qty: 60, GrossKg: d("1530"), PalletTareKg: d("25")}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := inv.ReceivePutaway(ctx, 1, InboundReq{OwnerID: 1, SkuID: 1, OrderNo: "IN-2", ProdDate: "2026-12-01", CargoCenterTempC: -18,
		UnitPurchaseCost: d("29"), Lines: []InboundLine{{LocationID: 2, LpnCode: "LPN-B", Qty: 80, GrossKg: d("2049"), PalletTareKg: d("25"),
			WeightSource: "MANUAL_INPUT", RawScaleKg: ptr(d("2050")), ManualReason: "地磅抖动复称"}}}); err != nil {
		t.Fatal(err)
	}
	// LPN-A 净重 = 1530 - 25 - 60×0.5 = 1475
	if got := scalar[decimal.Decimal](t, db, `SELECT weight_kg FROM inv_balance WHERE lpn_code='LPN-A'`); !got.Equal(d("1475")) {
		t.Fatalf("净重错误 %s", got)
	}
	_ = old

	// FEFO：要 100 件 → 先取完老批次 60，再从新批次取 40
	alloc, err := inv.AllocateFEFO(ctx, AllocateReq{OwnerID: 1, CustomerName: "张记餐饮", Items: []AllocateItem{{SkuID: 1, Qty: 100, UnitSalePrice: ptr(d("36"))}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(alloc.Picks) != 2 || alloc.Picks[0].LpnCode != "LPN-A" || alloc.Picks[0].Qty != 60 || alloc.Picks[1].Qty != 40 {
		t.Fatalf("FEFO 结果错误 %+v", alloc.Picks)
	}
	// 一货两卖：剩余可用 40，再要 41 应失败
	if _, err := inv.AllocateFEFO(ctx, AllocateReq{OwnerID: 1, Items: []AllocateItem{{SkuID: 1, Qty: 41}}}); !errors.As(err, &be) {
		t.Fatal("超卖应失败")
	}

	// 取消预占：锁定 10 件后取消，可用量恢复
	tmp, err := inv.AllocateFEFO(ctx, AllocateReq{OwnerID: 1, Items: []AllocateItem{{SkuID: 1, Qty: 10}}})
	if err != nil {
		t.Fatal(err)
	}
	if c, err := inv.CancelOrder(ctx, CancelReq{OrderNo: tmp.OrderNo}); err != nil || c.ReleasedQty != 10 {
		t.Fatalf("取消失败 %+v %v", c, err)
	}
	if _, err := inv.CancelOrder(ctx, CancelReq{OrderNo: tmp.OrderNo}); !errors.As(err, &be) {
		t.Fatal("重复取消应拒绝")
	}
	if q := scalar[int](t, db, `SELECT qty - locked_qty FROM inv_balance WHERE lpn_code='LPN-B'`); q != 40 {
		t.Fatalf("取消后 LPN-B 可用应恢复为 40, got %d", q)
	}

	// 扫错托盘 → 拒绝
	_, err = inv.WeighShip(ctx, 2, WeighShipReq{OrderNo: alloc.OrderNo, Lines: []WeighShipLine{
		{AllocationID: alloc.Picks[0].AllocationID, ScannedLpn: "LPN-B", Qty: 60, NetKg: d("1470")}}})
	if !errors.As(err, &be) {
		t.Fatal("扫错托盘应拒绝")
	}

	// 正常过磅：LPN-A 整托售罄实重 1470.80 → 账面 1475 残余 4.20 自动干耗核销
	ship, err := inv.WeighShip(ctx, 2, WeighShipReq{OrderNo: alloc.OrderNo, Lines: []WeighShipLine{
		{AllocationID: alloc.Picks[0].AllocationID, ScannedLpn: "LPN-A", Qty: 60, NetKg: d("1470.80")},
		{AllocationID: alloc.Picks[1].AllocationID, ScannedLpn: "LPN-B", Qty: 40, NetKg: d("1001.5")},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if !ship.AutoShrinkageKg.Equal(d("4.2")) || !ship.ReceivableAmt.Equal(d("89002.8")) {
		t.Fatalf("出库结果错误 %+v", ship)
	}
	if n := scalar[int](t, db, `SELECT COUNT(*) FROM inv_ledger WHERE tx_type='SHRINKAGE_AUTO' AND lpn_code='LPN-A' AND change_weight_kg=-4.2`); n != 1 {
		t.Fatal("缺少干耗流水")
	}
	if w := scalar[decimal.Decimal](t, db, `SELECT weight_kg FROM inv_balance WHERE lpn_code='LPN-A'`); !w.IsZero() {
		t.Fatal("尾箱未清零")
	}
	if q := scalar[int](t, db, `SELECT qty - locked_qty FROM inv_balance WHERE lpn_code='LPN-B'`); q != 40 {
		t.Fatalf("LPN-B 可用应剩 40, got %d", q)
	}
	// 重复过磅 → 拒绝
	if _, err := inv.WeighShip(ctx, 2, WeighShipReq{OrderNo: alloc.OrderNo}); !errors.As(err, &be) {
		t.Fatal("重复出库应拒绝")
	}
	// 出库装卸费 = 2.4723 吨 × 15 = 37.08
	if amt := scalar[decimal.Decimal](t, db, `SELECT amount FROM fin_handling_charge WHERE charge_type='OUTBOUND_LOAD'`); !amt.Equal(d("37.08")) {
		t.Fatalf("装卸费错误 %s", amt)
	}
	// 流水追加写
	if _, err := db.Exec(ctx, `UPDATE inv_ledger SET remark='x'`); err == nil {
		t.Fatal("流水应禁止修改")
	}

	// 日终快照 + 电费两级分摊：总表 1000 元，只有冷间 1 有货 → 全部落到 LPN-B 批次
	if _, err := db.Exec(ctx, `INSERT INTO fin_daily_electricity (bill_date, room_id, kwh, amount) VALUES ('2026-12-15', 0, 1200, 1000)`); err != nil {
		t.Fatal(err)
	}
	snap := &SnapshotService{DB: db}
	day := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	n, err := snap.RunDaily(ctx, day)
	if err != nil || n != 1 {
		t.Fatalf("快照 n=%d err=%v", n, err)
	}
	if _, err := snap.RunDaily(ctx, day); err != nil { // 重跑幂等
		t.Fatal(err)
	}
	var fee, elec, w decimal.Decimal
	if err := db.QueryRow(ctx, `SELECT daily_storage_fee, daily_elec_cost_alloc, eod_weight_kg FROM dw_daily_batch_snapshot WHERE snap_date='2026-12-15'`).Scan(&fee, &elec, &w); err != nil {
		t.Fatal(err)
	}
	// LPN-B: 1984 - 1001.5 = 982.5 kg；自营货主按 3.5 元/吨·天 计内部仓租 = 3.4388
	if !w.Equal(d("982.5")) || !elec.Equal(d("1000")) || !fee.Equal(d("3.4388")) {
		t.Fatalf("快照错误 w=%s elec=%s fee=%s", w, elec, fee)
	}
}

func ptr[T any](v T) *T { return &v }
