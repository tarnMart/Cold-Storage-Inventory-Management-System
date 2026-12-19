package main

import (
	"fmt"
	"log"
	"math"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"github.com/tarnMart/cold-chain-wms/backend/internal/service"
)

// 往来账仿真：财务按客户付款习惯登记收款、按到期日付供应商货款；偶有银行退票作废重收。
//
//	K001 张记      账期 15 天，额度 120 万：每周一、四结清 2 天内到期的单
//	K002 鲜到家    账期 7 天，额度 80 万：到期即付，按整万上浮（形成预收，后续单据自动冲抵）
//	K003 城东批发  账期 30 天，额度 150 万：长期拖欠，每周五只付逾期超 25 天部分的 6 成 → 逾期与信用拦截
//	K004 华润      账期 45 天，不控额度：每月 15 日与月末按到期月结
var customerTerms = []struct {
	days  int
	limit float64
}{{15, 1_200_000}, {7, 800_000}, {30, 1_500_000}, {45, 0}}

func (s *sim) financeUser() int64 {
	var id int64
	must(s.db.QueryRow(s.ctx, `SELECT id FROM sys_user WHERE username='finance1'`).Scan(&id))
	return id
}

// dueSum 某往来单位"到期日 ≤ cutoff"的未结金额合计（自营货主 1）。
func (s *sim) dueSum(dir string, partner int64, cutoff time.Time, minOverdueDays int) float64 {
	var v float64
	must(s.db.QueryRow(s.ctx, `SELECT COALESCE(SUM(amount-paid_amount),0)::float8 FROM fin_partner_bill WHERE direction=$1 AND partner_id=$2
		AND status<>'PAID' AND due_date <= $3::date - $4::int`, dir, partner, cutoff, minOverdueDays).Scan(&v))
	return v
}

func (s *sim) pay(dir string, partner int64, amount float64, method, remark string, day time.Time) string {
	if amount < 0.01 {
		return ""
	}
	r, err := s.pur.svc.RegisterPayment(s.ctx, s.pur.finance, service.PaymentReq{Direction: dir, PartnerID: partner, OwnerID: 1,
		Amount: decimal.NewFromFloat(amount).Round(2), Method: method, PaidOn: day.Format("2006-01-02"), Remark: remark})
	if err != nil {
		log.Fatalf("登记%s: %v", map[string]string{"AR": "收款", "AP": "付款"}[dir], err)
	}
	s.stats[map[string]string{"AR": "收款笔数", "AP": "付款笔数"}[dir]]++
	return r["payment_no"].(string)
}

func (s *sim) settleAccounts(day time.Time) {
	s.at = day.Add(10*time.Hour + 30*time.Minute)
	if s.pur.finance == 0 {
		s.pur.finance = s.financeUser()
	}
	c := s.pur.customers
	wd, dom := day.Weekday(), day.Day()
	last := day.AddDate(0, 0, 1).Day() == 1
	receipts := map[int]float64{}
	if wd == time.Monday || wd == time.Thursday {
		receipts[0] = s.dueSum("AR", c[0], day.AddDate(0, 0, 2), 0)
	}
	if v := s.dueSum("AR", c[1], day, 0); v > 0 {
		receipts[1] = math.Ceil(v/10000) * 10000
	}
	if wd == time.Friday {
		receipts[2] = math.Round(s.dueSum("AR", c[2], day, 25)*0.6/100) * 100
	}
	if dom == 15 || last {
		receipts[3] = s.dueSum("AR", c[3], day, 0)
	}
	methods := []string{"BANK", "WECHAT", "BANK", "BANK"}
	for i := 0; i < len(c); i++ {
		no := s.pay("AR", c[i], receipts[i], methods[i], "货款", day)
		if no != "" && int(s.stats["收款笔数"])%15 == 7 { // 约每 15 笔有 1 笔银行退票
			s.at = s.at.Add(3 * time.Hour)
			if _, err := s.pur.svc.VoidPayment(s.ctx, service.VoidPaymentReq{PaymentNo: no, Reason: "银行退票"}); err != nil {
				log.Fatalf("作废收款: %v", err)
			}
			s.stats["退票作废"]++
		}
	}
	// 新客户先付订金、尚未下单 → 预收余额，首单出库时自动冲抵
	if s.endDay.Sub(day) < 3*24*time.Hour && s.pur.newCustomer == 0 {
		r, err := s.pur.svc.SavePartner(s.ctx, service.PartnerReq{PartnerCode: "K005", PartnerName: "鲜生活便利店（新客户）", PartnerType: "CUSTOMER", PaymentDays: 7})
		must(err)
		s.pur.newCustomer = r["id"].(int64)
		s.pay("AR", s.pur.newCustomer, 20000, "BANK", "首单订金", day)
	}
	// 供应商：到期前 2 天付清
	s.at = day.Add(16 * time.Hour)
	for _, sid := range []string{"FROZEN_MEAT", "POULTRY", "SEAFOOD", "PRODUCE"} {
		s.pay("AP", s.pur.suppliers[sid], s.dueSum("AP", s.pur.suppliers[sid], day.AddDate(0, 0, 2), 0), "BANK", "货款", day)
	}
}

