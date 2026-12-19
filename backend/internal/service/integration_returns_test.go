//go:build integration

package service

import (
	"context"
	"errors"
	"testing"

	"github.com/shopspring/decimal"

	"github.com/tarnMart/cold-chain-wms/backend/internal/rbac"
)

func TestReturns(t *testing.T) {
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
	rs := &RoleService{DB: db, RBAC: store}
	if _, err := rs.Save(ctx, "BOSS", RoleReq{Code: "TRADER", Name: "业务经理", IsNew: true,
		Perms: []string{"sales.view", "sales.edit", "sales.approve", "purchase.view", "purchase.edit", "purchase.approve"}}); err != nil {
		t.Fatal(err)
	}
	n := func(v int) decimal.Decimal { return decimal.NewFromInt(int64(v)) }

	// 备货：按采购单收两车（各 50 件 / 1250kg @28），应付 2 × 35000
	sup, _ := ps.SavePartner(ctx, PartnerReq{PartnerCode: "S001", PartnerName: "内蒙牧业", PartnerType: "SUPPLIER", PaymentDays: 30})
	supID := sup["id"].(int64)
	po, _ := ps.SavePO(ctx, 2, POReq{OwnerID: 1, SupplierID: supID, Lines: []POLineReq{{SkuID: 1, OrderQty: 100, UnitPrice: d("28")}}})
	if _, err := ps.Action(ctx, 1, "BOSS", POActionReq{PoNo: po["po_no"].(string), Action: "approve"}); err != nil {
		t.Fatal(err)
	}
	poLine := scalar[int64](t, db, `SELECT l.id FROM pur_order_line l JOIN pur_order o ON o.id=l.po_id WHERE o.po_no=$1`, po["po_no"].(string))
	var batches []string
	for _, loc := range []int64{1, 2} {
		r, err := inv.ReceivePutaway(ctx, 2, InboundReq{OwnerID: 1, SkuID: 1, OrderNo: "IN-R", ProdDate: "2026-11-0" + string(rune('0'+loc)), CargoCenterTempC: -18,
			POLineID: poLine, Lines: []InboundLine{{LocationID: loc, Qty: 50, GrossKg: d("1300"), PalletTareKg: d("25")}}})
		if err != nil {
			t.Fatal(err)
		}
		batches = append(batches, r.BatchNo)
	}
	b1 := scalar[int64](t, db, `SELECT id FROM inv_batch WHERE batch_no=$1`, batches[0])
	b2 := scalar[int64](t, db, `SELECT id FROM inv_batch WHERE batch_no=$1`, batches[1])

	// 销售 60 件 @40（FEFO：老批次 50 + 新批次 10），应收 60000
	cus, _ := ps.SavePartner(ctx, PartnerReq{PartnerCode: "K001", PartnerName: "张记餐饮", PartnerType: "CUSTOMER", PaymentDays: 15})
	cusID := cus["id"].(int64)
	so, _ := ps.SaveSO(ctx, 2, SOReq{OwnerID: 1, CustomerID: cusID, Lines: []SOLineReq{{SkuID: 1, OrderQty: 60, UnitPrice: d("40")}}})
	if _, err := ps.SOAction(ctx, 1, "BOSS", SOActionReq{SoNo: so["so_no"].(string), Action: "approve"}); err != nil {
		t.Fatal(err)
	}
	a, err := inv.AllocateFEFO(ctx, AllocateReq{SONo: so["so_no"].(string), Items: []AllocateItem{{SkuID: 1, Qty: 60}}})
	if err != nil {
		t.Fatal(err)
	}
	var wl []WeighShipLine
	for _, p := range a.Picks {
		wl = append(wl, WeighShipLine{AllocationID: p.AllocationID, ScannedLpn: p.LpnCode, Qty: p.Qty, NetKg: d("25").Mul(n(p.Qty)), WeightSource: "SCALE_AUTO"})
	}
	if _, err := inv.WeighShip(ctx, 2, WeighShipReq{OrderNo: a.OrderNo, Lines: wl}); err != nil {
		t.Fatal(err)
	}

	// ---- 销售退货 ----
	sr := func(lines ...ReturnLineReq) (map[string]any, error) {
		return ps.SaveReturn(ctx, 2, "TRADER", ReturnReq{Direction: "SALES", RefOrderNo: a.OrderNo, Reason: "包装破损", Lines: lines})
	}
	if _, err := sr(ReturnLineReq{BatchID: b1, Qty: 51}); !isBiz(err) {
		t.Fatal("退货超过原出库件数应拒绝")
	}
	if _, err := ps.SaveReturn(ctx, 2, "DOCK_CLERK", ReturnReq{Direction: "SALES", RefOrderNo: a.OrderNo, Reason: "包装破损", Lines: []ReturnLineReq{{BatchID: b1, Qty: 1}}}); !isBiz(err) {
		t.Fatal("无销售编辑权限不能建退货单")
	}
	ret, err := sr(ReturnLineReq{BatchID: b1, Qty: 10}, ReturnLineReq{BatchID: b2, Qty: 4})
	if err != nil {
		t.Fatal(err)
	}
	no := ret["return_no"].(string)
	if _, err := sr(ReturnLineReq{BatchID: b1, Qty: 41}); !isBiz(err) {
		t.Fatal("已退 10，剩 40，再退 41 应拒绝")
	}
	lines := func(no string) []int64 {
		rows, _ := db.Query(ctx, `SELECT l.id FROM ret_order_line l JOIN ret_order o ON o.id=l.return_id WHERE o.return_no=$1 ORDER BY l.line_no`, no)
		defer rows.Close()
		var ids []int64
		for rows.Next() {
			var id int64
			_ = rows.Scan(&id)
			ids = append(ids, id)
		}
		return ids
	}
	ids := lines(no)
	if _, err := ps.ReceiveSalesReturn(ctx, 2, "DOCK_CLERK", ReturnWeighReq{ReturnNo: no, Lines: []ReturnWeighLine{{LineID: ids[0], NetKg: d("1")}, {LineID: ids[1], NetKg: d("1")}}}); !isBiz(err) {
		t.Fatal("未审批不能收货")
	}
	if _, err := ps.ReturnAction(ctx, 2, "TRADER", ReturnActionReq{ReturnNo: no, Action: "approve"}); !isBiz(err) {
		t.Fatal("不能审批自己建的退货单")
	}
	frozenLoc := scalar[int64](t, db, `SELECT l.id FROM base_location l JOIN base_cold_room c ON c.id=l.room_id WHERE c.temp_zone='FROZEN' AND NOT l.is_locked ORDER BY l.id LIMIT 1`)
	if _, err := ps.ReturnAction(ctx, 1, "BOSS", ReturnActionReq{ReturnNo: no, Action: "approve"}); err != nil {
		t.Fatal(err)
	}
	_, err = ps.ReceiveSalesReturn(ctx, 2, "DOCK_CLERK", ReturnWeighReq{ReturnNo: no, Lines: []ReturnWeighLine{
		{LineID: ids[0], NetKg: d("249"), LocationID: 3}, {LineID: ids[1], NetKg: d("100"), LocationID: 3}}})
	if !isBiz(err) {
		t.Fatal("冷冻品退货不能收进冷藏库位")
	}
	recv := func(kg1, kg2 string) error {
		_, err := ps.ReceiveSalesReturn(ctx, 2, "DOCK_CLERK", ReturnWeighReq{ReturnNo: no, Lines: []ReturnWeighLine{
			{LineID: ids[0], NetKg: d(kg1), LocationID: frozenLoc}, {LineID: ids[1], NetKg: d(kg2), LocationID: frozenLoc}}})
		return err
	}
	if err := recv("260", "100"); !isBiz(err) {
		t.Fatal("退回重量超过原出库均重 × 1.02 应拒绝复磅")
	}
	if err := recv("249", "100"); err != nil {
		t.Fatal(err)
	}
	// 冲减 249×40 + 100×40 = 13960，按到期日冲应收单
	if v := scalar[string](t, db, `SELECT amount::text FROM ret_order WHERE return_no=$1`, no); v != "13960.00" {
		t.Fatalf("退货金额: %s", v)
	}
	if v := scalar[string](t, db, `SELECT paid_amount||'|'||status FROM fin_partner_bill WHERE direction='AR'`); v != "13960.00|PARTIAL" {
		t.Fatalf("退货冲减应收: %s", v)
	}
	if v := scalar[int](t, db, `SELECT COUNT(*) FROM inv_balance WHERE lpn_code LIKE $1 AND inv_status='HOLD'`, no+"%"); v != 2 {
		t.Fatalf("应有 2 个待检托盘: %d", v)
	}
	// 待检库存不参与配货：可用只剩新批次托盘 40 件
	so2, _ := ps.SaveSO(ctx, 2, SOReq{OwnerID: 1, CustomerID: cusID, Lines: []SOLineReq{{SkuID: 1, OrderQty: 41, UnitPrice: d("40")}}})
	_, _ = ps.SOAction(ctx, 1, "BOSS", SOActionReq{SoNo: so2["so_no"].(string), Action: "approve"})
	if _, err := inv.AllocateFEFO(ctx, AllocateReq{SONo: so2["so_no"].(string), Items: []AllocateItem{{SkuID: 1, Qty: 41}}}); !isBiz(err) {
		t.Fatal("待检托盘不应被配货")
	}
	// 质检：第 1 行放行，第 2 行报损
	if _, err := ps.QCSalesReturn(ctx, 2, "DOCK_CLERK", ReturnQCReq{ReturnNo: no, LineID: ids[0], Result: "PASS"}); !isBiz(err) {
		t.Fatal("无质检权限应拒绝")
	}
	if _, err := ps.QCSalesReturn(ctx, 2, "KEEPER", ReturnQCReq{ReturnNo: no, LineID: ids[0], Result: "PASS"}); err != nil {
		t.Fatal(err)
	}
	if _, err := ps.QCSalesReturn(ctx, 2, "KEEPER", ReturnQCReq{ReturnNo: no, LineID: ids[1], Result: "FAIL"}); !isBiz(err) {
		t.Fatal("报损须填原因")
	}
	r, err := ps.QCSalesReturn(ctx, 2, "KEEPER", ReturnQCReq{ReturnNo: no, LineID: ids[1], Result: "FAIL", Remark: "外箱压塌、解冻"})
	if err != nil || r["completed"] != true {
		t.Fatalf("全部质检后应完成: %v %v", r, err)
	}
	if v := scalar[string](t, db, `SELECT string_agg(inv_status||':'||qty||':'||weight_kg, ',' ORDER BY lpn_code) FROM inv_balance WHERE lpn_code LIKE $1`, no+"%"); v != "AVAILABLE:10:249.000,DAMAGED:0:0.000" {
		t.Fatalf("质检后托盘: %s", v)
	}
	if v := scalar[int](t, db, `SELECT COUNT(*) FROM (SELECT b.id FROM inv_balance b LEFT JOIN inv_ledger l ON l.batch_id=b.batch_id AND l.lpn_code=b.lpn_code
		GROUP BY b.id HAVING b.qty<>COALESCE(SUM(l.change_qty),0) OR b.weight_kg<>COALESCE(SUM(l.change_weight_kg),0)) x`); v != 0 {
		t.Fatalf("流水与余额不平 %d", v)
	}
	retPay := scalar[string](t, db, `SELECT payment_no FROM fin_partner_payment WHERE source_no=$1`, no)
	if _, err := ps.VoidPayment(ctx, VoidPaymentReq{PaymentNo: retPay, Reason: "x"}); !isBiz(err) {
		t.Fatal("退货冲抵不能单独作废")
	}

	// ---- 采购退货：新批次托盘可用 40 件 ----
	bal2 := scalar[int64](t, db, `SELECT id FROM inv_balance WHERE batch_id=$1 AND inv_status='AVAILABLE' AND lpn_code NOT LIKE 'XT%'`, b2)
	pr := func(qty int) (map[string]any, error) {
		return ps.SaveReturn(ctx, 2, "TRADER", ReturnReq{Direction: "PURCHASE", Reason: "质量问题", Lines: []ReturnLineReq{{BalanceID: bal2, Qty: qty}}})
	}
	if _, err := pr(41); !isBiz(err) {
		t.Fatal("超过托盘可用件数应拒绝")
	}
	p1, _ := pr(20)
	if _, err := ps.ReturnAction(ctx, 1, "BOSS", ReturnActionReq{ReturnNo: p1["return_no"].(string), Action: "approve"}); err != nil {
		t.Fatal(err)
	}
	if v := scalar[int](t, db, `SELECT locked_qty FROM inv_balance WHERE id=$1`, bal2); v != 20 {
		t.Fatalf("审批后应锁定 20 件: %d", v)
	}
	if _, err := ps.ReturnAction(ctx, 2, "TRADER", ReturnActionReq{ReturnNo: p1["return_no"].(string), Action: "cancel"}); err != nil {
		t.Fatal(err)
	}
	if v := scalar[int](t, db, `SELECT locked_qty FROM inv_balance WHERE id=$1`, bal2); v != 0 {
		t.Fatalf("作废应释放锁定: %d", v)
	}
	p2, _ := pr(20)
	pno := p2["return_no"].(string)
	if _, err := ps.ReturnAction(ctx, 1, "BOSS", ReturnActionReq{ReturnNo: pno, Action: "approve"}); err != nil {
		t.Fatal(err)
	}
	pl := lines(pno)
	if _, err := ps.ShipPurchaseReturn(ctx, 2, "DOCK_CLERK", ReturnWeighReq{ReturnNo: pno, Lines: []ReturnWeighLine{{LineID: pl[0], NetKg: d("498")}}}); err != nil {
		t.Fatal(err)
	}
	// 冲减应付 498 × 28 = 13944，冲最早到期的应付单
	if v := scalar[string](t, db, `SELECT string_agg(paid_amount::text, ',' ORDER BY id) FROM fin_partner_bill WHERE direction='AP'`); v != "13944.00,0.00" {
		t.Fatalf("退货冲减应付: %s", v)
	}
	if v := scalar[string](t, db, `SELECT qty||'|'||locked_qty||'|'||weight_kg FROM inv_balance WHERE id=$1`, bal2); v != "20|0|502.000" {
		t.Fatalf("采购退货出库后托盘: %s", v)
	}

	// ---- 批次净利：新批次 净发货 = 250 − 100（退回）= 150kg；退供应商 498kg；报损 100kg ----
	rows, err := (&ProfitService{DB: db}).Batches(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range rows {
		if x.BatchNo == batches[1] {
			if x.ShippedKg.StringFixed(3) != "150.000" || x.SupReturnKg.StringFixed(3) != "498.000" || x.DamageKg.StringFixed(3) != "100.000" ||
				x.PurchaseCost.StringFixed(2) != "21056.00" || x.ShrinkKg.StringFixed(3) != "0.000" {
				t.Fatalf("新批次净利口径: %+v", x)
			}
		}
	}
}
