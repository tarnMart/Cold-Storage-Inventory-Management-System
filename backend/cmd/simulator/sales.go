package main

import (
	"fmt"
	"log"
	"time"

	"github.com/shopspring/decimal"

	"github.com/tarnMart/cold-chain-wms/backend/internal/rbac"
	"github.com/tarnMart/cold-chain-wms/backend/internal/service"
)

// 销售仿真：自营出库全部先下销售单。业务员（自定义角色）按客户要货下单，老板审批；
// 一张单约 1/3 概率分两车发；超过 10 天还没发完的剩余按"客户不再要"关闭。
func (s *sim) setupSales(store *rbac.Store) {
	rs := &service.RoleService{DB: s.db, RBAC: store}
	if _, err := rs.Save(s.ctx, "BOSS", service.RoleReq{Code: "SALES", Name: "业务员", Description: "自营客户销售下单、跟进发货",
		Perms: []string{"sales.view", "sales.edit", "inventory.view", "dashboard.view"}, IsNew: true}); err != nil {
		log.Fatal(err)
	}
	u, err := s.ms.SaveUser(s.ctx, 1, service.UserReq{Username: "sales1", DisplayName: "业务-小周", Role: "SALES", Password: "admin123"})
	must(err)
	s.pur.seller = u["id"].(int64)
}

// soFor 优先发已有销售单的未发部分（这车按未发件数装）；没有就让业务员按客户要货下新单并由老板审批。
func (s *sim) soFor(sk skuInfo, qty int, price decimal.Decimal, day time.Time) (string, int) {
	var no string
	var open int
	err := s.db.QueryRow(s.ctx, `SELECT o.so_no, l.order_qty - l.allocated_qty - l.shipped_qty FROM so_order_line l JOIN so_order o ON o.id=l.so_id
		WHERE l.sku_id=$1 AND o.status IN ('APPROVED','PARTIAL') AND l.order_qty - l.allocated_qty - l.shipped_qty > 0 ORDER BY o.id LIMIT 1`, sk.id).Scan(&no, &open)
	if err == nil {
		return no, min(qty, open)
	}
	order := qty
	if s.chance(0.35) {
		order = qty * 2 // 分两车发
	}
	at := s.at
	s.at = day.Add(-time.Duration(1+s.pick(2)) * 24 * time.Hour).Add(15 * time.Hour) // 客户提前 1~2 天要货
	cus := s.pur.customers[s.pick(len(s.pur.customers))]
	so, err := s.pur.svc.SaveSO(s.ctx, s.pur.seller, service.SOReq{OwnerID: sk.owner, CustomerID: cus, DeliveryDate: day.Format("2006-01-02"),
		Remark: "仿真要货", Lines: []service.SOLineReq{{SkuID: sk.id, OrderQty: order, UnitPrice: price}}})
	if err != nil {
		log.Fatalf("下销售单: %v", err)
	}
	s.at = s.at.Add(time.Hour)
	if _, err := s.pur.svc.SOAction(s.ctx, 1, "BOSS", service.SOActionReq{SoNo: so["so_no"].(string), Action: "approve"}); err != nil {
		log.Fatalf("审批销售单: %v", err)
	}
	s.at = at
	s.stats["销售单"]++
	return so["so_no"].(string), qty
}

// closeStaleSOs 下单超过 10 天仍未发完的销售单关闭（客户不再要剩余）。
func (s *sim) closeStaleSOs(day time.Time) {
	rows, err := s.db.Query(s.ctx, `SELECT o.so_no FROM so_order o WHERE o.status IN ('APPROVED','PARTIAL') AND o.order_date < $1::date - 10
		AND NOT EXISTS (SELECT 1 FROM so_order_line WHERE so_id=o.id AND allocated_qty > 0)`, day)
	must(err)
	var nos []string
	for rows.Next() {
		var n string
		must(rows.Scan(&n))
		nos = append(nos, n)
	}
	rows.Close()
	s.at = day.Add(17*time.Hour + 30*time.Minute)
	for _, n := range nos {
		if _, err := s.pur.svc.SOAction(s.ctx, 1, "BOSS", service.SOActionReq{SoNo: n, Action: "close", Reason: "客户不再要剩余货物"}); err != nil {
			s.warn("关闭销售单 %s: %v", n, err)
			continue
		}
		s.stats["销售单关闭"]++
	}
}

func (s *sim) salesReport() {
	var amount float64
	var open int
	_ = s.db.QueryRow(s.ctx, `SELECT COALESCE(SUM(l.shipped_amount),0)::float8, (SELECT COUNT(*) FROM so_order WHERE status IN ('APPROVED','PARTIAL'))
		FROM so_order_line l`).Scan(&amount, &open)
	fmt.Printf("  销售            %.0f 张销售单（客户不要剩余关闭 %.0f 张，未完结 %d 张），已发货金额 ¥ %.0f\n", s.stats["销售单"], s.stats["销售单关闭"], open, amount)
}
