package main

import (
	"fmt"
	"log"
	"time"

	"github.com/shopspring/decimal"

	"github.com/tarnMart/cold-chain-wms/backend/internal/rbac"
	"github.com/tarnMart/cold-chain-wms/backend/internal/service"
)

// 进销存仿真：自营进货全部走采购单。采购员（自定义角色）按需下单，老板审批；到货关联采购单行入库；
// 超过 20 天未送齐的采购单按"供应商缺货少送"关闭。
type purRig struct {
	svc         *service.PurchaseService
	buyer       int64
	seller      int64
	finance     int64
	newCustomer int64
	suppliers   map[string]int64 // 品类 → 供应商
	customers   []int64
}

func (s *sim) setupPurchase(store *rbac.Store) {
	rs := &service.RoleService{DB: s.db, RBAC: store}
	if _, err := rs.Save(s.ctx, "BOSS", service.RoleReq{Code: "PURCHASER", Name: "采购员", Description: "自营商品采购下单、跟进到货",
		Perms: []string{"purchase.view", "purchase.edit", "inventory.view", "dashboard.view"}, IsNew: true}); err != nil {
		log.Fatal(err)
	}
	u, err := s.ms.SaveUser(s.ctx, 1, service.UserReq{Username: "buyer1", DisplayName: "采购-小林", Role: "PURCHASER", Password: "admin123"})
	must(err)
	p := &purRig{svc: &service.PurchaseService{DB: s.db, RBAC: store}, buyer: u["id"].(int64), suppliers: map[string]int64{}}
	s.pur = p
	for _, x := range []struct{ code, name, cat, phone string }{
		{"S001", "内蒙古草原牧业有限公司", "FROZEN_MEAT", "0471-6612xxxx"}, {"S002", "山东鲁禽食品有限公司", "POULTRY", "0535-2201xxxx"},
		{"S003", "大连远洋水产有限公司", "SEAFOOD", "0411-8833xxxx"}, {"S004", "烟台栖霞果业合作社", "PRODUCE", "0535-5210xxxx"},
	} {
		r, err := p.svc.SavePartner(s.ctx, service.PartnerReq{PartnerCode: x.code, PartnerName: x.name, PartnerType: "SUPPLIER", ContactPhone: x.phone, PaymentDays: 30})
		must(err)
		p.suppliers[x.cat] = r["id"].(int64)
	}
	for i, x := range []struct{ code, name string }{{"K001", "张记餐饮连锁"}, {"K002", "鲜到家社区团购"}, {"K003", "城东农贸批发市场"}, {"K004", "华润万家（区域仓）"}} {
		r, err := p.svc.SavePartner(s.ctx, service.PartnerReq{PartnerCode: x.code, PartnerName: x.name, PartnerType: "CUSTOMER",
			PaymentDays: customerTerms[i].days, CreditLimit: decimal.NewFromFloat(customerTerms[i].limit)})
		must(err)
		p.customers = append(p.customers, r["id"].(int64))
	}
}

