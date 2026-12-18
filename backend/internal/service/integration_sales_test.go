//go:build integration

package service

import (
	"context"
	"errors"
	"testing"

	"github.com/shopspring/decimal"

	"github.com/tarnMart/cold-chain-wms/backend/internal/rbac"
)

func TestSalesFlow(t *testing.T) {
	db := setupDB(t)
	defer db.Close()
	ctx := context.Background()
	store := rbac.NewStore(db)
	if err := store.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	var be *BizError
	isBiz := func(err error) bool { return errors.As(err, &be) }
	ps := &PurchaseService{DB: db, RBAC: store}
	inv := &InventoryService{DB: db, RBAC: store}

	// 备货：自营牛腩两托 60 + 80 件
	for i, q := range []int{60, 80} {
		if _, err := inv.ReceivePutaway(ctx, 1, InboundReq{OwnerID: 1, SkuID: 1, OrderNo: "IN-S", ProdDate: "2026-11-0" + string(rune('1'+i)), CargoCenterTempC: -18,
			UnitPurchaseCost: d("28"), Lines: []InboundLine{{LocationID: int64(1 + i), Qty: q, GrossKg: d("2000"), PalletTareKg: d("25")}}}); err != nil {
			t.Fatal(err)
		}
	}
	cus, _ := ps.SavePartner(ctx, PartnerReq{PartnerCode: "K001", PartnerName: "张记餐饮", PartnerType: "CUSTOMER"})
	sup, _ := ps.SavePartner(ctx, PartnerReq{PartnerCode: "S001", PartnerName: "内蒙牧业", PartnerType: "SUPPLIER"})
	cusID := cus["id"].(int64)

	for name, req := range map[string]SOReq{
		"代管货主":   {OwnerID: 2, CustomerID: cusID, Lines: []SOLineReq{{SkuID: 2, OrderQty: 10, UnitPrice: d("40")}}},
		"供应商当客户": {OwnerID: 1, CustomerID: sup["id"].(int64), Lines: []SOLineReq{{SkuID: 1, OrderQty: 10, UnitPrice: d("40")}}},
		"商品重复行":  {OwnerID: 1, CustomerID: cusID, Lines: []SOLineReq{{SkuID: 1, OrderQty: 10, UnitPrice: d("40")}, {SkuID: 1, OrderQty: 5, UnitPrice: d("40")}}},
	} {
		if _, err := ps.SaveSO(ctx, 2, req); !isBiz(err) {
			t.Fatalf("%s 应拒绝: %v", name, err)
		}
	}
	so, err := ps.SaveSO(ctx, 2, SOReq{OwnerID: 1, CustomerID: cusID, DeliveryDate: "2026-12-20", Lines: []SOLineReq{{SkuID: 1, OrderQty: 100, UnitPrice: d("36")}}})
	if err != nil {
		t.Fatal(err)
	}
	no := so["so_no"].(string)
	alloc := func(qty int) (*AllocateResp, error) {
		price := d("1")
		return inv.AllocateFEFO(ctx, AllocateReq{SONo: no, OwnerID: 2, CustomerName: "伪造客户", Items: []AllocateItem{{SkuID: 1, Qty: qty, UnitSalePrice: &price}}})
	}
	if _, err := alloc(10); !isBiz(err) {
		t.Fatal("草稿不能配货")
	}
	if _, err := ps.SOAction(ctx, 2, "DOCK_CLERK", SOActionReq{SoNo: no, Action: "approve"}); !isBiz(err) {
		t.Fatal("不能审批自己的销售单")
	}
	if _, err := ps.SOAction(ctx, 1, "BOSS", SOActionReq{SoNo: no, Action: "approve"}); err != nil {
		t.Fatal(err)
	}
	if _, err := alloc(101); !isBiz(err) {
		t.Fatal("超出销售数量应拒绝")
	}
	// 第一车 70 件：FEFO 先老托 60 再新托 10；货主、客户、售价以订单为准
	a1, err := alloc(70)
	if err != nil {
		t.Fatal(err)
	}
	if v := scalar[string](t, db, `SELECT owner_id||'|'||customer_name||'|'||(customer_id IS NOT NULL)::text FROM ob_order WHERE order_no=$1`, a1.OrderNo); v != "1|张记餐饮|true" {
		t.Fatalf("出库单应取订单货主客户: %s", v)
	}
	if v := scalar[string](t, db, `SELECT DISTINCT unit_sale_price::text FROM ob_allocation a JOIN ob_order o ON o.id=a.order_id WHERE o.order_no=$1`, a1.OrderNo); v != "36.0000" {
		t.Fatalf("售价应取订单 36: %s", v)
	}
	if _, err := alloc(31); !isBiz(err) {
		t.Fatal("已配 70，剩 30，配 31 应拒绝")
	}
	if _, err := ps.SOAction(ctx, 1, "BOSS", SOActionReq{SoNo: no, Action: "close", Reason: "x"}); !isBiz(err) {
		t.Fatal("有已配货未发时不能关闭")
	}
	// 过磅：第二托缺 2 件（只发 8）
	var lines []WeighShipLine
	for _, p := range a1.Picks {
		q := p.Qty
		if q == 10 {
			q = 8
		}
		lines = append(lines, WeighShipLine{AllocationID: p.AllocationID, ScannedLpn: p.LpnCode, Qty: q, NetKg: d("25").Mul(decimal.NewFromInt(int64(q))), WeightSource: "SCALE_AUTO"})
	}
	if _, err := inv.WeighShip(ctx, 2, WeighShipReq{OrderNo: a1.OrderNo, Lines: lines}); err != nil {
		t.Fatal(err)
	}
	// 已发 68 件 1700kg × 36 = 61200；缺的 2 件回到待发 → 未发 32
	if v := scalar[string](t, db, `SELECT allocated_qty||'|'||shipped_qty||'|'||shipped_weight_kg||'|'||shipped_amount FROM so_order_line l JOIN so_order o ON o.id=l.so_id WHERE o.so_no=$1`, no); v != "0|68|1700.000|61200.00" {
		t.Fatalf("发货回写: %s", v)
	}
	if st := scalar[string](t, db, `SELECT status FROM so_order WHERE so_no=$1`, no); st != "PARTIAL" {
		t.Fatalf("应为部分发货 %s", st)
	}
	// 第二车配 32 后取消 → 配货量退回
	a2, err := alloc(32)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := inv.CancelOrder(ctx, CancelReq{OrderNo: a2.OrderNo}); err != nil {
		t.Fatal(err)
	}
	if v := scalar[int](t, db, `SELECT allocated_qty FROM so_order_line l JOIN so_order o ON o.id=l.so_id WHERE o.so_no=$1`, no); v != 0 {
		t.Fatalf("取消后配货应退回 %d", v)
	}
	// 再配 32 并发齐 → 已发齐
	a3, err := alloc(32)
	if err != nil {
		t.Fatal(err)
	}
	lines = nil
	for _, p := range a3.Picks {
		lines = append(lines, WeighShipLine{AllocationID: p.AllocationID, ScannedLpn: p.LpnCode, Qty: p.Qty, NetKg: d("25").Mul(decimal.NewFromInt(int64(p.Qty))), WeightSource: "SCALE_AUTO"})
	}
	if _, err := inv.WeighShip(ctx, 2, WeighShipReq{OrderNo: a3.OrderNo, Lines: lines}); err != nil {
		t.Fatal(err)
	}
	if st := scalar[string](t, db, `SELECT status FROM so_order WHERE so_no=$1`, no); st != "SHIPPED" {
		t.Fatalf("发齐应自动完结 %s", st)
	}
	if _, err := alloc(1); !isBiz(err) {
		t.Fatal("已发齐不能再配货")
	}
	// 作废 / 关闭
	so2, _ := ps.SaveSO(ctx, 2, SOReq{OwnerID: 1, CustomerID: cusID, Lines: []SOLineReq{{SkuID: 3, OrderQty: 10, UnitPrice: d("9")}}})
	if _, err := ps.SOAction(ctx, 2, "DOCK_CLERK", SOActionReq{SoNo: so2["so_no"].(string), Action: "cancel"}); err != nil {
		t.Fatalf("草稿可作废: %v", err)
	}
	if _, err := ps.SaveSO(ctx, 2, SOReq{SoNo: so2["so_no"].(string), OwnerID: 1, CustomerID: cusID, Lines: []SOLineReq{{SkuID: 3, OrderQty: 1, UnitPrice: d("9")}}}); !isBiz(err) {
		t.Fatal("已作废不能修改")
	}
}
