//go:build integration

package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

// 基础资料维护 + 移库 + 盘点 + 3PL 月结（最低起租补差、装卸费绑定、重复出账防护）
func TestBetaFeatures(t *testing.T) {
	db := setupDB(t)
	defer db.Close()
	ctx := context.Background()
	var be *BizError
	ms := &MasterService{DB: db}
	inv := &InventoryService{DB: db}
	bill := &BillingService{DB: db}

	// --- 基础资料 ---
	if _, err := ms.SaveRoom(ctx, RoomReq{RoomCode: "X", RoomName: "x", TempZone: "FROZEN", MinTempC: d("-10"), MaxTempC: d("-20"), VolumeM3: d("1"), CostWeightFactor: d("1")}); !errors.As(err, &be) {
		t.Fatal("温度上下限颠倒应拒绝")
	}
	room, err := ms.SaveRoom(ctx, RoomReq{RoomCode: "CR-F02", RoomName: "2号冷冻间", TempZone: "FROZEN", MinTempC: d("-20"), MaxTempC: d("-16"), VolumeM3: d("800"), MaxPallets: 120, CostWeightFactor: d("1.2")})
	if err != nil {
		t.Fatal(err)
	}
	gen := GenerateLocsReq{RoomID: room["id"].(int64), Aisles: 2, Racks: 2, Levels: 2, PickFaceLevel1: true}
	gen.DryRun = true
	if r, err := ms.GenerateLocations(ctx, gen); err != nil || r["count"] != 8 {
		t.Fatalf("预览 %v %v", r, err)
	}
	gen.DryRun = false
	if r, err := ms.GenerateLocations(ctx, gen); err != nil || r["created"] != 8 {
		t.Fatalf("生成 %v %v", r, err)
	}
	if r, _ := ms.GenerateLocations(ctx, gen); r["skipped"] != 8 {
		t.Fatal("重复生成应全部跳过")
	}
	if n := scalar[int](t, db, `SELECT COUNT(*) FROM base_location WHERE loc_code LIKE 'CR-F02-%' AND loc_type='PICK_FACE'`); n != 4 {
		t.Fatalf("首层拆零位应为 4，got %d", n)
	}
	if _, err := ms.SaveSku(ctx, SkuReq{OwnerID: 1, SkuCode: "BEEF-BRISKET", SkuName: "x", CategoryCode: "X", ReqTempZone: "FROZEN", StdUnitWeightKg: d("1"), WeightTolerancePct: d("5"), ShelfLifeDays: 1}); !errors.As(err, &be) || be.Msg != "商品编码已存在" {
		t.Fatalf("重复编码应返回可读错误, got %v", err)
	}
	if _, err := ms.SaveUser(ctx, 1, UserReq{Username: "u1", DisplayName: "u", Role: "KEEPER", Password: "123"}); !errors.As(err, &be) {
		t.Fatal("短密码应拒绝")
	}
	if _, err := ms.SaveUser(ctx, 1, UserReq{ID: 1, Username: "boss", DisplayName: "老板", Role: "BOSS", Status: 2}); !errors.As(err, &be) {
		t.Fatal("不能停用自己")
	}

	// --- 3PL 货主(id=2, 4 元/吨·天, 最低 15 天, 装卸 10 元/吨) 入库 1 吨冻虾 ---
	in, err := inv.ReceivePutaway(ctx, 1, InboundReq{OwnerID: 2, SkuID: 2, OrderNo: "IN-3PL", ProdDate: "2026-11-01", CargoCenterTempC: -18,
		Lines: []InboundLine{{LocationID: 1, LpnCode: "LPN-S", Qty: 100, GrossKg: d("1055"), PalletTareKg: d("25")}}})
	if err != nil || !in.Lines[0].NetKg.Equal(d("1000")) {
		t.Fatalf("入库 %+v %v", in, err)
	}
	balID := scalar[int64](t, db, `SELECT id FROM inv_balance WHERE lpn_code='LPN-S'`)

	// --- 移库：冷冻→保鲜拒绝；冷冻→冷冻拣货位成功并写两条 MOVE 流水 ---
	if _, err := inv.Move(ctx, 1, MoveReq{BalanceID: balID, ToLocationID: 3}); !errors.As(err, &be) {
		t.Fatal("移入保鲜库应拒绝")
	}
	if _, err := inv.Move(ctx, 1, MoveReq{BalanceID: balID, ToLocationID: 2}); err != nil {
		t.Fatal(err)
	}
	if n := scalar[int](t, db, `SELECT COUNT(*) FROM inv_ledger WHERE tx_type='MOVE' AND lpn_code='LPN-S'`); n != 2 {
		t.Fatal("移库应写出入两条流水")
	}

	// --- 盘点：实盘 100 件 999 kg → -1 kg 调整 ---
	if _, err := inv.CycleAdjust(ctx, 1, AdjustReq{BalanceID: balID, CountedQty: 100, CountedWeight: d("999")}); !errors.As(err, &be) {
		t.Fatal("无原因应拒绝")
	}
	if r, err := inv.CycleAdjust(ctx, 1, AdjustReq{BalanceID: balID, CountedQty: 100, CountedWeight: d("999"), Reason: "月度抽盘"}); err != nil || !r["delta_weight_kg"].(decimal.Decimal).Equal(d("-1")) {
		t.Fatalf("盘点 %v %v", r, err)
	}

	// --- 11 月计提 3 天冷藏费（1 吨→0.999 吨 × 4 元）, 入库装卸费归到 11 月 ---
	snap := &SnapshotService{DB: db}
	for _, day := range []string{"2026-11-28", "2026-11-29", "2026-11-30"} {
		dt, _ := time.Parse("2006-01-02", day)
		if _, err := snap.RunDaily(ctx, dt); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(ctx, `UPDATE fin_handling_charge SET occurred_date='2026-11-28' WHERE owner_id=2`); err != nil {
		t.Fatal(err)
	}

	// 出库整托 998 kg，12 月出清
	alloc, err := inv.AllocateFEFO(ctx, AllocateReq{OwnerID: 2, Items: []AllocateItem{{SkuID: 2, Qty: 100}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := inv.WeighShip(ctx, 1, WeighShipReq{OrderNo: alloc.OrderNo, Lines: []WeighShipLine{{AllocationID: alloc.Picks[0].AllocationID, ScannedLpn: "LPN-S", Qty: 100, NetKg: d("998")}}}); err != nil {
		t.Fatal(err)
	}

	nov, err := bill.Build(ctx, StatementReq{OwnerID: 2, Period: "2026-11"})
	if err != nil {
		t.Fatal(err)
	}
	// 3 × 0.999 × 4 = 11.988 → 11.99；入库装卸 10.00
	if !nov.StorageFee.Equal(d("11.99")) || !nov.HandlingFee.Equal(d("10")) || !nov.Total.Equal(d("21.99")) || !nov.MinTopUp.IsZero() {
		t.Fatalf("11 月账单 %+v", nov)
	}
	if _, err := bill.Build(ctx, StatementReq{OwnerID: 1, Period: "2026-11"}); !errors.As(err, &be) {
		t.Fatal("自营货主不出账")
	}
	if _, err := bill.Issue(ctx, 1, StatementReq{OwnerID: 2, Period: "2026-12"}); !errors.As(err, &be) {
		t.Fatal("未结束账期不能出账")
	}
	issued, err := bill.Issue(ctx, 1, StatementReq{OwnerID: 2, Period: "2026-11"})
	if err != nil || issued.Issued == nil {
		t.Fatalf("出账 %v", err)
	}
	if _, err := bill.Issue(ctx, 1, StatementReq{OwnerID: 2, Period: "2026-11"}); !errors.As(err, &be) {
		t.Fatal("重复出账应拒绝")
	}
	if n := scalar[int](t, db, `SELECT COUNT(*) FROM fin_handling_charge WHERE owner_id=2 AND statement_id IS NOT NULL`); n != 1 {
		t.Fatal("入库装卸费应绑定到 11 月账单")
	}
	// 事后改合同单价不影响已出账单
	if _, err := db.Exec(ctx, `UPDATE base_owner SET unit_storage_rate=99 WHERE id=2`); err != nil {
		t.Fatal(err)
	}
	again, _ := bill.Build(ctx, StatementReq{OwnerID: 2, Period: "2026-11"})
	if !again.Total.Equal(d("21.99")) || again.Issued == nil {
		t.Fatalf("已出账单应返回固化快照 %+v", again)
	}
	if _, err := db.Exec(ctx, `UPDATE base_owner SET unit_storage_rate=4 WHERE id=2`); err != nil {
		t.Fatal(err)
	}

	// --- 应收：分次收款、超收拦截、收齐后不可再收 / 不可作废 ---
	no := issued.Issued.StatementNo
	today := time.Now().Format("2006-01-02")
	if r, err := bill.Receive(ctx, 1, ReceiptReq{StatementNo: no, Amount: d("10"), Method: "BANK", ReceivedOn: today}); err != nil || r.Status != "PARTIAL" || !r.Outstanding.Equal(d("11.99")) {
		t.Fatalf("部分收款 %+v %v", r, err)
	}
	if _, err := bill.Receive(ctx, 1, ReceiptReq{StatementNo: no, Amount: d("12"), Method: "BANK", ReceivedOn: today}); !errors.As(err, &be) {
		t.Fatal("超收应拒绝")
	}
	if _, err := bill.Receive(ctx, 1, ReceiptReq{StatementNo: no, Amount: d("1"), Method: "BANK", ReceivedOn: "2020-01-01"}); !errors.As(err, &be) {
		t.Fatal("收款日早于出账日应拒绝")
	}
	if r, err := bill.Receive(ctx, 1, ReceiptReq{StatementNo: no, Amount: d("11.99"), Method: "WECHAT", ReceivedOn: today}); err != nil || r.Status != "PAID" {
		t.Fatalf("收齐 %+v %v", r, err)
	}
	if _, err := bill.Receive(ctx, 1, ReceiptReq{StatementNo: no, Amount: d("0.01"), Method: "BANK", ReceivedOn: today}); !errors.As(err, &be) {
		t.Fatal("已收齐不能再收")
	}
	if _, err := bill.Void(ctx, VoidReq{StatementNo: no, Reason: "x"}); !errors.As(err, &be) {
		t.Fatal("已收款账单不能作废")
	}
	// --- 作废未收款账单后可重新出账 ---
	oct, err := bill.Issue(ctx, 1, StatementReq{OwnerID: 2, Period: "2026-10"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bill.Void(ctx, VoidReq{StatementNo: oct.Issued.StatementNo, Reason: "计费口径调整"}); err != nil {
		t.Fatal(err)
	}
	if again, err := bill.Issue(ctx, 1, StatementReq{OwnerID: 2, Period: "2026-10"}); err != nil || again.Issued.StatementNo == oct.Issued.StatementNo {
		t.Fatalf("作废后应可重新出账 %v", err)
	}

	// 12 月：批次出清，已计 3 天 < 15 天 → 补 12 天 × 日均 3.996 = 47.95；出库装卸 0.998 × 10 = 9.98
	dec, err := bill.Build(ctx, StatementReq{OwnerID: 2, Period: "2026-12"})
	if err != nil {
		t.Fatal(err)
	}
	if !dec.MinTopUp.Equal(d("47.95")) || !dec.HandlingFee.Equal(d("9.98")) || !dec.Total.Equal(d("57.93")) {
		t.Fatalf("12 月账单 %+v", dec)
	}
}
