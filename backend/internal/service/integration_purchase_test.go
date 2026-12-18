//go:build integration

package service

import (
	"context"
	"errors"
	"testing"

	"github.com/tarnMart/cold-chain-wms/backend/internal/rbac"
)

func TestPurchaseFlow(t *testing.T) {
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

	sup, err := ps.SavePartner(ctx, PartnerReq{PartnerCode: "S001", PartnerName: "内蒙牧业", PartnerType: "SUPPLIER", PaymentDays: 30})
	if err != nil {
		t.Fatal(err)
	}
	cus, _ := ps.SavePartner(ctx, PartnerReq{PartnerCode: "K001", PartnerName: "张记餐饮", PartnerType: "CUSTOMER"})
	if _, err := ps.SavePartner(ctx, PartnerReq{PartnerCode: "S001", PartnerName: "重复", PartnerType: "SUPPLIER"}); !isBiz(err) {
		t.Fatal("编码重复应拒绝")
	}
	supID, cusID := sup["id"].(int64), cus["id"].(int64)

	// 校验：代管货主不能下采购单；客户不能当供应商；商品须属于货主
	for name, req := range map[string]POReq{
		"代管货主":    {OwnerID: 2, SupplierID: supID, Lines: []POLineReq{{SkuID: 2, OrderQty: 10, UnitPrice: d("30")}}},
		"客户当供应商":  {OwnerID: 1, SupplierID: cusID, Lines: []POLineReq{{SkuID: 1, OrderQty: 10, UnitPrice: d("30")}}},
		"商品不属于货主": {OwnerID: 1, SupplierID: supID, Lines: []POLineReq{{SkuID: 2, OrderQty: 10, UnitPrice: d("30")}}},
		"空单":      {OwnerID: 1, SupplierID: supID},
		"单价为 0":   {OwnerID: 1, SupplierID: supID, Lines: []POLineReq{{SkuID: 1, OrderQty: 10, UnitPrice: d("0")}}},
	} {
		if _, err := ps.SavePO(ctx, 2, req); !isBiz(err) {
			t.Fatalf("%s 应拒绝: %v", name, err)
		}
	}
	// dock1(id=2) 下单：牛腩 100 件 @28 元/kg，苹果 50 件 @6.5
	po, err := ps.SavePO(ctx, 2, POReq{OwnerID: 1, SupplierID: supID, ExpectedDate: "2026-12-20", Lines: []POLineReq{
		{SkuID: 1, OrderQty: 100, UnitPrice: d("28")}, {SkuID: 3, OrderQty: 50, UnitPrice: d("6.5")}}})
	if err != nil {
		t.Fatal(err)
	}
	no := po["po_no"].(string)
	if v := scalar[string](t, db, `SELECT SUM(est_weight_kg)::text FROM pur_order_line l JOIN pur_order o ON o.id=l.po_id WHERE o.po_no=$1`, no); v != "3500.000" {
		t.Fatalf("预估重量应为 100×25 + 50×20 = 3500，实际 %s", v)
	}
	line1 := scalar[int64](t, db, `SELECT l.id FROM pur_order_line l JOIN pur_order o ON o.id=l.po_id WHERE o.po_no=$1 AND l.line_no=1`, no)

	recv := func(qty int, lineID int64, owner, sku int64) error {
		_, err := inv.ReceivePutaway(ctx, 2, InboundReq{OwnerID: owner, SkuID: sku, OrderNo: "IN-PO", ProdDate: "2026-12-01", CargoCenterTempC: -18,
			UnitPurchaseCost: d("1"), POLineID: lineID, Lines: []InboundLine{{LocationID: 1, Qty: qty, GrossKg: d("1300"), PalletTareKg: d("25")}}})
		return err
	}
	if err := recv(50, line1, 1, 1); !isBiz(err) {
		t.Fatal("草稿状态不能收货")
	}
	if _, err := ps.Action(ctx, 2, "DOCK_CLERK", POActionReq{PoNo: no, Action: "approve"}); !isBiz(err) {
		t.Fatal("不能审批自己下的单")
	}
	if _, err := ps.Action(ctx, 1, "BOSS", POActionReq{PoNo: no, Action: "approve"}); err != nil {
		t.Fatal(err)
	}
	if _, err := ps.SavePO(ctx, 2, POReq{PoNo: no, OwnerID: 1, SupplierID: supID, Lines: []POLineReq{{SkuID: 1, OrderQty: 1, UnitPrice: d("1")}}}); !isBiz(err) {
		t.Fatal("已审批不能修改")
	}
	if err := recv(50, line1, 1, 3); !isBiz(err) {
		t.Fatal("商品与采购单行不一致应拒绝")
	}
	if err := recv(101, line1, 1, 1); !isBiz(err) {
		t.Fatal("超出采购数量应拒绝")
	}
	// 到货 50 件：单价按订单 28（忽略前端传的 1），供应商按订单
	if err := recv(50, line1, 1, 1); err != nil {
		t.Fatal(err)
	}
	if v := scalar[string](t, db, `SELECT unit_purchase_cost::text||'|'||supplier_name||'|'||(supplier_id IS NOT NULL)::text FROM inv_batch WHERE po_line_id=$1`, line1); v != "28.0000|内蒙牧业|true" {
		t.Fatalf("批次应带订单单价与供应商: %s", v)
	}
	if st := scalar[string](t, db, `SELECT status FROM pur_order WHERE po_no=$1`, no); st != "PARTIAL" {
		t.Fatalf("应为部分到货 %s", st)
	}
	// 净重 = 1300 - 25 - 50×0.5 = 1250，到货重量累加
	if v := scalar[string](t, db, `SELECT received_qty||'|'||received_weight_kg FROM pur_order_line WHERE id=$1`, line1); v != "50|1250.000" {
		t.Fatalf("到货累计 %s", v)
	}
	if _, err := ps.Action(ctx, 1, "BOSS", POActionReq{PoNo: no, Action: "cancel"}); !isBiz(err) {
		t.Fatal("已有到货不能作废")
	}
	if _, err := ps.Action(ctx, 1, "BOSS", POActionReq{PoNo: no, Action: "close"}); !isBiz(err) {
		t.Fatal("关闭须填原因")
	}
	if _, err := ps.Action(ctx, 1, "BOSS", POActionReq{PoNo: no, Action: "close", Reason: "供应商缺货，剩余不再送"}); err != nil {
		t.Fatal(err)
	}
	if err := recv(10, line1, 1, 1); !isBiz(err) {
		t.Fatal("已关闭不能再收货")
	}
	if _, err := ps.SavePartner(ctx, PartnerReq{ID: supID, PartnerCode: "S001", PartnerName: "内蒙牧业", PartnerType: "SUPPLIER", Status: 2}); err != nil {
		t.Fatalf("采购单已关闭，供应商可停用: %v", err)
	}

	// 收齐自动完结
	po2, _ := ps.SavePO(ctx, 2, POReq{OwnerID: 1, SupplierID: cusID + 0, Lines: []POLineReq{{SkuID: 1, OrderQty: 50, UnitPrice: d("27")}}})
	if po2 != nil {
		t.Fatal("客户不能作为供应商")
	}
	sup2, _ := ps.SavePartner(ctx, PartnerReq{PartnerCode: "S002", PartnerName: "大连海产", PartnerType: "BOTH"})
	po2, err = ps.SavePO(ctx, 2, POReq{OwnerID: 1, SupplierID: sup2["id"].(int64), Lines: []POLineReq{{SkuID: 1, OrderQty: 50, UnitPrice: d("27")}}})
	if err != nil {
		t.Fatal(err)
	}
	ps.Action(ctx, 1, "BOSS", POActionReq{PoNo: po2["po_no"].(string), Action: "approve"})
	l2 := scalar[int64](t, db, `SELECT l.id FROM pur_order_line l JOIN pur_order o ON o.id=l.po_id WHERE o.po_no=$1`, po2["po_no"])
	_, err = inv.ReceivePutaway(ctx, 2, InboundReq{OwnerID: 1, SkuID: 1, OrderNo: "IN-PO2", ProdDate: "2026-12-01", CargoCenterTempC: -18, POLineID: l2,
		Lines: []InboundLine{{LocationID: 2, Qty: 50, GrossKg: d("1300"), PalletTareKg: d("25")}}})
	if err != nil {
		t.Fatal(err)
	}
	if st := scalar[string](t, db, `SELECT status FROM pur_order WHERE po_no=$1`, po2["po_no"]); st != "RECEIVED" {
		t.Fatalf("收齐应自动完结 %s", st)
	}
}