// approveSO 审批销售单；超信用额度时老板六成概率强制放行，否则业务员作废该单。
func (s *sim) approveSO(no string) bool {
	_, err := s.pur.svc.SOAction(s.ctx, 1, "BOSS", service.SOActionReq{SoNo: no, Action: "approve"})
	if err == nil {
		return true
	}
	if !strings.Contains(err.Error(), "信用额度") {
		log.Fatalf("审批销售单: %v", err)
	}
	if s.chance(0.6) {
		if _, err := s.pur.svc.SOAction(s.ctx, 1, "BOSS", service.SOActionReq{SoNo: no, Action: "approve", OverrideCredit: true}); err != nil {
			log.Fatalf("超额放行: %v", err)
		}
		s.stats["超额度放行"]++
		return true
	}
	if _, err := s.pur.svc.SOAction(s.ctx, s.pur.seller, "SALES", service.SOActionReq{SoNo: no, Action: "cancel"}); err != nil {
		log.Fatalf("作废超额销售单: %v", err)
	}
	s.stats["超额度未批"]++
	return false
}

func (s *sim) ledgerReport() {
	var arB, arP, arOD, apB, apP, pre float64
	_ = s.db.QueryRow(s.ctx, `SELECT
		COALESCE(SUM(amount) FILTER (WHERE direction='AR'),0)::float8, COALESCE(SUM(paid_amount) FILTER (WHERE direction='AR'),0)::float8,
		COALESCE(SUM(amount-paid_amount) FILTER (WHERE direction='AR' AND status<>'PAID' AND due_date < $1::date),0)::float8,
		COALESCE(SUM(amount) FILTER (WHERE direction='AP'),0)::float8, COALESCE(SUM(paid_amount) FILTER (WHERE direction='AP'),0)::float8,
		(SELECT COALESCE(SUM(unapplied),0)::float8 FROM fin_partner_payment WHERE direction='AR' AND status='NORMAL')
		FROM fin_partner_bill`, s.endDay).Scan(&arB, &arP, &arOD, &apB, &apP, &pre)
	fmt.Printf("  客户应收        出库挂账 ¥ %.0f，已收核销 ¥ %.0f，未收 ¥ %.0f（逾期 ¥ %.0f），预收余额 ¥ %.0f；收款 %.0f 笔，退票作废 %.0f 笔\n",
		arB, arP, arB-arP, arOD, pre, s.stats["收款笔数"], s.stats["退票作废"])
	fmt.Printf("  供应商应付      收货挂账 ¥ %.0f，已付 ¥ %.0f，未付 ¥ %.0f；付款 %.0f 笔\n", apB, apP, apB-apP, s.stats["付款笔数"])
	fmt.Printf("  信用额度        超额拦截 %.0f 次（老板放行 %.0f，作废 %.0f）\n", s.stats["超额度放行"]+s.stats["超额度未批"], s.stats["超额度放行"], s.stats["超额度未批"])
}
