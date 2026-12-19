package main

import (
	"fmt"
	"log"
	"time"

	"github.com/tarnMart/cold-chain-wms/backend/internal/service"
)

// 退货仿真：
//
//	销售退货：近 1~3 天已出库的自营单约 6% 有客户退货（部分件数），业务员建单 → 老板审批 → 磅房收入待检 → 库管当天质检（七成放行、三成报损）
//	采购退货：约每 8 天有一车近期到货发现质量问题，采购员建单退部分件数 → 老板审批 → 磅房过磅退给供应商
var salesReturnReasons = []string{"包装破损", "温度异常", "质量问题", "错发多发", "客户原因"}
var damageRemarks = []string{"外箱压塌、内袋破损", "表面解冻后复冻", "异味，不宜再售", "冰晶过多，品质下降"}

func (s *sim) userID(username string) int64 {
	var id int64
	must(s.db.QueryRow(s.ctx, `SELECT id FROM sys_user WHERE username=$1`, username).Scan(&id))
	return id
}

func (s *sim) salesReturns(day time.Time) {
	rows, err := s.db.Query(s.ctx, `SELECT o.order_no FROM ob_order o JOIN base_owner w ON w.id=o.owner_id
		WHERE o.status='SHIPPED' AND o.customer_id IS NOT NULL AND w.is_self_operated AND o.created_at >= $1::date - 3 AND o.created_at < $1::date
		AND NOT EXISTS (SELECT 1 FROM ret_order r WHERE r.ref_order_no=o.order_no) ORDER BY o.id`, day)
	must(err)
	var orders []string
	for rows.Next() {
		var n string
		must(rows.Scan(&n))
		orders = append(orders, n)
	}
	rows.Close()
	for _, ob := range orders {
		if !s.chance(0.02) { // 三天窗口内每天 2% ≈ 每单 6%
			continue
		}
		var batch int64
		var shipped int
		var shippedKg float64
		var zone string
		if err := s.db.QueryRow(s.ctx, `SELECT g.batch_id, -SUM(g.change_qty)::int, -SUM(g.change_weight_kg)::float8, MAX(k.req_temp_zone) FROM inv_ledger g JOIN base_sku k ON k.id=g.sku_id
			WHERE g.ref_order_no=$1 AND g.tx_type='OUTBOUND' GROUP BY g.batch_id ORDER BY 2 DESC, 1 LIMIT 1`, ob).Scan(&batch, &shipped, &shippedKg, &zone); err != nil {
			continue
		}
		qty := max(1, min(shipped, 1+s.pick(max(1, shipped/6))))
		s.at = day.Add(9 * time.Hour)
		r, err := s.pur.svc.SaveReturn(s.ctx, s.pur.seller, "SALES", service.ReturnReq{Direction: "SALES", RefOrderNo: ob,
			Reason: salesReturnReasons[s.pick(len(salesReturnReasons))], Remark: "客户反馈", Lines: []service.ReturnLineReq{{BatchID: batch, Qty: qty}}})
		if err != nil {
			log.Fatalf("建销售退货: %v", err)
		}
		no := r["return_no"].(string)
		s.at = s.at.Add(time.Hour)
		if _, err := s.pur.svc.ReturnAction(s.ctx, 1, "BOSS", service.ReturnActionReq{ReturnNo: no, Action: "approve"}); err != nil {
			log.Fatalf("审批销售退货: %v", err)
		}
		locs := s.freeLocations(zone, 1)
		if len(locs) == 0 {
			s.warn("退货无空库位 %s", no)
			_, _ = s.pur.svc.ReturnAction(s.ctx, s.pur.seller, "SALES", service.ReturnActionReq{ReturnNo: no, Action: "cancel"})
			continue
		}
		var lineID int64
		must(s.db.QueryRow(s.ctx, `SELECT l.id FROM ret_order_line l JOIN ret_order o ON o.id=l.return_id WHERE o.return_no=$1`, no).Scan(&lineID))
		// 退回实重：原出库均重 × 件数，叠加少量干耗与过磅波动（不超过 +2% 上限）
		net := shippedKg / float64(shipped) * float64(qty) * (0.995 + 0.01*s.rnd.Float64())
		op, _ := s.operator()
		s.at = s.at.Add(time.Duration(2+s.pick(3)) * time.Hour)
		if _, err := s.pur.svc.ReceiveSalesReturn(s.ctx, op, "DOCK_CLERK", service.ReturnWeighReq{ReturnNo: no, Lines: []service.ReturnWeighLine{
			{LineID: lineID, NetKg: ds(r3(net)), LocationID: locs[0], WeightSource: "SCALE_AUTO"}}}); err != nil {
			log.Fatalf("退货收货: %v", err)
		}
		s.stats["销售退货"]++
		s.at = s.at.Add(time.Duration(1+s.pick(3)) * time.Hour)
		res, remark := "PASS", "复检合格"
		if s.chance(0.3) {
			res, remark = "FAIL", damageRemarks[s.pick(len(damageRemarks))]
			s.stats["退货报损"]++
		}
		if _, err := s.pur.svc.QCSalesReturn(s.ctx, s.userID("keeper1"), "KEEPER", service.ReturnQCReq{ReturnNo: no, LineID: lineID, Result: res, Remark: remark}); err != nil {
			log.Fatalf("退货质检: %v", err)
		}
	}
}

