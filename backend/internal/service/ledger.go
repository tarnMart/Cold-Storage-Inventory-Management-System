package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"
)

// 自营往来账：销售出库 → 客户应收（AR），采购收货 → 供应商应付（AP）。
// 收付款默认按到期日先后核销（也可指定单据），多出部分记预收 / 预付，后续新单据自动冲抵。
// 同一 方向 + 往来单位 + 货主 的所有变动用事务级 advisory 锁串行，保证"有未结单据时不存在未冲抵余额"。

var dirLabel = map[string][2]string{"AR": {"应收", "收款"}, "AP": {"应付", "付款"}}

func lockPartnerLedger(ctx context.Context, tx pgx.Tx, dir string, partnerID, ownerID int64) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('partner-ledger'), hashtext($1))`, fmt.Sprintf("%s:%d:%d", dir, partnerID, ownerID))
	return err
}

// createPartnerBill 生成往来单据（到期日 = 单据日 + 往来单位账期）并用已有预收 / 预付冲抵。
func createPartnerBill(ctx context.Context, tx pgx.Tx, dir string, partnerID, ownerID int64, sourceType, sourceNo, orderNo string, billDate time.Time, amount decimal.Decimal) error {
	amount = amount.Round(2)
	if !amount.IsPositive() {
		return nil
	}
	if err := lockPartnerLedger(ctx, tx, dir, partnerID, ownerID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO fin_partner_bill (bill_no, direction, partner_id, owner_id, source_type, source_no, order_no, bill_date, due_date, amount)
		SELECT $1, $2, $3, $4, $5, $6, NULLIF($7,''), $8::date, $8::date + payment_days, $9 FROM base_partner WHERE id=$3`,
		newNoAt(dir, billDate), dir, partnerID, ownerID, sourceType, sourceNo, orderNo, billDate, amount); err != nil {
		return err
	}
	return applyUnapplied(ctx, tx, dir, partnerID, ownerID)
}

