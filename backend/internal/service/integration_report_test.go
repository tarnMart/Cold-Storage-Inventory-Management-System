//go:build integration

package service

import (
	"context"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/tarnMart/cold-chain-wms/backend/internal/rbac"
)

func TestStockMovementReport(t *testing.T) {
	db := setupDB(t)
	defer db.Close()
	base := context.Background()
	store := rbac.NewStore(db)
	if err := store.Reload(base); err != nil {
		t.Fatal(err)
	}
	ps := &PurchaseService{DB: db, RBAC: store}
	inv := &InventoryService{DB: db, RBAC: store}
	rep := &ReportService{DB: db}
	day1 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.Local)
	day2 := time.Date(2026, 12, 3, 10, 0, 0, 0, time.Local)
	at := func(t time.Time) context.Context { return WithClock(base, func() time.Time { return t }) }
	n := func(v int) decimal.Decimal { return decimal.NewFromInt(int64(v)) }

	// 12-01 按采购单收 50 件（1250kg @28 = 35000）
	sup, _ := ps.SavePartner(base, PartnerReq{PartnerCode: "S001", PartnerName: "内蒙牧业", PartnerType: "SUPPLIER", PaymentDays: 30})
	po, _ := ps.SavePO(base, 2, POReq{OwnerID: 1, SupplierID: sup["id"].(int64), Lines: []POLineReq{{SkuID: 1, OrderQty: 50, UnitPrice: d("28")}}})
	if _, err := ps.Action(base, 1, "BOSS", POActionReq{PoNo: po["po_no"].(string), Action: "approve"}); err != nil {
		t.Fatal(err)
	}
	line := scalar[int64](t, db, `SELECT l.id FROM pur_order_line l JOIN pur_order o ON o.id=l.po_id WHERE o.po_no=$1`, po["po_no"].(string))
	if _, err := inv.ReceivePutaway(at(day1), 2, InboundReq{OwnerID: 1, SkuID: 1, OrderNo: "IN-RPT", ProdDate: "2026-11-20", CargoCenterTempC: -18,
		POLineID: line, Lines: []InboundLine{{LocationID: 1, Qty: 50, GrossKg: d("1300"), PalletTareKg: d("25")}}}); err != nil {
		t.Fatal(err)
	}
	// 12-03 销售 20 件（500kg @40）→ 客户退回 4 件（100kg）→ 报损；盘点少 1 件 25kg
	cus, _ := ps.SavePartner(base, PartnerReq{PartnerCode: "K001", PartnerName: "张记餐饮", PartnerType: "CUSTOMER", PaymentDays: 15})
	so, _ := ps.SaveSO(base, 2, SOReq{OwnerID: 1, CustomerID: cus["id"].(int64), Lines: []SOLineReq{{SkuID: 1, OrderQty: 20, UnitPrice: d("40")}}})
	if _, err := ps.SOAction(base, 1, "BOSS", SOActionReq{SoNo: so["so_no"].(string), Action: "approve"}); err != nil {
		t.Fatal(err)
	}
	a, err := inv.AllocateFEFO(at(day2), AllocateReq{SONo: so["so_no"].(string), Items: []AllocateItem{{SkuID: 1, Qty: 20}}})
	if err != nil {
		t.Fatal(err)
	}
	var wl []WeighShipLine
	for _, p := range a.Picks {
		wl = append(wl, WeighShipLine{AllocationID: p.AllocationID, ScannedLpn: p.LpnCode, Qty: p.Qty, NetKg: d("25").Mul(n(p.Qty)), WeightSource: "SCALE_AUTO"})
	}
	if _, err := inv.WeighShip(at(day2), 2, WeighShipReq{OrderNo: a.OrderNo, Lines: wl}); err != nil {
		t.Fatal(err)
	}
	b1 := scalar[int64](t, db, `SELECT id FROM inv_batch LIMIT 1`)
	ret, err := ps.SaveReturn(at(day2), 2, "BOSS", ReturnReq{Direction: "SALES", RefOrderNo: a.OrderNo, Reason: "包装破损", Lines: []ReturnLineReq{{BatchID: b1, Qty: 4}}})
	if err != nil {
		t.Fatal(err)
	}
	rno := ret["return_no"].(string)
	if _, err := ps.ReturnAction(at(day2), 1, "BOSS", ReturnActionReq{ReturnNo: rno, Action: "approve"}); err != nil {
		t.Fatal(err)
	}
	rl := scalar[int64](t, db, `SELECT l.id FROM ret_order_line l JOIN ret_order o ON o.id=l.return_id WHERE o.return_no=$1`, rno)
	if _, err := ps.ReceiveSalesReturn(at(day2), 2, "DOCK_CLERK", ReturnWeighReq{ReturnNo: rno, Lines: []ReturnWeighLine{{LineID: rl, NetKg: d("100"), LocationID: 2}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := ps.QCSalesReturn(at(day2), 2, "KEEPER", ReturnQCReq{ReturnNo: rno, LineID: rl, Result: "FAIL", Remark: "压塌"}); err != nil {
		t.Fatal(err)
	}
	bal := scalar[int64](t, db, `SELECT id FROM inv_balance WHERE batch_id=$1 AND inv_status='AVAILABLE' AND qty>0 LIMIT 1`, b1)
	if _, err := inv.CycleAdjust(at(day2), 2, AdjustReq{BalanceID: bal, CountedQty: 29, CountedWeight: d("725"), Reason: "月度抽盘"}); err != nil {
		t.Fatal(err)
	}

	get := func(from, to time.Time, showCost bool) *MovementRow {
		t.Helper()
		r, err := rep.StockMovement(base, MovementReq{From: from, To: to, GroupBy: "sku", ShowCost: showCost})
		if err != nil {
			t.Fatal(err)
		}
		if r.Unreconciled != 0 || len(r.Rows) != 1 {
			t.Fatalf("应 1 行且账实一致: rows=%d unreconciled=%d", len(r.Rows), r.Unreconciled)
		}
		return r.Rows[0]
	}
	// 只含 12-01：期初 0，收 50 / 1250kg / 35000，期末 50
	r := get(day1, day1, true)
	if r.Open.Qty != 0 || r.Buckets["in_purchase"].Qty != 50 || r.Buckets["in_purchase"].Kg.StringFixed(3) != "1250.000" ||
		r.Buckets["in_purchase"].Cost.StringFixed(2) != "35000.00" || r.Close.Qty != 50 {
		t.Fatalf("12-01: %+v / %+v", r.Buckets["in_purchase"], r.Close)
	}
	// 12-02 ~ 12-03：期初 50；销售 −20/−500kg；退回 +4/+100kg；报损 −4/−100kg；盘点 −1/−25kg；期末 29 / 725kg
	r = get(day1.AddDate(0, 0, 1), day2, true)
	chk := map[string][2]string{"out_sales": {"-20", "-500.000"}, "in_return": {"4", "100.000"}, "out_damage": {"-4", "-100.000"}, "adjust": {"-1", "-25.000"}, "in_purchase": {"0", "0.000"}}
	for k, want := range chk {
		got := r.Buckets[k]
		if decimal.NewFromInt(got.Qty).String() != want[0] || got.Kg.StringFixed(3) != want[1] {
			t.Fatalf("12-03 %s: %d / %s，应为 %v", k, got.Qty, got.Kg.StringFixed(3), want)
		}
	}
	if r.Open.Qty != 50 || r.Close.Qty != 29 || r.Close.Kg.StringFixed(3) != "725.000" || r.Close.Cost.StringFixed(2) != "20300.00" {
		t.Fatalf("12-03 期初 / 期末: %+v / %+v", r.Open, r.Close)
	}
	// 销售收入 = 500×40 − 100×40（退回）= 16000
	if r.SalesAmount == nil || r.SalesAmount.StringFixed(2) != "16000.00" {
		t.Fatalf("销售收入: %v", r.SalesAmount)
	}
	// 无成本权限：不返回成本与销售收入
	r = get(day1, day2, false)
	if r.Close.Cost != nil || r.SalesAmount != nil {
		t.Fatal("无权限不应返回成本")
	}
	// 按批次 / 按货主分组同样账实一致；期初 + 收 − 发 = 期末
	for _, g := range []string{"batch", "owner"} {
		res, err := rep.StockMovement(base, MovementReq{From: day1, To: day2, GroupBy: g, ShowCost: true})
		if err != nil || res.Unreconciled != 0 || len(res.Rows) == 0 {
			t.Fatalf("%s: %v unreconciled=%d", g, err, res.Unreconciled)
		}
	}
	if _, err := rep.StockMovement(base, MovementReq{From: day2, To: day1}); err == nil {
		t.Fatal("截止早于起始应拒绝")
	}
	det, err := rep.MovementDetail(base, day2, day2, 1, 1, 0, true)
	if err != nil || len(det) < 4 {
		t.Fatalf("明细: %v %d", err, len(det))
	}
}
