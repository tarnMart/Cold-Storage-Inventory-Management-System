//go:build integration

package service

import (
	"context"
	"errors"
	"testing"

	"github.com/shopspring/decimal"

	"github.com/tarnMart/cold-chain-wms/backend/internal/rbac"
)

func TestPartnerLedger(t *testing.T) {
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
	today := scalar[string](t, db, `SELECT CURRENT_DATE::text`)

	// ---- 应付：按采购单收货 50 件（净重 1250kg × 28）→ 应付 35000，账期 45 天 ----
	sup, _ := ps.SavePartner(ctx, PartnerReq{PartnerCode: "S001", PartnerName: "内蒙牧业", PartnerType: "SUPPLIER", PaymentDays: 45})
	supID := sup["id"].(int64)
	po, err := ps.SavePO(ctx, 2, POReq{OwnerID: 1, SupplierID: supID, Lines: []POLineReq{{SkuID: 1, OrderQty: 200, UnitPrice: d("28")}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ps.Action(ctx, 1, "BOSS", POActionReq{PoNo: po["po_no"].(string), Action: "approve"}); err != nil {
		t.Fatal(err)
	}
	line := scalar[int64](t, db, `SELECT l.id FROM pur_order_line l JOIN pur_order o ON o.id=l.po_id WHERE o.po_no=$1`, po["po_no"].(string))
	for _, loc := range []int64{1, 2} {
		if _, err := inv.ReceivePutaway(ctx, 2, InboundReq{OwnerID: 1, SkuID: 1, OrderNo: "IN-L", ProdDate: "2026-12-01", CargoCenterTempC: -18,
			POLineID: line, Lines: []InboundLine{{LocationID: loc, Qty: 50, GrossKg: d("1300"), PalletTareKg: d("25")}}}); err != nil {
			t.Fatal(err)
		}
	}
	if v := scalar[string](t, db, `SELECT COUNT(*)||'|'||SUM(amount)||'|'||MIN(due_date - bill_date)||'|'||MIN(order_no) FROM fin_partner_bill WHERE direction='AP'`); v != "2|70000.00|45|"+po["po_no"].(string) {
		t.Fatalf("应付单: %s", v)
	}
	// 指定核销：第二张付 10000，其余自动
	ap2 := scalar[string](t, db, `SELECT bill_no FROM fin_partner_bill WHERE direction='AP' ORDER BY id DESC LIMIT 1`)
	if _, err := ps.RegisterPayment(ctx, 1, PaymentReq{Direction: "AP", PartnerID: supID, OwnerID: 1, Amount: d("40000"), Method: "BANK", PaidOn: today,
		Allocations: []PaymentAlloc{{BillNo: ap2, Amount: d("10000")}}}); err != nil {
		t.Fatal(err)
	}
	if v := scalar[string](t, db, `SELECT string_agg(status||':'||paid_amount, ',' ORDER BY id) FROM fin_partner_bill WHERE direction='AP'`); v != "PARTIAL:30000.00,PARTIAL:10000.00" {
		t.Fatalf("指定 + 自动核销: %s", v)
	}
	if _, err := ps.RegisterPayment(ctx, 1, PaymentReq{Direction: "AP", PartnerID: supID, OwnerID: 1, Amount: d("100"), Method: "BANK", PaidOn: today,
		Allocations: []PaymentAlloc{{BillNo: ap2, Amount: d("25000.01")}}}); !isBiz(err) {
		t.Fatal("指定核销超过付款金额应拒绝")
	}
	if _, err := ps.RegisterPayment(ctx, 1, PaymentReq{Direction: "AP", PartnerID: supID, OwnerID: 1, Amount: d("30000"), Method: "BANK", PaidOn: today,
		Allocations: []PaymentAlloc{{BillNo: ap2, Amount: d("25000.01")}}}); !isBiz(err) {
		t.Fatal("核销超过单据未结应拒绝")
	}
	if _, err := ps.RegisterPayment(ctx, 1, PaymentReq{Direction: "AR", PartnerID: supID, OwnerID: 1, Amount: d("1"), Method: "BANK", PaidOn: today}); !isBiz(err) {
		t.Fatal("纯供应商不能登记收款")
	}
	if _, err := ps.RegisterPayment(ctx, 1, PaymentReq{Direction: "AP", PartnerID: supID, OwnerID: 2, Amount: d("1"), Method: "BANK", PaidOn: today}); !isBiz(err) {
		t.Fatal("代管货主不能登记往来")
	}
	if _, err := ps.SavePartner(ctx, PartnerReq{ID: supID, PartnerCode: "S001", PartnerName: "内蒙牧业", PartnerType: "CUSTOMER", PaymentDays: 45}); !isBiz(err) {
		t.Fatal("有未付应付不能改为纯客户")
	}

	// ---- 应收：账期 15 天；出库生成应收 ----
	cus, _ := ps.SavePartner(ctx, PartnerReq{PartnerCode: "K001", PartnerName: "张记餐饮", PartnerType: "CUSTOMER", PaymentDays: 15})
	cusID := cus["id"].(int64)
	ship := func(qty int) {
		t.Helper()
		so, err := ps.SaveSO(ctx, 2, SOReq{OwnerID: 1, CustomerID: cusID, Lines: []SOLineReq{{SkuID: 1, OrderQty: qty, UnitPrice: d("40")}}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ps.SOAction(ctx, 1, "BOSS", SOActionReq{SoNo: so["so_no"].(string), Action: "approve"}); err != nil {
			t.Fatal(err)
		}
		a, err := inv.AllocateFEFO(ctx, AllocateReq{SONo: so["so_no"].(string), Items: []AllocateItem{{SkuID: 1, Qty: qty}}})
		if err != nil {
			t.Fatal(err)
		}
		var lines []WeighShipLine
		for _, p := range a.Picks {
			lines = append(lines, WeighShipLine{AllocationID: p.AllocationID, ScannedLpn: p.LpnCode, Qty: p.Qty, NetKg: d("25").Mul(decimal.NewFromInt(int64(p.Qty))), WeightSource: "SCALE_AUTO"})
		}
		if _, err := inv.WeighShip(ctx, 2, WeighShipReq{OrderNo: a.OrderNo, Lines: lines}); err != nil {
			t.Fatal(err)
		}
	}
	ship(10) // 250kg × 40 = 10000
	if v := scalar[string](t, db, `SELECT amount||'|'||(due_date - bill_date)||'|'||status||'|'||(order_no LIKE 'SO%')::text FROM fin_partner_bill WHERE direction='AR'`); v != "10000.00|15|OPEN|true" {
		t.Fatalf("应收单: %s", v)
	}
	// 收款 12000：冲 10000，预收 2000
	pay, err := ps.RegisterPayment(ctx, 1, PaymentReq{Direction: "AR", PartnerID: cusID, OwnerID: 1, Amount: d("12000"), Method: "WECHAT", PaidOn: today})
	if err != nil || pay["unapplied"] != "2000.00" {
		t.Fatalf("超收应留预收 2000: %v %v", pay, err)
	}
	ship(4) // 4000：预收自动冲 2000
	if v := scalar[string](t, db, `SELECT string_agg(status||':'||paid_amount, ',' ORDER BY id) FROM fin_partner_bill WHERE direction='AR'`); v != "PAID:10000.00,PARTIAL:2000.00" {
		t.Fatalf("预收自动冲抵: %s", v)
	}
	// 再收 1500（此时只有第二张未结，冲第二张）；然后作废第一笔 12000 → 只撤销它自己的核销，1500 的核销保留
	if _, err := ps.RegisterPayment(ctx, 1, PaymentReq{Direction: "AR", PartnerID: cusID, OwnerID: 1, Amount: d("1500"), Method: "CASH", PaidOn: today}); err != nil {
		t.Fatal(err)
	}
	if _, err := ps.VoidPayment(ctx, VoidPaymentReq{PaymentNo: pay["payment_no"].(string)}); !isBiz(err) {
		t.Fatal("作废须填写原因")
	}
	if _, err := ps.VoidPayment(ctx, VoidPaymentReq{PaymentNo: pay["payment_no"].(string), Reason: "银行退票"}); err != nil {
		t.Fatal(err)
	}
	if v := scalar[string](t, db, `SELECT string_agg(status||':'||paid_amount, ',' ORDER BY id) FROM fin_partner_bill WHERE direction='AR'`); v != "OPEN:0.00,PARTIAL:1500.00" {
		t.Fatalf("作废后重新冲抵: %s", v)
	}
	if v := scalar[string](t, db, `SELECT COALESCE(SUM(unapplied),0)::text FROM fin_partner_payment WHERE direction='AR' AND status='NORMAL'`); v != "0.00" {
		t.Fatalf("不应残留预收: %s", v)
	}
	if _, err := ps.VoidPayment(ctx, VoidPaymentReq{PaymentNo: pay["payment_no"].(string), Reason: "x"}); !isBiz(err) {
		t.Fatal("不能重复作废")
	}

	// ---- 信用额度：未收 12500，额度 15000；新单 4 件预估 100kg×40=4000 → 超额 ----
	if _, err := ps.SavePartner(ctx, PartnerReq{ID: cusID, PartnerCode: "K001", PartnerName: "张记餐饮", PartnerType: "CUSTOMER", PaymentDays: 15, CreditLimit: d("15000")}); err != nil {
		t.Fatal(err)
	}
	so, _ := ps.SaveSO(ctx, 2, SOReq{OwnerID: 1, CustomerID: cusID, Lines: []SOLineReq{{SkuID: 1, OrderQty: 4, UnitPrice: d("40")}}})
	soNo := so["so_no"].(string)
	if _, err := ps.SOAction(ctx, 1, "BOSS", SOActionReq{SoNo: soNo, Action: "approve"}); !isBiz(err) {
		t.Fatal("超信用额度应拦截")
	}
	if _, err := db.Exec(ctx, `UPDATE sys_user SET role='FINANCE' WHERE id=3`); err != nil {
		t.Fatal(err)
	}
	store.InvalidateUser(3)
	if _, err := ps.SOAction(ctx, 3, "FINANCE", SOActionReq{SoNo: soNo, Action: "approve", OverrideCredit: true}); !isBiz(err) {
		t.Fatal("非超级管理员不能超额放行")
	}
	if _, err := ps.SOAction(ctx, 1, "BOSS", SOActionReq{SoNo: soNo, Action: "approve", OverrideCredit: true}); err != nil {
		t.Fatal(err)
	}
	if v := scalar[int64](t, db, `SELECT credit_override_by FROM so_order WHERE so_no=$1`, soNo); v != 1 {
		t.Fatalf("应记录放行人 %d", v)
	}
	cr, _ := customerCredit(ctx, db, cusID, nowFrom(ctx))
	if cr.Used.StringFixed(2) != "16500.00" || cr.Available.StringFixed(2) != "-1500.00" {
		t.Fatalf("额度占用 = 未收 12500 + 在途 4000: %+v", cr)
	}

	// ---- 对账单：期初 0，3 张单据 − 1 笔有效收款 = 期末 12500（作废的不计）----
	var opening, closing decimal.Decimal
	if err := db.QueryRow(ctx, `SELECT COALESCE((SELECT SUM(amount) FROM fin_partner_bill WHERE direction='AR' AND partner_id=$1),0)
		- COALESCE((SELECT SUM(amount) FROM fin_partner_payment WHERE direction='AR' AND partner_id=$1 AND status='NORMAL'),0), 0`, cusID).Scan(&closing, &opening); err != nil {
		t.Fatal(err)
	}
	if closing.StringFixed(2) != "12500.00" {
		t.Fatalf("期末余额: %s", closing)
	}
}