// applyUnapplied 先进先出：最早的未冲抵收付款 → 最早到期的未结单据。调用方须已持有往来锁。
func applyUnapplied(ctx context.Context, tx pgx.Tx, dir string, partnerID, ownerID int64) error {
	type pay struct {
		id   int64
		left decimal.Decimal
	}
	rows, err := tx.Query(ctx, `SELECT id, unapplied FROM fin_partner_payment WHERE direction=$1 AND partner_id=$2 AND owner_id=$3
		AND status='NORMAL' AND unapplied > 0 ORDER BY paid_on, id`, dir, partnerID, ownerID)
	if err != nil {
		return err
	}
	var pays []pay
	for rows.Next() {
		var p pay
		if err := rows.Scan(&p.id, &p.left); err != nil {
			rows.Close()
			return err
		}
		pays = append(pays, p)
	}
	rows.Close()
	if len(pays) == 0 {
		return nil
	}
	bills, err := openBills(ctx, tx, dir, partnerID, ownerID)
	if err != nil {
		return err
	}
	bi := 0
	for _, p := range pays {
		for p.left.IsPositive() && bi < len(bills) {
			b := &bills[bi]
			amt := decimal.Min(p.left, b.left)
			if err := allocate(ctx, tx, p.id, b.id, amt); err != nil {
				return err
			}
			p.left, b.left = p.left.Sub(amt), b.left.Sub(amt)
			if !b.left.IsPositive() {
				bi++
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE fin_partner_payment SET unapplied=$2 WHERE id=$1`, p.id, p.left); err != nil {
			return err
		}
	}
	return nil
}

type openBill struct {
	id   int64
	no   string
	left decimal.Decimal
}

func openBills(ctx context.Context, tx pgx.Tx, dir string, partnerID, ownerID int64) ([]openBill, error) {
	rows, err := tx.Query(ctx, `SELECT id, bill_no, amount - paid_amount FROM fin_partner_bill WHERE direction=$1 AND partner_id=$2 AND owner_id=$3
		AND status <> 'PAID' ORDER BY due_date, id FOR UPDATE`, dir, partnerID, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []openBill
	for rows.Next() {
		var b openBill
		if err := rows.Scan(&b.id, &b.no, &b.left); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func allocate(ctx context.Context, tx pgx.Tx, paymentID, billID int64, amt decimal.Decimal) error {
	if _, err := tx.Exec(ctx, `INSERT INTO fin_partner_alloc (payment_id, bill_id, amount) VALUES ($1,$2,$3)`, paymentID, billID, amt); err != nil {
		return err
	}
	return adjustBillPaid(ctx, tx, billID, amt)
}

func adjustBillPaid(ctx context.Context, tx pgx.Tx, billID int64, delta decimal.Decimal) error {
	_, err := tx.Exec(ctx, `UPDATE fin_partner_bill SET paid_amount = paid_amount + $2,
		status = CASE WHEN paid_amount + $2 >= amount THEN 'PAID' WHEN paid_amount + $2 > 0 THEN 'PARTIAL' ELSE 'OPEN' END WHERE id=$1`, billID, delta)
	return err
}

// ---------------- 收付款 ----------------

type PaymentAlloc struct {
	BillNo string          `json:"bill_no"`
	Amount decimal.Decimal `json:"amount"`
}

type PaymentReq struct {
	Direction   string          `json:"direction"` // AR 收款 / AP 付款
	PartnerID   int64           `json:"partner_id"`
	OwnerID     int64           `json:"owner_id"`
	Amount      decimal.Decimal `json:"amount"`
	Method      string          `json:"method"`
	PaidOn      string          `json:"paid_on"`
	Remark      string          `json:"remark"`
	Allocations []PaymentAlloc  `json:"allocations"` // 空 = 按到期日先后自动核销
}

var payMethods = map[string]bool{"BANK": true, "WECHAT": true, "ALIPAY": true, "CASH": true, "OFFSET": true}

func (s *PurchaseService) RegisterPayment(ctx context.Context, actorID int64, r PaymentReq) (map[string]any, error) {
	lbl, ok := dirLabel[r.Direction]
	if !ok {
		return nil, biz("方向须为 AR（收款）或 AP（付款）")
	}
	r.Amount = r.Amount.Round(2)
	if !r.Amount.IsPositive() {
		return nil, biz("%s金额必须大于 0", lbl[1])
	}
	if !payMethods[r.Method] {
		return nil, biz("请选择%s方式", lbl[1])
	}
	today := nowFrom(ctx)
	paidOn, err := time.ParseInLocation("2006-01-02", r.PaidOn, today.Location())
	if err != nil {
		return nil, biz("%s日期格式错误", lbl[1])
	}
	if paidOn.After(today) {
		return nil, biz("%s日期不能晚于今天", lbl[1])
	}
	total := decimal.Zero
	for _, a := range r.Allocations {
		if !a.Amount.Round(2).IsPositive() {
			return nil, biz("单据 %s 核销金额必须大于 0", a.BillNo)
		}
		total = total.Add(a.Amount.Round(2))
	}
	if total.GreaterThan(r.Amount) {
		return nil, biz("指定核销合计 %s 超过%s金额 %s", total.StringFixed(2), lbl[1], r.Amount.StringFixed(2))
	}
	var no string
	var applied decimal.Decimal
	err = inTx(ctx, s.DB, func(tx pgx.Tx) error {
		var ptype string
		if err := tx.QueryRow(ctx, `SELECT partner_type FROM base_partner WHERE id=$1`, r.PartnerID).Scan(&ptype); err != nil {
			return biz("往来单位不存在")
		}
		if (r.Direction == "AR" && ptype == "SUPPLIER") || (r.Direction == "AP" && ptype == "CUSTOMER") {
			return biz("往来单位类型与%s方向不符", lbl[1])
		}
		var selfOp bool
		if err := tx.QueryRow(ctx, `SELECT is_self_operated FROM base_owner WHERE id=$1`, r.OwnerID).Scan(&selfOp); err != nil || !selfOp {
			return biz("只能登记自营货主的往来%s", lbl[1])
		}
		if err := lockPartnerLedger(ctx, tx, r.Direction, r.PartnerID, r.OwnerID); err != nil {
			return err
		}
		prefix := map[string]string{"AR": "SK", "AP": "FK"}[r.Direction]
		no = newNoAt(prefix, today)
		var pid int64
		if err := tx.QueryRow(ctx, `INSERT INTO fin_partner_payment (payment_no, direction, partner_id, owner_id, amount, unapplied, method, paid_on, remark, operator_id)
			VALUES ($1,$2,$3,$4,$5,$5,$6,$7,NULLIF($8,''),$9) RETURNING id`, no, r.Direction, r.PartnerID, r.OwnerID, r.Amount, r.Method, paidOn, r.Remark, actorID).Scan(&pid); err != nil {
			return err
		}
		left := r.Amount
		if len(r.Allocations) > 0 {
			bills, err := openBills(ctx, tx, r.Direction, r.PartnerID, r.OwnerID)
			if err != nil {
				return err
			}
			idx := map[string]*openBill{}
			for i := range bills {
				idx[bills[i].no] = &bills[i]
			}
			for _, a := range r.Allocations {
				b := idx[a.BillNo]
				if b == nil {
					return biz("单据 %s 不是该往来单位的未结%s单", a.BillNo, lbl[0])
				}
				amt := a.Amount.Round(2)
				if amt.GreaterThan(b.left) {
					return biz("单据 %s 未结 %s，核销 %s 超出", a.BillNo, b.left.StringFixed(2), amt.StringFixed(2))
				}
				if err := allocate(ctx, tx, pid, b.id, amt); err != nil {
					return err
				}
				b.left, left = b.left.Sub(amt), left.Sub(amt)
			}
			if _, err := tx.Exec(ctx, `UPDATE fin_partner_payment SET unapplied=$2 WHERE id=$1`, pid, left); err != nil {
				return err
			}
		}
		// 剩余部分（含未指定）按到期日先后核销，仍有余额即为预收 / 预付
		if err := applyUnapplied(ctx, tx, r.Direction, r.PartnerID, r.OwnerID); err != nil {
			return err
		}
		var un decimal.Decimal
		if err := tx.QueryRow(ctx, `SELECT unapplied FROM fin_partner_payment WHERE id=$1`, pid).Scan(&un); err != nil {
			return err
		}
		applied = r.Amount.Sub(un)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"payment_no": no, "applied": applied.StringFixed(2), "unapplied": r.Amount.Sub(applied).StringFixed(2)}, nil
}

type VoidPaymentReq struct {
	PaymentNo string `json:"payment_no"`
	Reason    string `json:"reason"`
}

// VoidPayment 作废收付款：撤销其全部核销，被冲单据恢复未结，再用其他未冲抵余额重新冲抵。
func (s *PurchaseService) VoidPayment(ctx context.Context, r VoidPaymentReq) (map[string]any, error) {
	if strings.TrimSpace(r.Reason) == "" {
		return nil, biz("作废须填写原因")
	}
	err := inTx(ctx, s.DB, func(tx pgx.Tx) error {
		var id, partnerID, ownerID int64
		var dir, status string
		if err := tx.QueryRow(ctx, `SELECT id, direction, partner_id, owner_id, status FROM fin_partner_payment WHERE payment_no=$1`, r.PaymentNo).
			Scan(&id, &dir, &partnerID, &ownerID, &status); err != nil {
			return biz("收付款记录不存在")
		}
		if err := lockPartnerLedger(ctx, tx, dir, partnerID, ownerID); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT status FROM fin_partner_payment WHERE id=$1 FOR UPDATE`, id).Scan(&status); err != nil {
			return err
		}
		if status == "VOID" {
			return biz("该记录已作废")
		}
		var method string
		if err := tx.QueryRow(ctx, `SELECT method FROM fin_partner_payment WHERE id=$1`, id).Scan(&method); err != nil {
			return err
		}
		if method == "RETURN" {
			return biz("退货冲抵随退货单生成，不能单独作废")
		}
		rows, err := tx.Query(ctx, `SELECT bill_id, SUM(amount) FROM fin_partner_alloc WHERE payment_id=$1 GROUP BY bill_id ORDER BY bill_id`, id)
		if err != nil {
			return err
		}
		type ba struct {
			id  int64
			amt decimal.Decimal
		}
		var bas []ba
		for rows.Next() {
			var x ba
			if err := rows.Scan(&x.id, &x.amt); err != nil {
				rows.Close()
				return err
			}
			bas = append(bas, x)
		}
		rows.Close()
		for _, x := range bas {
			if err := adjustBillPaid(ctx, tx, x.id, x.amt.Neg()); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE fin_partner_payment SET status='VOID', unapplied=0, void_reason=$2 WHERE id=$1`, id, r.Reason); err != nil {
			return err
		}
		return applyUnapplied(ctx, tx, dir, partnerID, ownerID)
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"payment_no": r.PaymentNo, "status": "VOID"}, nil
}

// ---------------- 信用额度 ----------------

type CreditInfo struct {
	CreditLimit decimal.Decimal `json:"credit_limit"`
	AROpen      decimal.Decimal `json:"ar_open"`     // 未收应收
	Overdue     decimal.Decimal `json:"overdue"`     // 其中已逾期
	Prepaid     decimal.Decimal `json:"prepaid"`     // 预收余额
	OpenOrders  decimal.Decimal `json:"open_orders"` // 已审批未发货订单预估
	Used        decimal.Decimal `json:"used"`        // 占用 = 未收 − 预收 + 在途订单
	Available   decimal.Decimal `json:"available"`   // 额度为 0 时不控制
}

type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func customerCredit(ctx context.Context, q rowQuerier, customerID int64, today time.Time) (CreditInfo, error) {
	var c CreditInfo
	err := q.QueryRow(ctx, `SELECT p.credit_limit,
		COALESCE((SELECT SUM(amount-paid_amount) FROM fin_partner_bill WHERE direction='AR' AND partner_id=p.id AND status<>'PAID'),0),
		COALESCE((SELECT SUM(amount-paid_amount) FROM fin_partner_bill WHERE direction='AR' AND partner_id=p.id AND status<>'PAID' AND due_date < $2::date),0),
		COALESCE((SELECT SUM(unapplied) FROM fin_partner_payment WHERE direction='AR' AND partner_id=p.id AND status='NORMAL'),0),
		COALESCE((SELECT ROUND(SUM((l.order_qty-l.shipped_qty) * s.std_unit_weight_kg * l.unit_price),2) FROM so_order o JOIN so_order_line l ON l.so_id=o.id
			JOIN base_sku s ON s.id=l.sku_id WHERE o.customer_id=p.id AND o.status IN ('APPROVED','PARTIAL')),0)
		FROM base_partner p WHERE p.id=$1`, customerID, today).Scan(&c.CreditLimit, &c.AROpen, &c.Overdue, &c.Prepaid, &c.OpenOrders)
	c.Used = c.AROpen.Sub(c.Prepaid).Add(c.OpenOrders)
	c.Available = c.CreditLimit.Sub(c.Used)
	return c, err
}

// ---------------- 查询 ----------------

func (q *QueryService) CustomerCredit(c *gin.Context) (any, error) {
	return customerCredit(c.Request.Context(), q.DB, intParam(c, "customer_id"), nowFrom(c.Request.Context()))
}

// PartnerLedger 往来单位余额与账龄（按逾期天数分段）。
func (q *QueryService) PartnerLedger(c *gin.Context) (any, error) {
	return q.rows(c, `WITH b AS (
			SELECT partner_id, amount - paid_amount AS open, CURRENT_DATE - due_date AS od FROM fin_partner_bill WHERE direction=$1 AND status<>'PAID'),
		t AS (SELECT partner_id, SUM(amount) billed, SUM(paid_amount) settled, MAX(bill_date) last_bill FROM fin_partner_bill WHERE direction=$1 GROUP BY partner_id),
		pp AS (SELECT partner_id, SUM(unapplied) unapplied, MAX(paid_on) last_paid FROM fin_partner_payment WHERE direction=$1 AND status='NORMAL' GROUP BY partner_id)
		SELECT p.id AS partner_id, p.partner_code, p.partner_name, p.payment_days, p.credit_limit::text, p.contact_name, p.contact_phone,
			COALESCE(SUM(b.open),0)::text AS open_amount,
			COALESCE(SUM(b.open) FILTER (WHERE b.od <= 0),0)::text AS not_due,
			COALESCE(SUM(b.open) FILTER (WHERE b.od BETWEEN 1 AND 30),0)::text AS od_1_30,
			COALESCE(SUM(b.open) FILTER (WHERE b.od BETWEEN 31 AND 60),0)::text AS od_31_60,
			COALESCE(SUM(b.open) FILTER (WHERE b.od BETWEEN 61 AND 90),0)::text AS od_61_90,
			COALESCE(SUM(b.open) FILTER (WHERE b.od > 90),0)::text AS od_90,
			COALESCE(SUM(b.open) FILTER (WHERE b.od > 0),0)::text AS overdue,
			COALESCE(MAX(b.od),0) AS max_overdue_days, COUNT(b.partner_id) AS open_bills,
			COALESCE(MAX(pp.unapplied),0)::text AS unapplied, MAX(pp.last_paid)::text AS last_paid,
			COALESCE(MAX(t.billed),0)::text AS billed, COALESCE(MAX(t.settled),0)::text AS settled, MAX(t.last_bill)::text AS last_bill
		FROM base_partner p LEFT JOIN b ON b.partner_id=p.id LEFT JOIN t ON t.partner_id=p.id LEFT JOIN pp ON pp.partner_id=p.id
		WHERE p.partner_type IN ($2, 'BOTH') AND (t.partner_id IS NOT NULL OR pp.partner_id IS NOT NULL OR p.status=1)
		GROUP BY p.id ORDER BY COALESCE(SUM(b.open),0) DESC, p.partner_code`, dirParam(c), map[string]string{"AR": "CUSTOMER", "AP": "SUPPLIER"}[dirParam(c)])
}

func dirParam(c *gin.Context) string {
	if c.Query("direction") == "AP" {
		return "AP"
	}
	return "AR"
}

func (q *QueryService) PartnerBills(c *gin.Context) (any, error) {
	return q.rows(c, `SELECT b.bill_no, b.direction, b.partner_id, p.partner_name, b.owner_id, b.source_type, b.source_no, b.order_no, b.bill_date::text, b.due_date::text,
		b.amount::text, b.paid_amount::text, (b.amount-b.paid_amount)::text AS open_amount, b.status,
		GREATEST(CURRENT_DATE - b.due_date, 0) AS overdue_days
		FROM fin_partner_bill b JOIN base_partner p ON p.id=b.partner_id
		WHERE b.direction=$1 AND ($2::bigint = 0 OR b.partner_id=$2) AND ($3 = '' OR ($3 = 'OPEN' AND b.status<>'PAID') OR ($3 = 'OVERDUE' AND b.status<>'PAID' AND b.due_date < CURRENT_DATE))
		ORDER BY b.due_date, b.id LIMIT 1000`, dirParam(c), intParam(c, "partner_id"), c.Query("status"))
}

func (q *QueryService) PartnerPayments(c *gin.Context) (any, error) {
	return q.rows(c, `SELECT y.payment_no, y.direction, y.partner_id, p.partner_name, y.amount::text, y.unapplied::text, y.method, y.paid_on::text, y.remark, y.status, y.void_reason,
		u.display_name AS operator, y.created_at,
		(SELECT string_agg(b.bill_no || ':' || a.amount::text, ',' ORDER BY a.id) FROM fin_partner_alloc a JOIN fin_partner_bill b ON b.id=a.bill_id WHERE a.payment_id=y.id) AS allocations
		FROM fin_partner_payment y JOIN base_partner p ON p.id=y.partner_id LEFT JOIN sys_user u ON u.id=y.operator_id
		WHERE y.direction=$1 AND ($2::bigint = 0 OR y.partner_id=$2) ORDER BY y.paid_on DESC, y.id DESC LIMIT 500`, dirParam(c), intParam(c, "partner_id"))
}

type StatementRow struct {
	Date    string          `json:"date"`
	Kind    string          `json:"kind"` // BILL / PAYMENT
	No      string          `json:"no"`
	Ref     string          `json:"ref"`
	Debit   decimal.Decimal `json:"debit"`  // 增加往来余额（应收 / 应付）
	Credit  decimal.Decimal `json:"credit"` // 减少（收款 / 付款）
	Balance decimal.Decimal `json:"balance"`
}

// PartnerStatement 往来对账单：期初余额 + 期间单据与收付款（按日期）+ 期末余额。余额 = 单据 − 有效收付款。
func (q *QueryService) PartnerStatement(c *gin.Context) (any, error) {
	ctx := c.Request.Context()
	dir, pid := dirParam(c), intParam(c, "partner_id")
	from, to := c.Query("from"), c.Query("to")
	if _, err := time.Parse("2006-01-02", from); err != nil {
		return nil, biz("起始日期格式错误")
	}
	if _, err := time.Parse("2006-01-02", to); err != nil {
		return nil, biz("截止日期格式错误")
	}
	var opening decimal.Decimal
	if err := q.DB.QueryRow(ctx, `SELECT COALESCE((SELECT SUM(amount) FROM fin_partner_bill WHERE direction=$1 AND partner_id=$2 AND bill_date < $3::date),0)
		- COALESCE((SELECT SUM(amount) FROM fin_partner_payment WHERE direction=$1 AND partner_id=$2 AND status='NORMAL' AND paid_on < $3::date),0)`, dir, pid, from).Scan(&opening); err != nil {
		return nil, err
	}
	rows, err := q.DB.Query(ctx, `SELECT d::text, kind, no, ref, debit, credit FROM (
		SELECT bill_date d, 'BILL' kind, bill_no no, COALESCE(order_no,'') || ' ' || source_no ref, amount debit, 0::numeric credit, id FROM fin_partner_bill
			WHERE direction=$1 AND partner_id=$2 AND bill_date BETWEEN $3::date AND $4::date
		UNION ALL
		SELECT paid_on, 'PAYMENT', payment_no, method || COALESCE(' ' || remark, ''), 0, amount, id FROM fin_partner_payment
			WHERE direction=$1 AND partner_id=$2 AND status='NORMAL' AND paid_on BETWEEN $3::date AND $4::date) x
		ORDER BY d, kind, id`, dir, pid, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	bal := opening
	out := []StatementRow{}
	var debit, credit decimal.Decimal
	for rows.Next() {
		var r StatementRow
		if err := rows.Scan(&r.Date, &r.Kind, &r.No, &r.Ref, &r.Debit, &r.Credit); err != nil {
			return nil, err
		}
		bal = bal.Add(r.Debit).Sub(r.Credit)
		r.Balance = bal
		debit, credit = debit.Add(r.Debit), credit.Add(r.Credit)
		out = append(out, r)
	}
	return map[string]any{"opening": opening, "rows": out, "debit": debit, "credit": credit, "closing": bal}, rows.Err()
}