func (s *sim) purchaseReturns(day time.Time) {
	if !s.chance(0.12) {
		return
	}
	var bal int64
	var avail int
	if err := s.db.QueryRow(s.ctx, `SELECT b.id, b.qty-b.locked_qty FROM inv_balance b JOIN inv_batch ib ON ib.id=b.batch_id
		WHERE ib.po_line_id IS NOT NULL AND b.inv_status='AVAILABLE' AND b.qty-b.locked_qty >= 20 AND ib.inbound_date >= $1::date - 4
		ORDER BY md5(b.id::text||$2), b.id LIMIT 1`, day, s.salt()).Scan(&bal, &avail); err != nil {
		return
	}
	qty := max(2, avail*(5+s.pick(11))/100)
	s.at = day.Add(11 * time.Hour)
	r, err := s.pur.svc.SaveReturn(s.ctx, s.pur.buyer, "PURCHASER", service.ReturnReq{Direction: "PURCHASE", Reason: "质量问题",
		Remark: "到货抽检不合格", Lines: []service.ReturnLineReq{{BalanceID: bal, Qty: qty}}})
	if err != nil {
		log.Fatalf("建采购退货: %v", err)
	}
	no := r["return_no"].(string)
	s.at = s.at.Add(time.Hour)
	if _, err := s.pur.svc.ReturnAction(s.ctx, 1, "BOSS", service.ReturnActionReq{ReturnNo: no, Action: "approve"}); err != nil {
		log.Fatalf("审批采购退货: %v", err)
	}
	var lineID int64
	var lockW float64
	must(s.db.QueryRow(s.ctx, `SELECT l.id, l.locked_weight_kg::float8 FROM ret_order_line l JOIN ret_order o ON o.id=l.return_id WHERE o.return_no=$1`, no).Scan(&lineID, &lockW))
	s.at = s.at.Add(time.Duration(3+s.pick(3)) * time.Hour)
	op, _ := s.operator()
	if _, err := s.pur.svc.ShipPurchaseReturn(s.ctx, op, "DOCK_CLERK", service.ReturnWeighReq{ReturnNo: no, Lines: []service.ReturnWeighLine{
		{LineID: lineID, NetKg: ds(r3(lockW * (1 - 0.002*s.rnd.Float64()))), WeightSource: "SCALE_AUTO"}}}); err != nil {
		log.Fatalf("采购退货出库: %v", err)
	}
	s.stats["采购退货"]++
}

func (s *sim) returnsReport() {
	var sAmt, pAmt, dmgKg float64
	_ = s.db.QueryRow(s.ctx, `SELECT COALESCE(SUM(amount) FILTER (WHERE direction='SALES'),0)::float8, COALESCE(SUM(amount) FILTER (WHERE direction='PURCHASE'),0)::float8,
		(SELECT COALESCE(-SUM(change_weight_kg),0)::float8 FROM inv_ledger WHERE tx_type='DAMAGE') FROM ret_order WHERE status IN ('RECEIVED','COMPLETED')`).Scan(&sAmt, &pAmt, &dmgKg)
	fmt.Printf("  退货            销售退货 %.0f 张（冲减应收 ¥ %.0f，质检报损 %.0f 张 / %.1f kg），采购退货 %.0f 张（冲减应付 ¥ %.0f）\n",
		s.stats["销售退货"], sAmt, s.stats["退货报损"], dmgKg, s.stats["采购退货"], pAmt)
}