// poLineFor 优先送完已有采购单：剩余不足一车时这车按剩余件数装（fitLines 裁剪）；没有在途单就让采购员按 2~3 车的量下新单并由老板审批。
func (s *sim) poLineFor(sk skuInfo, lines []service.InboundLine, day time.Time) (int64, []service.InboundLine) {
	qty := 0
	for _, ln := range lines {
		qty += ln.Qty
	}
	var id int64
	var remaining int
	err := s.db.QueryRow(s.ctx, `SELECT l.id, l.order_qty - l.received_qty FROM pur_order_line l JOIN pur_order o ON o.id=l.po_id
		WHERE l.sku_id=$1 AND o.status IN ('APPROVED','PARTIAL') AND l.received_qty < l.order_qty ORDER BY o.id LIMIT 1`, sk.id).Scan(&id, &remaining)
	if err == nil {
		if remaining < qty {
			lines = fitLines(lines, remaining)
			s.stats["尾车按剩余装"]++
		}
		return id, lines
	}
	var cat string
	must(s.db.QueryRow(s.ctx, `SELECT category_code FROM base_sku WHERE id=$1`, sk.id).Scan(&cat))
	sup, ok := s.pur.suppliers[cat]
	if !ok {
		sup = s.pur.suppliers["FROZEN_MEAT"]
	}
	at := s.at
	s.at = day.Add(-time.Duration(2+s.pick(3)) * 24 * time.Hour).Add(10 * time.Hour) // 提前几天下单
	order := qty * (2 + s.pick(2))
	po, err := s.pur.svc.SavePO(s.ctx, s.pur.buyer, service.POReq{OwnerID: sk.owner, SupplierID: sup, ExpectedDate: day.Format("2006-01-02"),
		Remark: "仿真补货", Lines: []service.POLineReq{{SkuID: sk.id, OrderQty: order, UnitPrice: d(sk.cost * (0.97 + 0.06*s.rnd.Float64())).Round(2)}}})
	if err != nil {
		log.Fatalf("下采购单: %v", err)
	}
	s.at = s.at.Add(3 * time.Hour)
	if _, err := s.pur.svc.Action(s.ctx, 1, "BOSS", service.POActionReq{PoNo: po["po_no"].(string), Action: "approve"}); err != nil {
		log.Fatalf("审批采购单: %v", err)
	}
	s.at = at
	s.stats["采购单"]++
	must(s.db.QueryRow(s.ctx, `SELECT l.id FROM pur_order_line l JOIN pur_order o ON o.id=l.po_id WHERE o.po_no=$1`, po["po_no"]).Scan(&id))
	return id, lines
}

// fitLines 把一车裁到 n 件：保留前面的托，最后一托按件数比例折算毛重（托盘皮 25kg 不变）。
func fitLines(lines []service.InboundLine, n int) []service.InboundLine {
	out := []service.InboundLine{}
	for _, ln := range lines {
		if n <= 0 {
			break
		}
		if ln.Qty > n {
			tare := d(25)
			ln.GrossKg = tare.Add(ln.GrossKg.Sub(tare).Mul(d(float64(n))).Div(d(float64(ln.Qty)))).Round(1)
			if ln.RawScaleKg != nil {
				raw := ln.GrossKg
				ln.RawScaleKg = &raw
			}
			ln.Qty = n
		}
		n -= ln.Qty
		out = append(out, ln)
	}
	return out
}

// closeStalePOs 每日收尾：下单超过 20 天仍未送齐的采购单关闭（供应商缺货少送）。
func (s *sim) closeStalePOs(day time.Time) {
	rows, err := s.db.Query(s.ctx, `SELECT po_no FROM pur_order WHERE status IN ('APPROVED','PARTIAL') AND order_date < $1::date - 20`, day)
	must(err)
	var nos []string
	for rows.Next() {
		var n string
		must(rows.Scan(&n))
		nos = append(nos, n)
	}
	rows.Close()
	s.at = day.Add(17 * time.Hour)
	for _, n := range nos {
		if _, err := s.pur.svc.Action(s.ctx, 1, "BOSS", service.POActionReq{PoNo: n, Action: "close", Reason: "供应商缺货，剩余不再送"}); err != nil {
			s.warn("关闭采购单 %s: %v", n, err)
			continue
		}
		s.stats["采购单关闭"]++
	}
}

func (s *sim) purchaseReport() {
	var amount, recvAmt float64
	var open int
	_ = s.db.QueryRow(s.ctx, `SELECT COALESCE(SUM(l.est_weight_kg*l.unit_price),0)::float8, COALESCE(SUM(l.received_weight_kg*l.unit_price),0)::float8,
		(SELECT COUNT(*) FROM pur_order WHERE status IN ('APPROVED','PARTIAL'))
		FROM pur_order_line l JOIN pur_order o ON o.id=l.po_id WHERE o.status<>'CANCELLED'`).Scan(&amount, &recvAmt, &open)
	fmt.Printf("  采购            %.0f 张采购单（少送关闭 %.0f 张，在途 %d 张），下单 ¥ %.0f，到货 ¥ %.0f\n", s.stats["采购单"], s.stats["采购单关闭"], open, amount, recvAmt)
}
